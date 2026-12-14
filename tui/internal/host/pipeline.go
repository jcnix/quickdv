// Package host: pipeline.go implements the transcode pipeline the TUI runs
// directly (no bash, no nested docker). The TUI process — inside the quickdv
// container — execs ffmpeg / dovi_tool / mkvmerge / PgsToSrt, streams their
// combined output line by line, and drives the stage/progress the UI shows.
//
// Two entry points share the same orchestration:
//   - RunPipeline: headless, synchronous, streams to an io.Writer.
//   - StartPipeline (stream.go): wraps the same run in a Stream for the TUI.
package host

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// PipelineConfig holds everything the pipeline needs to transcode one file.
type PipelineConfig struct {
	MediaDir string // browse + relative-path root (the /data mount)
	Input    string // input file (absolute, or relative to MediaDir)
	OutDir   string // output dir ("" = next to the input; abs or rel to MediaDir)
	Device   string // QSV render node passed to ffmpeg
	Encoder  string // e.g. hevc_qsv (forced to hevc_qsv for the dv pipeline)
	Preset   string // e.g. veryslow
	// GlobalQuality is the -global_quality value (a string).
	GlobalQuality string
	Pipeline      string // "dv" | "4k" | "subs"
	SubTrack      int    // subs only: the PGS track's 0:s:<n> ordinal
	// SubLang (subs only) is the selected PGS track's language as reported by
	// probe (e.g. "eng"). The empty value means probe didn't report one and OCR
	// falls back to eng; any other language fails the run up front — only the
	// eng tessdata ships in the image.
	SubLang string
	// KeepSubs (dv/4k only) carries the input's subtitle tracks into the
	// output. The zero value drops them — the default.
	KeepSubs bool
}

// ParseSubs parses a subtitle-handling setting: "copy" keeps the input's
// subtitle tracks in the output, "drop" removes them (the default). Matching
// is case-insensitive; an empty string means "use the default" (drop).
// Anything else is an error.
func ParseSubs(s string) (keep bool, err error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return false, nil
	case "copy":
		return true, nil
	case "drop":
		return false, nil
	}
	return false, fmt.Errorf("invalid subs mode %q (want copy or drop)", s)
}

// runner is the per-run context shared by the orchestration and the stream:
// it emits log lines and tracks the active child so Cancel can kill it.
type runner struct {
	emit func(string)

	mu   sync.Mutex
	pgid int // active child process group (0 = none)
}

// register records the active child's process group id for cancellation.
func (r *runner) register(pgid int) {
	r.mu.Lock()
	r.pgid = pgid
	r.mu.Unlock()
}

// killActive SIGKILLs the currently-running child's process group.
func (r *runner) killActive() {
	r.mu.Lock()
	p := r.pgid
	r.mu.Unlock()
	if p != 0 {
		_ = syscall.Kill(p, syscall.SIGKILL)
	}
}

// step runs one command, streaming its combined output via emit, and returns
// its exit code. The child gets its own process group so Cancel can kill the
// whole group (ffmpeg may spawn helper processes).
func (r *runner) step(args ...string) int {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, errO := cmd.StdoutPipe()
	stderr, errE := cmd.StderrPipe()
	if errO != nil || errE != nil {
		r.emit(fmt.Sprintf("error: %v", errO))
		return 1
	}
	if err := cmd.Start(); err != nil {
		r.emit(fmt.Sprintf("error starting %s: %v", filepath.Base(args[0]), err))
		return 127
	}
	r.register(-cmd.Process.Pid)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); scanLines(stdout, r.emit) }()
	go func() { defer wg.Done(); scanLines(stderr, r.emit) }()
	wg.Wait()

	err := cmd.Wait()
	r.register(0)

	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return code
}

// resLabel maps the video height to a short resolution label used in output
// filenames: 2160/4320 → "4KUHD", 1080 → "1080p", 720 → "720p", 576 → "576p",
// 480 → "480p". Unknown heights fall back to "4KUHD" (the historical label).
func resLabel(height int) string {
	switch height {
	case 0:
		return "4KUHD"
	case 2160, 4320:
		return "4KUHD"
	case 1440:
		return "1440p"
	case 1080:
		return "1080p"
	case 720:
		return "720p"
	case 576:
		return "576p"
	case 480:
		return "480p"
	default:
		return strconv.Itoa(height) + "p"
	}
}

// RunPipeline is the headless entry point: it runs the pipeline synchronously,
// streaming every line to w, and returns the exit code. Used by `-run`.
func RunPipeline(w io.Writer, cfg PipelineConfig, probe *ProbeResult) int {
	r := &runner{emit: func(line string) { fmt.Fprintln(w, line) }}
	return runPipeline(r, cfg, probe)
}

// runPipeline is the shared orchestration. It resolves the input, computes the
// output path, runs the skip check, then dispatches to the dv or 4k pipeline.
// It emits the same stage markers the old scripts printed so the UI's parseLine
// (and its tests) keep working unchanged.
func runPipeline(r *runner, cfg PipelineConfig, probe *ProbeResult) int {
	in := cfg.Input
	if !filepath.IsAbs(in) {
		in = filepath.Join(cfg.MediaDir, in)
	}
	if _, err := os.Stat(in); err != nil {
		r.emit("Error: input not found: " + in)
		return 1
	}

	ffmpeg, err := toolBin("ffmpeg")
	if err != nil {
		r.emit("Error: " + err.Error())
		return 1
	}

	// Title (for output naming), video codec (for the hw-decode decision),
	// and height (for the resolution label): reuse the caller's probe if
	// provided, else probe for them here.
	title, codec, height := "", "", 0
	if probe != nil {
		title, codec, height = probe.Title, probe.VideoCodec, probe.Height
	}
	if title == "" || codec == "" || height == 0 {
		if pr, perr := Probe(in); perr == nil {
			if title == "" {
				title = pr.Title
			}
			if codec == "" {
				codec = pr.VideoCodec
			}
			if height == 0 {
				height = pr.Height
			}
		}
	}
	title = normalizeTitle(title, in)
	hwDecode := hwDecodeSupported(codec)

	// Output dir: explicit > next to the input.
	outdir := cfg.OutDir
	if outdir == "" {
		outdir = filepath.Dir(in)
	}
	if !filepath.IsAbs(outdir) {
		outdir = filepath.Join(cfg.MediaDir, outdir)
	}
	if err := os.MkdirAll(outdir, 0o755); err != nil {
		r.emit("Error: cannot create output dir: " + err.Error())
		return 1
	}

	// Output path, per pipeline.
	res := resLabel(height)
	var out, srtOut, subLang string
	switch cfg.Pipeline {
	case "dv", "4k":
		// Both DV and 4K pipelines now follow the same template:
		// {title}-{res}-{codec}.mkv. For DV, codec is hardcoded to 'hevc'.
		// For 4K, codec is derived from the encoder (e.g., 'hevc_qsv' -> 'hevc').
		enc := "hevc"
		if cfg.Pipeline == "4k" {
			enc = strings.TrimSuffix(cfg.Encoder, "_qsv")
		}
		out = filepath.Join(outdir, fmt.Sprintf("%s-%s-%s.mkv", title, res, enc))
	case "subs":
		// Language gate up front — before any output is named or written:
		// English only, and empty means probe reported no language (fall back
		// to eng). Anything else fails loudly here rather than leaving a .sup
		// behind that OCR can't use — only eng tessdata ships in the image.
		subLang = strings.ToLower(strings.TrimSpace(cfg.SubLang))
		switch subLang {
		case "", "eng", "en":
			subLang = "eng"
		default:
			r.emit("Error: track language '" + cfg.SubLang + "' is not supported — English (eng) only")
			return 1
		}
		out = filepath.Join(outdir, title+".sup")
		// The OCR'd SRT carries the transcode pipelines' output base
		// ({title}-{res}-hevc — 'hevc' because subs never encodes and both
		// dv/4k produce hevc) plus the language: {transcode-name}.{lang}.srt.
		srtOut = filepath.Join(outdir, fmt.Sprintf("%s-%s-hevc.%s.srt", title, res, subLang))
	default:
		r.emit("Error: unknown pipeline " + cfg.Pipeline + " (want dv, 4k, or subs)")
		return 1
	}

	// Skip only when every output a pipeline produces exists non-empty. Subs
	// writes two files, so it needs both .sup and .srt — otherwise a failed OCR
	// would be masked by an old .sup on re-run.
	outputs := []string{out}
	if srtOut != "" {
		outputs = append(outputs, srtOut)
	}
	skipAll := true
	for _, o := range outputs {
		st, err := os.Stat(o)
		if err != nil || st.Size() == 0 {
			skipAll = false
			break
		}
	}
	if skipAll {
		r.emit("SKIP (already exists): " + strings.Join(outputs, ", "))
		return 0
	}

	tmpdir, err := os.MkdirTemp("", "quickdv-*")
	if err != nil {
		r.emit("Error: cannot create temp dir: " + err.Error())
		return 1
	}
	defer os.RemoveAll(tmpdir)

	switch cfg.Pipeline {
	case "dv":
		dovi, e1 := toolBin("dovi_tool")
		mkv, e2 := toolBin("mkvmerge")
		if e1 != nil || e2 != nil {
			r.emit("Error: " + firstErr(e1, e2).Error())
			return 1
		}
		cacheDir := filepath.Join(outdir, ".cache")
		_ = os.MkdirAll(cacheDir, 0o755)
		return runDV(r, cfg, in, out, tmpdir, title, ffmpeg, dovi, mkv, cacheDir, hwDecode)
	case "4k":
		cacheDir := filepath.Join(outdir, ".cache")
		_ = os.MkdirAll(cacheDir, 0o755)
		return run4k(r, cfg, in, out, title, ffmpeg, cacheDir, hwDecode)
	case "subs":
		dotnet, e1 := toolBin("dotnet")
		if e1 != nil {
			r.emit("Error: " + e1.Error())
			return 1
		}
		return runSubs(r, cfg, in, out, srtOut, subLang, title, ffmpeg, dotnet)
	}
	return 0
}

// runDV is the Dolby Vision P7 → P8.1 pipeline:
//
//  1. dovi_tool extract-rpu   (P7 RPU → P8.1)
//  2. ffmpeg  video-only       (decode + re-encode the base layer, hevc_qsv)
//  3. dovi_tool inject-rpu     (re-attach the converted RPU)
//  4. mkvmerge mux             (final MKV, audio/subs copied)
func runDV(r *runner, cfg PipelineConfig, in, out, tmpdir, title, ffmpeg, dovi, mkv, cacheDir string, hwDecode bool) int {
	tmpOut := filepath.Join(cacheDir, filepath.Base(out))
	defer os.Remove(tmpOut)
	rpu := filepath.Join(tmpdir, "rpu_p81.bin")
	sdr := filepath.Join(tmpdir, "sdr_base.hevc")
	dv := filepath.Join(tmpdir, "dv_base.hevc")

	r.emit("=== STARTING P7 -> P8.1 CONVERT: " + title)

	r.emit("Step 1: Extracting and converting RPU to P8.1...")
	if c := r.step(dovi, "-m", "2", "extract-rpu", in, "-o", rpu); c != 0 {
		return c
	}

	r.emit("Step 2: Decoding and re-encoding base layer with hevc_qsv...")
	sdrArgs := append([]string{ffmpeg, "-hide_banner", "-loglevel", "warning", "-stats"},
		hwAccelArgs(hwDecode, cfg.Device)...)
	sdrArgs = append(sdrArgs,
		"-analyzeduration", "100000000", "-probesize", "100000000",
		"-i", in, "-map", "0:v:0",
		"-c:v", "hevc_qsv", "-preset", cfg.Preset, "-global_quality", cfg.GlobalQuality,
		"-look_ahead", "1", "-f", "hevc", "-y", sdr,
	)
	if c := r.step(sdrArgs...); c != 0 {
		return c
	}

	r.emit("Step 3: Injecting RPU into HEVC stream...")
	if c := r.step(dovi, "inject-rpu", "-i", sdr, "--rpu-in", rpu, "-o", dv); c != 0 {
		return c
	}

	r.emit("Step 4: Muxing into final MKV with mkvmerge...")
	mkargs := []string{
		mkv, "--output", tmpOut, "--title", title, dv,
		"--no-video", "--no-attachments",
	}
	if !cfg.KeepSubs {
		mkargs = append(mkargs, "--no-subtitles")
	}
	mkargs = append(mkargs, in)
	if c := r.step(mkargs...); c != 0 {
		return c
	}

	if err := os.Rename(tmpOut, out); err != nil {
		r.emit("Error: " + err.Error())
		return 1
	}
	r.emit("=== DONE: " + out)
	return 0
}

// run4k is the plain 4K pipeline: a single ffmpeg pass that encodes the video
// and copies audio (and, if cfg.KeepSubs, subtitles) into the output MKV.
func run4k(r *runner, cfg PipelineConfig, in, out, title, ffmpeg, cacheDir string, hwDecode bool) int {
	tmpOut := filepath.Join(cacheDir, filepath.Base(out))
	defer os.Remove(tmpOut)

	r.emit("=== ENCODE: " + title)
	args := []string{
		ffmpeg, "-hide_banner", "-loglevel", "warning", "-stats",
	}
	args = append(args, hwAccelArgs(hwDecode, cfg.Device)...)
	if hwDecode {
		args = append(args, "-hwaccel_output_format", "qsv")
	}
	args = append(args,
		"-analyzeduration", "100000000", "-probesize", "100000000",
		"-i", in, "-map", "0:v:0", "-map", "0:a",
	)
	if cfg.KeepSubs {
		args = append(args, "-map", "0:s?")
	}
	args = append(args,
		"-c:v", cfg.Encoder, "-preset", cfg.Preset, "-global_quality", cfg.GlobalQuality,
		"-look_ahead", "1", "-c:a", "copy",
	)
	if cfg.KeepSubs {
		args = append(args, "-c:s", "copy")
	}
	args = append(args, "-y", tmpOut)
	if c := r.step(args...); c != 0 {
		return c
	}

	if err := os.Rename(tmpOut, out); err != nil {
		r.emit("Error: " + err.Error())
		return 1
	}
	r.emit("=== DONE: " + out)
	return 0
}

// pgstosrtDLL is PgsToSrt's managed entry point in the image (see Dockerfile):
// a framework-dependent .NET 8 build run via `dotnet`. Its default tessdata
// dir ('tessdata' next to the executable) is where the pinned eng.traineddata
// lands, so no --tesseractdata flag is needed.
const pgstosrtDLL = "/opt/pgstosrt/PgsToSrt.dll"

// runSubs extracts one PGS subtitle track (0:s:<SubTrack>) to a standalone
// .sup file next to the input (or under cfg.OutDir), then OCRs it with
// PgsToSrt into the {transcode-name}.{lang}.srt named by the caller, and
// applies the always-on '|'-to-'I' fix. The track copy is re-encode-free.
// The caller has already gated the language to English (only eng tessdata
// ships in the image) before naming any output.
func runSubs(r *runner, cfg PipelineConfig, in, out, srtOut, lang, title, ffmpeg, dotnet string) int {
	r.emit("=== EXTRACT: " + title + " (PGS subtitle track " + strconv.Itoa(cfg.SubTrack) + ")")
	if c := r.step(ffmpeg,
		"-hide_banner", "-loglevel", "warning",
		"-i", in,
		"-map", fmt.Sprintf("0:s:%d", cfg.SubTrack),
		"-c:s", "copy",
		"-y", out,
	); c != 0 {
		return c
	}

	r.emit("=== OCR: " + srtOut)
	// The native-lib flags match the image's apt natives (libtesseract.so.5 /
	// libleptonica.so.6); PgsToSrt's defaults (tesseract 4, liblept/lept 5)
	// look for sonames that don't exist here and dlopen would fail.
	if c := r.step(dotnet, pgstosrtDLL,
		"--input", out, "--output", srtOut,
		"--tesseractlanguage", lang,
		"--tesseractversion", "5",
		"--libleptname", "leptonica", "--libleptversion", "6",
	); c != 0 {
		return c
	}
	// PgsToSrt exits 0 even when OCR fails (verified: bogus input and native-
	// load failure both land at exit 0), so the output file is the truth.
	if st, err := os.Stat(srtOut); err != nil || st.Size() == 0 {
		r.emit("Error: OCR produced no usable output: " + srtOut)
		return 1
	}

	if n, err := fixPipesToI(srtOut); err != nil {
		r.emit("Error: cannot post-process SRT: " + err.Error())
		return 1
	} else if n > 0 {
		r.emit(fmt.Sprintf("Note: replaced %d '|' with 'I'", n))
	}

	r.emit("=== DONE: " + out)
	return 0
}

// fixPipesToI replaces every '|' in an OCR'd subtitle file with 'I' (the
// same unconditional sed pgstosrt.sh ran) and returns how many replacements
// it made. Tesseract regularly reads standalone capital-I glyphs as pipes
// ("| know where Ringo is."), which are meaningless to viewers.
func fixPipesToI(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n := strings.Count(string(data), "|")
	if n == 0 {
		return 0, nil
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "|", "I")), 0o644); err != nil {
		return 0, err
	}
	return n, nil
}

// normalizeTitle applies the same sanitization the old scripts did: newlines
// and "/" become spaces, runs of whitespace collapse, and it falls back to the
// input's basename (sans extension) when empty.
func normalizeTitle(raw, input string) string {
	if i := strings.IndexByte(raw, '\n'); i >= 0 {
		raw = raw[:i] // first line only (matches the old scripts)
	}
	raw = strings.ReplaceAll(raw, "/", " ")
	t := strings.Join(strings.Fields(raw), " ")
	if t == "" {
		base := filepath.Base(input)
		t = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return t
}

// firstErr returns the first non-nil error of a and b.
func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// hwDecodeSupported reports whether the QSV hardware decoder can reliably
// decode a video codec. The Intel QSV decoders only cover a few codecs, and the
// one that bites Blu-ray users is VC-1 (the classic 1080p disc video codec):
// its QSV decoder rejects most real streams ("Error querying IO surface:
// unsupported (-3)" / "Error submitting packet to decoder: Function not
// implemented"). We only enable QSV decode for the codecs it handles well;
// anything else falls back to ffmpeg's software decoder.
func hwDecodeSupported(codec string) bool {
	switch codec {
	case "hevc", "h264", "mpeg2video":
		return true
	default:
		return false
	}
}

// hwAccelArgs returns the ffmpeg global flags for QSV hardware decode, or nil
// when hwDecode is off. With nil, ffmpeg uses its software decoder and feeds
// the QSV encoder (e.g. hevc_qsv) CPU frames, which it uploads to the GPU
// itself — so the encode stays hardware-accelerated either way.
func hwAccelArgs(hwDecode bool, device string) []string {
	if !hwDecode {
		return nil
	}
	return []string{"-hwaccel", "qsv", "-hwaccel_device", device}
}
