package config

import "testing"

// clearAll unsets every config env var so tests start from a known state.
func clearAll(t *testing.T) {
	t.Helper()
	for _, k := range []string{"MEDIA_DIR", "OUT_DIR", "DEVICE", "ENCODER", "PRESET", "GLOBAL_QUALITY", "SUBS"} {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearAll(t)
	if cfg := Load(); cfg != Defaults {
		t.Errorf("Load() = %+v, want defaults %+v", cfg, Defaults)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	clearAll(t)
	t.Setenv("MEDIA_DIR", "/media")
	t.Setenv("OUT_DIR", "/media/out")
	t.Setenv("DEVICE", "/dev/dri/renderD129")
	t.Setenv("ENCODER", "h264_qsv")
	t.Setenv("PRESET", "fast")
	t.Setenv("GLOBAL_QUALITY", "25")
	t.Setenv("SUBS", "copy")

	cfg := Load()
	checks := []struct{ name, got, want string }{
		{"MediaDir", cfg.MediaDir, "/media"},
		{"OutDir", cfg.OutDir, "/media/out"},
		{"Device", cfg.Device, "/dev/dri/renderD129"},
		{"Encoder", cfg.Encoder, "h264_qsv"},
		{"Preset", cfg.Preset, "fast"},
		{"GlobalQuality", cfg.GlobalQuality, "25"},
		{"Subs", cfg.Subs, "copy"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestLoadPartialAndEmptyOverrides(t *testing.T) {
	clearAll(t)
	t.Setenv("PRESET", "slow")
	t.Setenv("ENCODER", "") // set-but-empty → falls back to the default
	t.Setenv("SUBS", "")    // set-but-empty → falls back to the default

	cfg := Load()
	if cfg.Preset != "slow" {
		t.Errorf("Preset = %q, want slow", cfg.Preset)
	}
	if cfg.Encoder != Defaults.Encoder {
		t.Errorf("Encoder = %q, want default %q", cfg.Encoder, Defaults.Encoder)
	}
	if cfg.Device != Defaults.Device {
		t.Errorf("Device = %q, want default %q", cfg.Device, Defaults.Device)
	}
	if cfg.Subs != Defaults.Subs {
		t.Errorf("Subs = %q, want default %q", cfg.Subs, Defaults.Subs)
	}
}
