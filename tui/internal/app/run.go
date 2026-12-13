package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ftimeRe matches the time= field in ffmpeg -stats lines
// (e.g. "frame=  123 fps=12.3 q=20.0 size=1234KiB time=00:01:02.34 ...").
var ftimeRe = regexp.MustCompile(`time=(\d+):(\d+):(\d+(?:\.\d+)?)`)

// updateRun handles live output while the transcode is running.
func (m *Model) updateRun(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case lineMsg:
		m.appendLog(string(msg))
		m.parseLine(string(msg))
		return m, m.pump()
	case streamDoneMsg:
		m.doneCode = msg.Code
		m.screen = screenResult
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "q" {
			if m.stream != nil {
				m.stream.Cancel()
			}
			m.cancelled = true
			m.doneCode = -1
			m.screen = screenResult
			return m, nil
		}
	}
	return m, m.pump()
}

// pump keeps delivering stream messages (lines, then the final exit code)
// to the program.
func (m *Model) pump() tea.Cmd {
	s := m.stream
	return func() tea.Msg {
		select {
		case l, ok := <-s.Ch:
			if !ok {
				return streamDoneMsg{Code: -1}
			}
			return lineMsg(l)
		case code, ok := <-s.Done:
			if !ok {
				return streamDoneMsg{Code: -1}
			}
			return streamDoneMsg{Code: code}
		}
	}
}

// parseLine tracks pipeline progress from the script output:
// the dv script prints "Step N:" markers (the 4k pipeline prints "=== ENCODE",
// subs "=== EXTRACT" then "=== OCR"), and ffmpeg prints -stats lines while
// encoding.
func (m *Model) parseLine(line string) {
	switch {
	case strings.HasPrefix(line, "Step 1:"):
		m.stage = 1
	case strings.HasPrefix(line, "Step 2:"):
		m.stage = 2
		m.progress = 0
	case strings.HasPrefix(line, "Step 3:"):
		m.stage = 3
		m.progress = -1
	case strings.HasPrefix(line, "Step 4:"):
		m.stage = 4
		m.progress = -1
	case strings.HasPrefix(line, "=== ENCODE"):
		m.stage = 1
		m.progress = 0
	case strings.HasPrefix(line, "=== EXTRACT"):
		m.stage = 1
		m.progress = -1
	case strings.HasPrefix(line, "=== OCR"):
		m.stage = 2
		m.progress = -1
	case strings.HasPrefix(line, "=== DONE"):
		m.stage = 5
		if m.progress > 0 {
			m.progress = 1
		}
	case strings.Contains(line, "SKIP (already exists)"):
		m.stage = 5
		m.skipped = true
	}
	// Last occurrence: a line can carry several stats updates (e.g. when a
	// \r-terminated update and a \n-terminated one land in the same read),
	// and the newest is the one that matters.
	if i := strings.LastIndex(line, "frame="); i >= 0 {
		if sm := ftimeRe.FindStringSubmatch(line[i:]); sm != nil {
			if dur := m.probeDuration(); dur > 0 {
				sec, err := parseHMS(sm[1], sm[2], sm[3])
				if err == nil {
					p := sec / dur
					if p > 1 {
						p = 1
					}
					if p >= m.progress {
						m.progress = p
					}
				}
			}
		}
	}
}

func (m *Model) probeDuration() float64 {
	if m.probe == nil {
		return 0
	}
	return m.probe.Duration
}

// showProgress reports whether a progress bar is meaningful right now:
// during the encode step (step 2 for dv, the single step for 4k) and only
// when the probe knows the input duration.
func (m *Model) showProgress() bool {
	if m.pipeline == "subs" {
		return false
	}
	if m.probeDuration() <= 0 || m.progress < 0 {
		return false
	}
	if m.pipeline == "dv" {
		return m.stage == 2
	}
	return m.stage == 1
}

// stageLine renders the stage indicator, highlighting the current step and
// dimming/completing the rest.
func (m *Model) stageLine(names []string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		switch {
		case i+1 < m.stage || m.stage == 5:
			parts[i] = okStyle.Render(n + " ✓")
		case i+1 == m.stage:
			parts[i] = selStyle.Render("▸ " + n)
		default:
			parts[i] = dimStyle.Render(n)
		}
	}
	return strings.Join(parts, "  ")
}

func (m *Model) viewRun() string {
	var b strings.Builder
	verb := "transcoding"
	if m.pipeline == "subs" {
		verb = "converting PGS subtitles"
	}
	b.WriteString(titleStyle.Render(fmt.Sprintf("%s — %s (%s)", verb, short(m.inputPath), m.pipeline)))
	b.WriteString("\n  ")
	switch m.pipeline {
	case "dv":
		b.WriteString(m.stageLine([]string{"1 RPU", "2 ENCODE", "3 INJECT", "4 MUX"}))
	case "subs":
		b.WriteString(m.stageLine([]string{"EXTRACT", "OCR"}))
	default:
		b.WriteString(m.stageLine([]string{"ENCODE"}))
	}
	if m.showProgress() {
		pct := int(m.progress * 100)
		b.WriteString("\n  " + bar(m.progress, 30) +
			fmt.Sprintf(" %3d%%  %s / %s", pct, fmtClock(m.progress*m.probeDuration()), fmtDuration(m.probeDuration())))
	}
	b.WriteString("\n\n")
	b.WriteString(m.renderLog())
	b.WriteString(hintStyle.Render("q — cancel"))
	return b.String()
}

func parseHMS(h, mi, s string) (float64, error) {
	hi, _ := strconv.Atoi(h)
	miN, _ := strconv.Atoi(mi)
	si, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	return float64(hi*3600+miN*60) + si, nil
}
