package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"quickdv/internal/config"
	"quickdv/internal/host"
)

func testModel() *Model {
	return New(config.Config{
		MediaDir:      "/data",
		OutDir:        "/data/transcoded",
		Encoder:       "hevc_qsv",
		Preset:        "medium",
		GlobalQuality: "22",
		Subs:          "drop",
	})
}

func keyEnter() tea.Msg  { return tea.KeyPressMsg{Code: tea.KeyEnter} }
func keyEscape() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyEsc} }
func keyDown() tea.Msg   { return tea.KeyPressMsg{Code: tea.KeyDown} }

// update drives the model with a message and returns it (dropping the cmd).
func (m *Model) update(msg tea.Msg) *Model {
	nm, _ := m.Update(msg)
	return nm.(*Model)
}

func TestFlowDVSelection(t *testing.T) {
	m := testModel()
	m = m.update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = m.update(filesMsg{files: []string{"/data/a.mkv", "/data/b.mkv"}})
	if m.screen != screenInput || len(m.files) != 2 {
		t.Fatalf("input screen: screen=%d files=%d", m.screen, len(m.files))
	}
	// move down to the second file, then continue
	m = m.update(keyDown())
	if m.sel != 1 {
		t.Fatalf("after down: sel=%d", m.sel)
	}
	m = m.update(keyEnter())
	if m.screen != screenPipeline || m.inputPath != "/data/b.mkv" {
		t.Fatalf("after enter: screen=%d path=%q", m.screen, m.inputPath)
	}

	// DV P7 probe → dv pipeline preselected
	m = m.update(probeMsg{res: &host.ProbeResult{
		HostPath: "/data/b.mkv", Title: "B", Width: 3840,
		Height: 2160, Duration: 6000, HasDV: true, DVP7: true,
	}})
	if m.pipeline != "dv" {
		t.Fatalf("pipeline = %q, want dv", m.pipeline)
	}
	v := m.View().Content
	if !strings.Contains(v, "Profile 7") {
		t.Errorf("pipeline view missing DV info: %q", v)
	}

	// continue to settings
	m = m.update(keyEnter())
	if m.screen != screenSettings || len(m.fields) != 5 {
		t.Fatalf("settings: screen=%d fields=%d", m.screen, len(m.fields))
	}
	v = m.View().Content
	for _, want := range []string{"medium", "22", "hevc_qsv", "/data/transcoded", "drop"} {
		if !strings.Contains(v, want) {
			t.Errorf("settings view missing %q", want)
		}
	}
}

func TestFlowSubsField(t *testing.T) {
	m := testModel()
	m.screen = screenSettings
	m.pipeline = "dv"
	m.inputPath = "/r/x.mkv"
	m.enterSettings()

	// pre-filled with the config default (drop) → KeepSubs false
	if m.fields[4].Value() != "drop" {
		t.Fatalf("subs field = %q, want drop", m.fields[4].Value())
	}
	cfg, err := m.buildPipelineConfig()
	if err != nil || cfg.KeepSubs {
		t.Fatalf("drop: keep=%v err=%v", cfg.KeepSubs, err)
	}

	// cleared → default (drop)
	m.fields[4].SetValue("")
	cfg, err = m.buildPipelineConfig()
	if err != nil || cfg.KeepSubs {
		t.Fatalf("cleared: keep=%v err=%v", cfg.KeepSubs, err)
	}

	// copy → KeepSubs true
	m.fields[4].SetValue("copy")
	cfg, err = m.buildPipelineConfig()
	if err != nil || !cfg.KeepSubs {
		t.Fatalf("copy: keep=%v err=%v", cfg.KeepSubs, err)
	}

	// invalid → error (the run is blocked)
	m.fields[4].SetValue("transcode")
	if _, err := m.buildPipelineConfig(); err == nil {
		t.Fatalf("expected error for invalid subs value")
	}
}

func TestFlowNonDVPreselects4k(t *testing.T) {
	m := testModel()
	m = m.update(filesMsg{files: []string{"/r/x.mkv"}})
	m = m.update(keyEnter())
	m = m.update(probeMsg{res: &host.ProbeResult{
		HostPath: "/r/x.mkv", Width: 3840, Height: 2160, Duration: 100,
	}})
	if m.pipeline != "4k" {
		t.Fatalf("pipeline = %q, want 4k", m.pipeline)
	}
	// switching back to dv must warn
	m = m.update(keyDown())
	if m.pipeline != "dv" {
		t.Fatalf("switch failed: %q", m.pipeline)
	}
	v := m.View().Content
	if !strings.Contains(v, "doesn't look like DV P7") {
		t.Errorf("missing dv warning: %q", v)
	}
}

func TestFlowSubsSelection(t *testing.T) {
	m := testModel()
	m = m.update(filesMsg{files: []string{"/r/x.mkv"}})
	m = m.update(keyEnter())
	m = m.update(probeMsg{res: &host.ProbeResult{
		HostPath: "/r/x.mkv", Width: 3840, Height: 2160, Duration: 100,
	}})
	if m.pipeline != "4k" {
		t.Fatalf("pipeline = %q, want 4k", m.pipeline)
	}
	// move down twice: 4k → dv → subs
	m = m.update(keyDown())
	if m.pipeline != "dv" {
		t.Fatalf("after one down: %q", m.pipeline)
	}
	m = m.update(keyDown())
	if m.pipeline != "subs" {
		t.Fatalf("after two downs: %q", m.pipeline)
	}
	// continue → subs screen (fetch cmd is dropped here; simulate its result)
	m = m.update(keyEnter())
	if m.screen != screenSubs {
		t.Fatalf("screen=%d, want subs", m.screen)
	}
	m = m.update(subsMsg{tracks: []host.PGSSubtitle{
		{Index: 1, Language: "eng", Title: "English"},
		{Index: 2, Language: "fra", Title: "French"},
	}})
	if m.subsLoading || len(m.subs) != 2 {
		t.Fatalf("subs loading=%v n=%d", m.subsLoading, len(m.subs))
	}
	v := m.View().Content
	for _, want := range []string{"PGS", "[eng]", "English", "French"} {
		if !strings.Contains(v, want) {
			t.Errorf("subs view missing %q in:\n%s", want, v)
		}
	}
	// up goes back to the pipeline screen
	m = m.update(keyEscape())
	if m.screen != screenPipeline {
		t.Fatalf("after esc: screen=%d, want pipeline", m.screen)
	}
}

func TestFlowTypedPath(t *testing.T) {
	m := testModel()
	m.filter.Focus() // Init() does this in the real app
	m = m.update(filesMsg{files: nil})
	// type an absolute path that is not in the (empty) list
	for _, r := range []rune("/media/rips/foo.mkv") {
		m = m.update(tea.KeyPressMsg{Text: string(r), Code: r})
	}
	m = m.update(keyEnter())
	if m.inputPath != "/media/rips/foo.mkv" {
		t.Fatalf("inputPath = %q", m.inputPath)
	}
	// relative path resolves against REMOTE_DIR
	m2 := testModel()
	m2.filter.Focus()
	m2 = m2.update(filesMsg{files: nil})
	for _, r := range []rune("rips/foo.mkv") {
		m2 = m2.update(tea.KeyPressMsg{Text: string(r), Code: r})
	}
	m2 = m2.update(keyEnter())
	if m2.inputPath != "/data/rips/foo.mkv" {
		t.Fatalf("inputPath = %q", m2.inputPath)
	}
}

func TestViewRunRenders(t *testing.T) {
	m := testModel()
	m.screen = screenRun
	m.pipeline = "dv"
	m.inputPath = "/data/very/long/path/some-movie.mkv"
	m.probe = &host.ProbeResult{Duration: 6000}
	m.stage = 2
	m.progress = 0.4
	m.logBuf = []string{
		"=== STARTING P7 -> P8.1 CONVERT: Some Movie",
		"Step 1: Extracting and converting RPU to P8.1...",
		"Step 2: Decoding and re-encoding base layer with hevc_qsv...",
		"frame=  240 fps=4.0 time=00:04:00.00",
	}
	v := m.View().Content
	for _, want := range []string{"transcoding", "▸ 2 ENCODE", "q — cancel", "Step 2"} {
		if !strings.Contains(v, want) {
			t.Errorf("run view missing %q in:\n%s", want, v)
		}
	}
	// 40% of 6000s = 2400s = 00:40:00
	if !strings.Contains(v, "00:40:00 / 1h 40m 00s") {
		t.Errorf("run view missing progress line in:\n%s", v)
	}
}

func TestViewResultRenders(t *testing.T) {
	m := testModel()
	m.screen = screenResult
	m.doneCode = 0
	m.skipped = true
	m.logBuf = []string{"SKIP (already exists): /r/a.mkv"}
	if v := m.View().Content; !strings.Contains(v, "skipped (output already exists)") {
		t.Errorf("result view: %q", v)
	}
	m2 := testModel()
	m2.screen = screenResult
	m2.doneCode = 2
	if v := m2.View().Content; !strings.Contains(v, "FAILED — exit code 2") {
		t.Errorf("result view: %q", v)
	}
	m3 := testModel()
	m3.screen = screenResult
	m3.cancelled = true
	if v := m3.View().Content; !strings.Contains(v, "CANCELLED") {
		t.Errorf("result view: %q", v)
	}
}

func TestEscapeGoesBack(t *testing.T) {
	m := testModel()
	m = m.update(filesMsg{files: []string{"/r/a.mkv"}})
	m = m.update(keyEnter())
	m = m.update(probeMsg{res: &host.ProbeResult{}})
	m = m.update(keyEnter()) // → settings
	if m.screen != screenSettings {
		t.Fatalf("screen=%d, want settings", m.screen)
	}
	m = m.update(keyEscape())
	if m.screen != screenPipeline {
		t.Fatalf("screen=%d, want pipeline", m.screen)
	}
	m = m.update(keyEscape())
	if m.screen != screenInput {
		t.Fatalf("screen=%d, want input", m.screen)
	}
}

func TestViewPipelineShowsCodec(t *testing.T) {
	m := testModel()
	m.screen = screenPipeline
	m.inputPath = "/r/x.mkv"

	// VC-1 Blu-ray → software decode
	m.probe = &host.ProbeResult{Title: "X", Width: 1920, Height: 1080, Duration: 5400, VideoCodec: "vc1"}
	if v := m.View().Content; !strings.Contains(v, "vc1 · software decode") {
		t.Errorf("vc1: expected software decode label in:\n%s", v)
	}

	// HEVC UHD → QSV hw decode
	m.probe = &host.ProbeResult{Title: "Y", Width: 3840, Height: 2160, Duration: 100, VideoCodec: "hevc"}
	if v := m.View().Content; !strings.Contains(v, "hevc · QSV hw decode") {
		t.Errorf("hevc: expected QSV hw decode label in:\n%s", v)
	}

	// Unknown codec → still shows a codec line
	m.probe = &host.ProbeResult{Title: "Z", Width: 3840, Height: 2160, Duration: 100}
	if v := m.View().Content; !strings.Contains(v, "(unknown) · software decode") {
		t.Errorf("unknown: expected codec label in:\n%s", v)
	}
}
