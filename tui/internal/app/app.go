// Package app implements the quickdv Bubbletea UI: pick an input
// file, pick a pipeline (4k / dv), set encoder options, watch the run.
package app

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"quickdv/internal/config"
	"quickdv/internal/host"
)

// --- messages from async work ---------------------------------------------

type filesMsg struct{ files []string }
type filesErrMsg error
type probeMsg struct{ res *host.ProbeResult }
type probeErrMsg error
type subsMsg struct{ tracks []host.PGSSubtitle }
type subsErrMsg error
type lineMsg string
type streamDoneMsg struct{ Code int }

// --- styles -----------------------------------------------------------------

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")).MarginBottom(1)
	labelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	okStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	errStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("196"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	hintStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	selStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("212"))
)

type screen int

const (
	screenInput screen = iota
	screenPipeline
	screenSubs
	screenSettings
	screenRun
	screenResult
)

// pipelineOpts is the picker shown on the pipeline screen, in order. The
// selection (Model.pipeSel) indexes into it; Model.pipeline holds the chosen id.
var pipelineOpts = []struct {
	id    string
	label string
}{
	{"4k", "4k   — plain 4K HEVC (no DV)"},
	{"dv", "dv   — Dolby Vision P7 → P8.1"},
	{"subs", "subs — extract PGS track → .sup + .srt (OCR)"},
}

// pipelineIndex returns the position of id in pipelineOpts (0 when not found).
func pipelineIndex(id string) int {
	for i, o := range pipelineOpts {
		if o.id == id {
			return i
		}
	}
	return 0
}

// Model is the TUI state.
type Model struct {
	cfg config.Config

	width, height int
	screen        screen

	// selection carried across screens
	inputPath string
	pipeline  string // "dv" | "4k" | "subs"

	// input screen
	files        []string
	filesLoading bool
	filesErr     error
	filter       textinput.Model
	sel          int

	// pipeline screen
	probe        *host.ProbeResult
	probeErr     error
	probeLoading bool
	pipeSel      int // index into pipelineOpts

	// subs (PGS subtitle) screen
	subs        []host.PGSSubtitle
	subsLoading bool
	subsErr     error
	subSel      int

	// settings screen
	fields []textinput.Model
	field  int

	// run screen
	stream    *host.Stream
	streamErr error
	logBuf    []string
	stage     int     // per pipeline: 0=starting, 1..4 dv steps / 1-2 subs (EXTRACT/OCR) / 1=encode (4k), 5=done
	progress  float64 // 0..1, -1 = unknown
	skipped   bool

	// result screen
	doneCode  int
	cancelled bool
}

// New builds the model for the given config.
func New(cfg config.Config) *Model {
	m := &Model{
		cfg:      cfg,
		stage:    -1,
		progress: -1,
		pipeline: "4k",
		pipeSel:  0,
	}
	m.filter = textinput.New()
	m.filter.Placeholder = "type to filter, or enter a path…"
	m.filter.CharLimit = 512
	return m
}

// Init starts the async file list fetch and focuses the filter.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.fetchFiles(), m.filter.Focus())
}

func (m *Model) fetchFiles() tea.Cmd {
	dir := m.cfg.MediaDir
	return func() tea.Msg {
		files, err := host.ListMKVs(dir)
		if err != nil {
			return filesErrMsg(err)
		}
		return filesMsg{files: files}
	}
}

// Update routes messages per screen.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case filesMsg:
		m.files = msg.files
		m.filesLoading = false
		m.sel = 0
		return m, nil
	case filesErrMsg:
		m.filesErr = msg
		m.filesLoading = false
		return m, nil
	case probeMsg:
		m.probe = msg.res
		m.probeLoading = false
		if m.probe.DVP7 {
			m.pipeline = "dv"
		} else {
			m.pipeline = "4k"
		}
		m.pipeSel = pipelineIndex(m.pipeline)
		return m, nil
	case probeErrMsg:
		m.probeErr = msg
		m.probeLoading = false
		return m, nil
	case subsMsg:
		m.subs = msg.tracks
		m.subsLoading = false
		m.subSel = 0
		return m, nil
	case subsErrMsg:
		m.subsErr = msg
		m.subsLoading = false
		return m, nil
	}
	switch m.screen {
	case screenInput:
		return m.updateInput(msg)
	case screenPipeline:
		return m.updatePipeline(msg)
	case screenSubs:
		return m.updateSubs(msg)
	case screenSettings:
		return m.updateSettings(msg)
	case screenRun:
		return m.updateRun(msg)
	case screenResult:
		return m.updateResult(msg)
	}
	return m, nil
}

// View renders the current screen and declares the alternate screen buffer.
// The six per-screen renderers still return plain strings; View only wraps the
// active one in a tea.View.
func (m *Model) View() tea.View {
	var s string
	switch m.screen {
	case screenInput:
		s = m.viewInput()
	case screenPipeline:
		s = m.viewPipeline()
	case screenSubs:
		s = m.viewSubs()
	case screenSettings:
		s = m.viewSettings()
	case screenRun:
		s = m.viewRun()
	case screenResult:
		s = m.viewResult()
	}
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}

// --- input screen ------------------------------------------------------------

func (m *Model) updateInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.Code {
		case tea.KeyEsc:
			return m, tea.Quit
		case tea.KeyUp:
			if m.sel > 0 {
				m.sel--
			}
			return m, nil
		case tea.KeyDown:
			if n := len(m.filtered()); m.sel < n-1 {
				m.sel++
			}
			return m, nil
		case tea.KeyEnter:
			if list := m.filtered(); len(list) > 0 && m.sel < len(list) {
				m.inputPath = list[m.sel]
			} else if t := strings.TrimSpace(m.filter.Value()); t != "" {
				m.inputPath = resolvePath(t, m.cfg.MediaDir)
			} else {
				return m, nil
			}
			m.screen = screenPipeline
			m.probeLoading = true
			m.probeErr = nil
			return m, m.runProbe()
		}
	}
	m.filter, cmd = m.filter.Update(msg)
	if m.sel >= len(m.filtered()) {
		m.sel = len(m.filtered()) - 1
	}
	return m, cmd
}

func (m *Model) viewInput() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("quickdv — input file"))
	b.WriteString("\n")
	if m.filesLoading {
		b.WriteString(dimStyle.Render("  loading file list…\n"))
	} else if m.filesErr != nil {
		b.WriteString(errStyle.Render(fmt.Sprintf("  couldn't list files: %v\n", m.filesErr)))
	}
	b.WriteString("  " + m.filter.View() + "\n")
	if m.filesErr == nil {
		list := m.filtered()
		for i, p := range list {
			if i == m.sel {
				b.WriteString(selStyle.Render("  ▸ " + p))
			} else {
				b.WriteString("    " + p)
			}
			b.WriteString("\n")
		}
		if len(m.files) > 0 && len(list) == 0 {
			b.WriteString(dimStyle.Render("  (no matches — press enter to use the typed path)\n"))
		}
	}
	b.WriteString(hintStyle.Render(
		fmt.Sprintf("\n%d files · dir: %s", len(m.files), m.cfg.MediaDir)))
	b.WriteString(hintStyle.Render("\n↑↓ select · type to filter · enter continue · esc quit"))
	return b.String()
}

// filtered returns the file list narrowed by the filter text (empty filter
// shows everything).
func (m *Model) filtered() []string {
	f := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	if f == "" {
		return m.files
	}
	var out []string
	for _, p := range m.files {
		if strings.Contains(strings.ToLower(p), f) {
			out = append(out, p)
		}
	}
	return out
}

// resolvePath resolves a typed path against the media dir (/data inside the
// container): relative paths resolve under it, absolute paths pass through.
func resolvePath(p, mediaDir string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return strings.TrimRight(mediaDir, "/") + "/" + p
}

// --- pipeline screen -----------------------------------------------------------

func (m *Model) runProbe() tea.Cmd {
	path := m.inputPath
	return func() tea.Msg {
		res, err := host.Probe(path)
		if err != nil {
			return probeErrMsg(err)
		}
		return probeMsg{res: res}
	}
}

func (m *Model) updatePipeline(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.Code {
	case tea.KeyEsc:
		m.screen = screenInput
		return m, nil
	case tea.KeyUp, tea.KeyLeft:
		if m.pipeSel > 0 {
			m.pipeSel--
		}
		m.pipeline = pipelineOpts[m.pipeSel].id
		return m, nil
	case tea.KeyDown, tea.KeyRight:
		if m.pipeSel < len(pipelineOpts)-1 {
			m.pipeSel++
		}
		m.pipeline = pipelineOpts[m.pipeSel].id
		return m, nil
	case tea.KeyEnter:
		if m.probeErr != nil {
			return m, nil
		}
		if m.pipeline == "subs" {
			m.enterSubs()
			return m, m.fetchSubs()
		}
		m.enterSettings()
		m.screen = screenSettings
		return m, m.fields[0].Focus()
	}
	return m, nil
}

// enterSubs resets the subs screen state and moves there.
func (m *Model) enterSubs() {
	m.subs = nil
	m.subsErr = nil
	m.subsLoading = true
	m.subSel = 0
	m.screen = screenSubs
}

// fetchSubs runs the async PGS subtitle track listing.
func (m *Model) fetchSubs() tea.Cmd {
	path := m.inputPath
	return func() tea.Msg {
		tracks, err := host.ListPGSSubtitleTracks(path)
		if err != nil {
			return subsErrMsg(err)
		}
		return subsMsg{tracks: tracks}
	}
}

func (m *Model) updateSubs(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.Code {
	case tea.KeyEsc:
		m.screen = screenPipeline
		return m, nil
	case tea.KeyUp:
		if m.subSel > 0 {
			m.subSel--
		}
		return m, nil
	case tea.KeyDown:
		if m.subSel < len(m.subs)-1 {
			m.subSel++
		}
		return m, nil
	case tea.KeyEnter:
		if m.subsErr == nil && len(m.subs) > 0 && m.subSel < len(m.subs) {
			return m.startSubsRun()
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) viewSubs() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("quickdv — pick a PGS subtitle track"))
	b.WriteString("\n\n  " + labelStyle.Render("input   ") + " " + m.inputPath)
	if m.subsLoading {
		b.WriteString("\n\n  " + dimStyle.Render("listing PGS subtitle tracks…"))
		b.WriteString("\n\n" + hintStyle.Render("esc — go back"))
		return b.String()
	}
	if m.subsErr != nil {
		b.WriteString("\n\n  " + errStyle.Render("probe failed: "+m.subsErr.Error()))
		b.WriteString("\n\n  " + hintStyle.Render("esc — go back"))
		return b.String()
	}
	if len(m.subs) == 0 {
		b.WriteString("\n\n  " + dimStyle.Render("no PGS subtitle tracks in this file"))
		b.WriteString("\n\n" + hintStyle.Render("esc — go back"))
		return b.String()
	}
	for i, s := range m.subs {
		label := subTrackLabel(s)
		if i == m.subSel {
			b.WriteString("\n" + selStyle.Render("  ▸ "+label))
		} else {
			b.WriteString("\n    " + label)
		}
	}
	b.WriteString("\n\n  " + hintStyle.Render("↑↓ select · enter extract → .sup + .srt (OCR) · esc back"))
	return b.String()
}

// subTrackLabel renders one PGS track for the picker, e.g. "PGS [eng] English".
func subTrackLabel(s host.PGSSubtitle) string {
	label := "PGS"
	if s.Language != "" {
		label += "  [" + s.Language + "]"
	}
	if s.Title != "" {
		label += "  " + s.Title
	}
	return label
}

// startSubsRun launches the PGS extraction + OCR pipeline and moves to the run
// screen. The selected track's 0:s:<Index> ordinal goes to ffmpeg; its language
// goes to the English-only OCR gate (empty falls back to eng there).
func (m *Model) startSubsRun() (tea.Model, tea.Cmd) {
	tr := m.subs[m.subSel]
	cfg := host.PipelineConfig{
		MediaDir: m.cfg.MediaDir,
		Input:    m.inputPath,
		OutDir:   "", // next to the input
		Pipeline: "subs",
		SubTrack: tr.Index,
		SubLang:  tr.Language,
	}
	stream, err := host.StartPipeline(cfg, m.probe)
	if err != nil {
		m.streamErr = err
		m.screen = screenResult
		return m, nil
	}
	m.stream = stream
	m.logBuf = nil
	m.stage = 0
	m.progress = -1
	m.skipped = false
	m.screen = screenRun
	return m, m.pump()
}

func (m *Model) viewPipeline() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("quickdv — pick a pipeline"))
	b.WriteString("\n\n  " + labelStyle.Render("input   ") + " " + m.inputPath)
	if m.probeLoading {
		b.WriteString("\n\n  " + dimStyle.Render("probing input…"))
		b.WriteString("\n\n" + hintStyle.Render("esc — go back"))
		return b.String()
	}
	if m.probeErr != nil {
		b.WriteString("\n\n  " + errStyle.Render("probe failed: "+m.probeErr.Error()))
		b.WriteString("\n\n  " + hintStyle.Render("esc — go back"))
		return b.String()
	}
	p := m.probe
	b.WriteString("\n  " + labelStyle.Render("title   ") + " " + orDash(p.Title))
	b.WriteString("\n  " + labelStyle.Render("video   ") + fmt.Sprintf("%dx%d · %s", p.Width, p.Height, fmtDuration(p.Duration)))
	b.WriteString("\n  " + labelStyle.Render("codec   ") + " " + codecDecodeLabel(p))
	dv := "none"
	if p.HasDV {
		dv = "present"
		if p.DVP7 {
			dv = "Profile 7 (EL present)"
		}
	}
	b.WriteString("\n  " + labelStyle.Render("dolby   ") + " " + dv)
	b.WriteString("\n\n  " + labelStyle.Render("pipeline"))
	for _, o := range pipelineOpts {
		b.WriteString("\n" + m.pipelineOpt(o.id, o.label))
	}
	if m.pipeline == "dv" && !p.DVP7 {
		b.WriteString("\n\n  " + warnStyle.Render("⚠ input doesn't look like DV P7 — the dv pipeline will likely fail"))
	}
	if m.pipeline == "4k" && p.HasDV {
		b.WriteString("\n\n  " + warnStyle.Render("⚠ input has Dolby Vision — the 4k pipeline does not preserve it"))
	}
	b.WriteString("\n\n  " + hintStyle.Render("↑↓/←→ switch · enter continue · esc back"))
	return b.String()
}

func (m *Model) pipelineOpt(id, label string) string {
	if id == m.pipeline {
		return selStyle.Render("  ▶ " + label)
	}
	return dimStyle.Render("    " + label)
}

// --- settings screen -------------------------------------------------------------

// settingsLabels is the settings screen field order, matching m.fields.
var settingsLabels = [5]string{"preset", "global_quality", "encoder", "output dir", "subs"}

func (m *Model) enterSettings() {
	m.fields = nil
	for _, v := range []string{m.cfg.Preset, m.cfg.GlobalQuality, m.cfg.Encoder, m.cfg.OutDir, m.cfg.Subs} {
		ti := textinput.New()
		ti.SetValue(v)
		m.fields = append(m.fields, ti)
	}
	m.field = 0
}

func (m *Model) updateSettings(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if key, ok := msg.(tea.KeyPressMsg); ok {
		// Tab and shift+tab share the same key code, so tab navigation needs a
		// modifier check rather than a plain code switch case.
		if key.Code == tea.KeyTab {
			if key.Mod.Contains(tea.ModShift) {
				m.fields[m.field].Blur()
				m.field = (m.field - 1 + len(m.fields)) % len(m.fields)
			} else {
				m.fields[m.field].Blur()
				m.field = (m.field + 1) % len(m.fields)
			}
			m.fields[m.field].Focus()
			return m, nil
		}
		switch key.Code {
		case tea.KeyEsc:
			m.screen = screenPipeline
			return m, nil
		case tea.KeyDown:
			m.fields[m.field].Blur()
			m.field = (m.field + 1) % len(m.fields)
			m.fields[m.field].Focus()
			return m, nil
		case tea.KeyUp:
			m.fields[m.field].Blur()
			m.field = (m.field - 1 + len(m.fields)) % len(m.fields)
			m.fields[m.field].Focus()
			return m, nil
		case tea.KeyEnter:
			return m.startRun()
		}
	}
	m.fields[m.field], cmd = m.fields[m.field].Update(msg)
	return m, cmd
}

func (m *Model) viewSettings() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("quickdv — encoder settings"))
	b.WriteString("\n\n  " + labelStyle.Render("input   ") + " " + m.inputPath)
	b.WriteString("\n  " + labelStyle.Render("pipeline") + " " + m.pipeline)
	for i, l := range settingsLabels {
		mark := " "
		if i == m.field {
			mark = "▸"
		}
		b.WriteString(fmt.Sprintf("\n  %s %-14s %s", selStyle.Render(mark), l, m.fields[i].View()))
	}
	b.WriteString("\n\n  " + hintStyle.Render("subs: copy | drop (cleared = default) · tab/↑↓ navigate · enter start · esc back"))
	return b.String()
}

// buildPipelineConfig assembles the pipeline config from the settings fields.
// Cleared fields fall back to the config defaults; an unrecognized subs value
// is an error (the run is blocked rather than guessed at).
func (m *Model) buildPipelineConfig() (host.PipelineConfig, error) {
	keep, err := host.ParseSubs(strings.TrimSpace(m.fields[4].Value()))
	if err != nil {
		return host.PipelineConfig{}, err
	}
	return host.PipelineConfig{
		MediaDir:      m.cfg.MediaDir,
		Input:         m.inputPath,
		OutDir:        strings.TrimSpace(m.fields[3].Value()),
		Device:        m.cfg.Device,
		Encoder:       valueOrDefault(strings.TrimSpace(m.fields[2].Value()), m.cfg.Encoder),
		Preset:        valueOrDefault(strings.TrimSpace(m.fields[0].Value()), m.cfg.Preset),
		GlobalQuality: valueOrDefault(strings.TrimSpace(m.fields[1].Value()), m.cfg.GlobalQuality),
		Pipeline:      m.pipeline,
		KeepSubs:      keep,
	}, nil
}

// startRun launches the transcode pipeline directly and moves to the run
// screen. Cleared settings fields fall back to the config defaults.
func (m *Model) startRun() (tea.Model, tea.Cmd) {
	cfg, err := m.buildPipelineConfig()
	if err != nil {
		m.streamErr = err
		m.screen = screenResult
		return m, nil
	}
	stream, err := host.StartPipeline(cfg, m.probe)
	if err != nil {
		m.streamErr = err
		m.screen = screenResult
		return m, nil
	}
	m.stream = stream
	m.logBuf = nil
	m.stage = 0
	m.progress = -1
	m.skipped = false
	m.screen = screenRun
	return m, m.pump()
}

// valueOrDefault returns v if non-empty, else def — the "cleared field =
// default" rule the old config.sh ${VAR:-default} form gave.
func valueOrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// --- result screen ----------------------------------------------------------------

func (m *Model) updateResult(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.Code {
		case tea.KeyEnter, tea.KeyEsc:
			return m, tea.Quit
		}
		if key.Code == 'c' && key.Mod.Contains(tea.ModCtrl) {
			return m, tea.Quit
		}
		if key.String() == "q" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *Model) viewResult() string {
	var b strings.Builder
	var status string
	switch {
	case m.streamErr != nil:
		status = errStyle.Render("ERROR — couldn't start: " + m.streamErr.Error())
	case m.cancelled:
		status = warnStyle.Render("CANCELLED — the run was stopped")
	case m.doneCode == 0:
		if m.skipped {
			status = okStyle.Render("DONE — skipped (output already exists)")
		} else {
			status = okStyle.Render("DONE")
		}
	default:
		status = errStyle.Render(fmt.Sprintf("FAILED — exit code %d", m.doneCode))
	}
	b.WriteString(titleStyle.Render("quickdv — result"))
	b.WriteString("\n\n  " + status)
	b.WriteString("\n\n")
	b.WriteString(m.renderLog())
	b.WriteString(hintStyle.Render("enter — quit"))
	return b.String()
}

// --- helpers -----------------------------------------------------------------------

func (m *Model) appendLog(line string) {
	// ffmpeg stats lines rewrite one line in place; coalesce consecutive ones
	// so the buffer doesn't fill with one line per progress tick and real log
	// lines scroll out of view.
	if isStatsLine(line) && len(m.logBuf) > 0 && isStatsLine(m.logBuf[len(m.logBuf)-1]) {
		m.logBuf[len(m.logBuf)-1] = line
		return
	}
	m.logBuf = append(m.logBuf, line)
	if len(m.logBuf) > 30 {
		m.logBuf = m.logBuf[len(m.logBuf)-30:]
	}
}

func isStatsLine(line string) bool {
	return strings.Contains(line, "frame=") && ftimeRe.MatchString(line)
}

func (m *Model) renderLog() string {
	var b strings.Builder
	for _, l := range m.logBuf {
		switch {
		case strings.HasPrefix(l, ">> "), strings.HasPrefix(l, "Step "):
			b.WriteString(selStyle.Render(l))
		case strings.HasPrefix(l, "==="):
			b.WriteString(lipgloss.NewStyle().Bold(true).Render(l))
		default:
			b.WriteString(l)
		}
		b.WriteString("\n")
	}
	if len(m.logBuf) == 0 {
		b.WriteString(dimStyle.Render("  (no output yet)\n"))
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// codecDecodeLabel renders the input's video codec plus which decoder will be
// used for it, e.g. "hevc · QSV hw decode" or "vc1 · software decode".
func codecDecodeLabel(p *host.ProbeResult) string {
	codec := p.VideoCodec
	if codec == "" {
		codec = "(unknown)"
	}
	if p.HwDecode() {
		return codec + " · QSV hw decode"
	}
	return codec + " · software decode"
}

func short(p string) string {
	if len(p) <= 60 {
		return p
	}
	return "…" + p[len(p)-59:]
}

func fmtDuration(sec float64) string {
	if sec <= 0 {
		return "?"
	}
	total := int(sec)
	h, m := total/3600, total%3600/60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%dh %02dm %02ds", h, m, s)
	}
	return fmt.Sprintf("%02dm %02ds", m, s)
}

func fmtClock(sec float64) string {
	total := int(sec)
	return fmt.Sprintf("%02d:%02d:%02d", total/3600, total%3600/60, total%60)
}

func bar(p float64, w int) string {
	if p < 0 {
		p = 0
	}
	if p > 1 {
		p = 1
	}
	n := int(p*float64(w) + 0.5)
	filled := lipgloss.NewStyle().Foreground(lipgloss.Color("33")).Render(strings.Repeat("█", n))
	rest := dimStyle.Render(strings.Repeat("░", w-n))
	return filled + rest
}
