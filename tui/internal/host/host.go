// Package host implements the operations the TUI performs on the machine it
// runs on (inside the quickdv container): listing mkv files, probing inputs
// with ffprobe, and running the transcode pipeline (ffmpeg / dovi_tool /
// mkvmerge). The pipeline itself is started via StartPipeline (stream.go) or
// RunPipeline (pipeline.go) for headless mode.
package host

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ListMKVs returns the *.mkv files under dir (up to three levels deep),
// excluding any transcoded/ output directory, sorted by path.
func ListMKVs(dir string) ([]string, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s: not a directory", dir)
	}
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "transcoded" {
				return filepath.SkipDir
			}
			// Mirror `find -maxdepth 3`: files may sit up to three levels below
			// dir (separator count <= 2). A dir whose rel has >= 2 separators
			// would only hold files at level 4+, so don't descend into it.
			rel, _ := filepath.Rel(dir, path)
			if rel != "." && depthOf(rel) >= 2 {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".mkv") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func depthOf(rel string) int { return strings.Count(rel, string(os.PathSeparator)) }

// ProbeResult summarizes an input file for pipeline selection.
type ProbeResult struct {
	HostPath   string
	Title      string
	Width      int
	Height     int
	Duration   float64 // seconds (0 = unknown)
	VideoCodec string  // first video stream's codec_name (e.g. hevc, vc1)
	HasDV      bool
	DVP7       bool // Dolby Vision Profile 7 with enhancement layer
}

// HwDecode reports whether the QSV hardware decoder will handle this input's
// video. True only for codecs the QSV decoder supports reliably; false
// otherwise (e.g. Blu-ray VC-1), in which case ffmpeg's software decoder is
// used and the QSV encoder is fed CPU frames.
func (p *ProbeResult) HwDecode() bool {
	return hwDecodeSupported(p.VideoCodec)
}

// toolBin locates a pipeline tool by name: first on PATH (inside the container
// the tools live in /usr/local/bin, which is on PATH), then in the per-user bin
// directories (a bare-metal dev machine may keep the BtbN build there).
func toolBin(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, dir := range []string{filepath.Join(home, "bin"), filepath.Join(home, ".local", "bin")} {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%s not found (looked on PATH and in ~/bin)", name)
}

// Probe ffprobes the input and summarizes what the pipelines care about:
// video size, duration, title, the video codec, and the DV profile/EL flags
// (the same check test/run_test.sh makes).
func Probe(path string) (*ProbeResult, error) {
	bin, err := toolBin("ffprobe")
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(bin, "-v", "error", "-show_streams", "-show_format", path).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, firstLines(string(out), 3))
	}
	p := parseProbe(string(out))
	p.HostPath = path
	return p, nil
}

// parseProbe parses ffprobe -show_streams -show_format output into a
// ProbeResult (HostPath is left empty and set by Probe). Extracted from Probe
// so it can be unit-tested without exec'ing ffprobe.
func parseProbe(out string) *ProbeResult {
	p := &ProbeResult{}
	dvProfile, el := "", false
	var streamName string // codec_name of the current [STREAM] section
	inFormat := false     // inside the [FORMAT] section (where TAG:title lives)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "[STREAM]" {
			streamName = ""
			inFormat = false
			continue
		}
		if line == "[FORMAT]" {
			inFormat = true
			continue
		}
		if line == "[/FORMAT]" {
			inFormat = false
			continue
		}
		i := strings.IndexByte(line, '=')
		if i <= 0 {
			continue
		}
		k, v := line[:i], line[i+1:]
		switch k {
		case "codec_name":
			streamName = v
		case "codec_type":
			// ffprobe lists codec_name before codec_type within a stream, so
			// the first video stream's codec is captured when we reach it.
			if v == "video" && p.VideoCodec == "" {
				p.VideoCodec = streamName
			}
		case "width":
			if p.Width == 0 {
				p.Width, _ = strconv.Atoi(v)
			}
		case "height":
			if p.Height == 0 {
				p.Height, _ = strconv.Atoi(v)
			}
		case "duration":
			if p.Duration == 0 {
				p.Duration, _ = strconv.ParseFloat(v, 64)
			}
		case "TAG:title":
			// The container (segment) title is a format-level tag: ffprobe emits
			// it as TAG:title= inside [FORMAT]. Stream sections carry per-track
			// TAG:title lines too (e.g. audio "Surround 5.1"), so only the
			// format-section one is used.
			if inFormat && p.Title == "" {
				p.Title = v
			}
		case "dv_profile":
			p.HasDV = true
			dvProfile = v
		case "el_present_flag":
			el = v == "1"
		}
	}
	p.DVP7 = dvProfile == "7" && el
	return p
}

// PGSSubtitle is one PGS (Blu-ray bitmap) subtitle stream in an input, enough
// to show and pick from. Index is the 0-based ordinal among ALL subtitle
// streams in the container — pass it to ffmpeg as -map 0:s:<Index>.
type PGSSubtitle struct {
	Index    int
	Language string // e.g. "eng" (may be empty)
	Title    string // e.g. "English" (may be empty)
}

// ListPGSSubtitleTracks ffprobes the input and returns its PGS subtitle
// streams (hdmv_pgs_subtitle), in stream order. Only PGS tracks are returned —
// other subtitle streams are skipped but still counted, so each PGS track's
// Index (the 0:s:<n> ordinal) stays correct even when a text stream precedes it.
func ListPGSSubtitleTracks(path string) ([]PGSSubtitle, error) {
	bin, err := toolBin("ffprobe")
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(bin, "-v", "error", "-show_streams", path).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, firstLines(string(out), 3))
	}
	return parsePGSSubtitles(string(out)), nil
}

// parsePGSSubtitles pulls the PGS subtitle streams out of ffprobe -show_streams
// output. Kept separate from ListPGSSubtitleTracks so it's unit-testable
// without exec'ing ffprobe.
func parsePGSSubtitles(out string) []PGSSubtitle {
	var subs []PGSSubtitle
	var subCount int // total subtitle streams seen → the 0:s:<n> ordinal
	var (
		inStream  bool
		codecType string
		codecName string
		lang      string
		title     string
	)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "[STREAM]" {
			inStream = true
			codecType, codecName, lang, title = "", "", "", ""
			continue
		}
		if line == "[/STREAM]" {
			if inStream && codecType == "subtitle" {
				if codecName == "hdmv_pgs_subtitle" {
					subs = append(subs, PGSSubtitle{Index: subCount, Language: lang, Title: title})
				}
				subCount++
			}
			inStream = false
			continue
		}
		i := strings.IndexByte(line, '=')
		if i <= 0 {
			continue
		}
		k, v := strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
		switch k {
		case "codec_type":
			codecType = v
		case "codec_name":
			codecName = v
		case "TAG:language":
			lang = v
		case "TAG:title":
			title = v
		}
	}
	return subs
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " | ")
}
