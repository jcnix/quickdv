// Package config provides the effective runtime settings for the TUI.
//
// The TUI runs inside the quickdv container, so there is no host-side
// config.sh to read. Settings are the built-in Defaults, overridable from the
// environment (the container env / the host launcher injects them).
package config

import "os"

// Config holds the encode settings used to seed the TUI defaults.
type Config struct {
	// MediaDir is where the TUI browses and where relative input/output paths
	// resolve. Inside the container this is the /data mount.
	MediaDir string
	// OutDir is the default output directory ("" = next to the input).
	OutDir string
	// Device is the QSV render node passed to ffmpeg.
	Device string
	// Encoder is the default ffmpeg encoder (e.g. hevc_qsv).
	Encoder string
	// Preset is the default -preset value.
	Preset string
	// GlobalQuality is the default -global_quality value (a string).
	GlobalQuality string
	// Subs is the default subtitle handling for the dv/4k pipelines:
	// "copy" (carry subtitle tracks into the output) or "drop" (default).
	Subs string
}

// Defaults mirror the in-container environment. Overridable per-run from the
// environment (see Load).
var Defaults = Config{
	MediaDir:      "/data",
	OutDir:        "/data/transcoded",
	Device:        "/dev/dri/renderD128", // example; override with DEVICE to match your machine
	Encoder:       "hevc_qsv",
	Preset:        "veryslow",
	GlobalQuality: "22",
	Subs:          "drop",
}

// envOr returns the environment value of key if set and non-empty, else def.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Load returns the effective config: Defaults overridden by environment
// variables. A set-but-empty variable falls back to the default (the same
// "cleared = default" rule the old config.sh ${VAR:-default} form gave).
func Load() Config {
	return Config{
		MediaDir:      envOr("MEDIA_DIR", Defaults.MediaDir),
		OutDir:        envOr("OUT_DIR", Defaults.OutDir),
		Device:        envOr("DEVICE", Defaults.Device),
		Encoder:       envOr("ENCODER", Defaults.Encoder),
		Preset:        envOr("PRESET", Defaults.Preset),
		GlobalQuality: envOr("GLOBAL_QUALITY", Defaults.GlobalQuality),
		Subs:          envOr("SUBS", Defaults.Subs),
	}
}
