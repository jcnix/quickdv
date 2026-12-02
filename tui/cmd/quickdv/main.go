// quickdv — TUI + headless runner for the DV/4K transcode pipeline.
//
// It runs inside the quickdv container, alongside ffmpeg / dovi_tool / mkvmerge.
// Interactive mode: pick an input, auto-detect DV P7, choose a pipeline and
// encoder settings, then watch the run with a live progress bar.
// Headless mode (-run): transcode one file and exit with its code, no TUI —
// this is what the pipeline test drives.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"quickdv/internal/app"
	"quickdv/internal/config"
	"quickdv/internal/host"
)

func main() {
	run := flag.Bool("run", false, "headless: transcode <input> [outdir] and exit (no TUI)")
	pipeline := flag.String("pipeline", "", "pipeline dv|4k (default: auto-detect)")
	subs := flag.String("subs", "", "subtitle handling: copy|drop (default from config/env: drop)")

	// Overrides; when empty the config/env default applies.
	media := flag.String("media", "", "media dir (default from config/env)")
	device := flag.String("device", "", "override the QSV render node")
	preset := flag.String("preset", "", "override the preset")
	globalQuality := flag.String("global_quality", "", "override the global_quality")
	encoder := flag.String("encoder", "", "override the encoder")
	flag.Parse()

	cfg := config.Load()
	if *media != "" {
		cfg.MediaDir = *media
	}
	if *device != "" {
		cfg.Device = *device
	}
	if *preset != "" {
		cfg.Preset = *preset
	}
	if *globalQuality != "" {
		cfg.GlobalQuality = *globalQuality
	}
	if *encoder != "" {
		cfg.Encoder = *encoder
	}

	if *run {
		os.Exit(runHeadless(cfg, *pipeline, *subs))
	}

	p := tea.NewProgram(app.New(cfg), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fatalf("running TUI: %v", err)
	}
}

// runHeadless transcodes a single file and returns the exit code. Positional
// args after the flags: <input> [outdir].
func runHeadless(cfg config.Config, pipeline, subs string) int {
	args := flag.Args()
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: quickdv -run <input> [outdir] [-pipeline dv|4k]")
		return 64
	}
	input := args[0]
	outdir := ""
	if len(args) >= 2 {
		outdir = args[1]
	}

	// Auto-detect the pipeline when not given; reuse the probe for the title.
	var probe *host.ProbeResult
	if pipeline == "" {
		resolved := input
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(cfg.MediaDir, resolved)
		}
		if pr, err := host.Probe(resolved); err == nil {
			probe = pr
			if pr.DVP7 {
				pipeline = "dv"
			} else {
				pipeline = "4k"
			}
		}
	}
	if pipeline == "" {
		pipeline = "4k"
	}
	// subs is TUI-only: it needs a PGS track selection, which headless mode
	// has no flag to express. Reject it rather than guess track 0:s:0.
	if pipeline == "subs" {
		fmt.Fprintln(os.Stderr, "quickdv: the subs pipeline is TUI-only (it needs a PGS track selection)")
		return 64
	}

	subsVal := subs
	if subsVal == "" {
		subsVal = cfg.Subs
	}
	keep, err := host.ParseSubs(subsVal)
	if err != nil {
		fmt.Fprintln(os.Stderr, "quickdv: "+err.Error())
		return 64
	}

	return host.RunPipeline(os.Stdout, host.PipelineConfig{
		MediaDir:      cfg.MediaDir,
		Input:         input,
		OutDir:        outdir,
		Device:        cfg.Device,
		Encoder:       cfg.Encoder,
		Preset:        cfg.Preset,
		GlobalQuality: cfg.GlobalQuality,
		Pipeline:      pipeline,
		KeepSubs:      keep,
	}, probe)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "quickdv: "+format+"\n", args...)
	os.Exit(1)
}
