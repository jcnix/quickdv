package app

import (
	"testing"

	"quickdv/internal/host"
)

func TestParseLineDVStages(t *testing.T) {
	m := &Model{pipeline: "dv", probe: &host.ProbeResult{Duration: 100}}

	m.parseLine("=== STARTING P7 -> P8.1 CONVERT: Foo")
	m.parseLine("Step 1: Extracting and converting RPU to P8.1...")
	if m.stage != 1 {
		t.Errorf("after Step 1: stage = %d, want 1", m.stage)
	}

	m.parseLine("Step 2: Decoding and re-encoding base layer with hevc_qsv...")
	if m.stage != 2 || m.progress != 0 {
		t.Errorf("after Step 2: stage=%d progress=%v, want 2/0", m.stage, m.progress)
	}

	m.parseLine("frame=  10 fps=1.0 q=20.0 size=N/A time=00:00:50.00 bitrate=N/A speed=1.0x")
	if m.progress != 0.5 {
		t.Errorf("progress = %v, want 0.5", m.progress)
	}

	m.parseLine("Step 3: Injecting RPU into HEVC stream...")
	if m.stage != 3 || m.progress >= 0 {
		t.Errorf("after Step 3: stage=%d progress=%v, want 3/<0", m.stage, m.progress)
	}

	m.parseLine("Step 4: Muxing into final MKV with mkvmerge...")
	if m.stage != 4 {
		t.Errorf("after Step 4: stage = %d, want 4", m.stage)
	}

	m.parseLine("=== DONE: /srv/out/Foo-4KUHD-hevc.mkv")
	// Muxing (step 4) isn't tracked, so progress was reset after step 2
	// and stays hidden at DONE.
	if m.stage != 5 || m.progress >= 0 {
		t.Errorf("after DONE: stage=%d progress=%v, want 5/<0", m.stage, m.progress)
	}
}

func TestParseLine4kEncode(t *testing.T) {
	m := &Model{pipeline: "4k", probe: &host.ProbeResult{Duration: 200}}

	m.parseLine("=== ENCODE: Foo")
	if m.stage != 1 || m.progress != 0 {
		t.Errorf("after ENCODE: stage=%d progress=%v, want 1/0", m.stage, m.progress)
	}

	m.parseLine("frame= 123 fps=5.0 q=20.0 size=1234KiB time=00:01:40.00 bitrate=5120kbits/s")
	if m.progress != 0.5 { // 100s of 200s
		t.Errorf("progress = %v, want 0.5", m.progress)
	}
}

func TestParseLineLastStatsWins(t *testing.T) {
	// When a single line carries several stats updates (a \r update and a
	// \n update landing in the same read), the newest one drives progress.
	m := &Model{pipeline: "dv", probe: &host.ProbeResult{Duration: 100}, stage: 2, progress: 0}
	m.parseLine("frame=  1 time=00:00:05.00 frame=  4 time=00:00:20.00")
	if m.progress != 0.2 {
		t.Errorf("progress = %v, want 0.2 (last time=, not first)", m.progress)
	}
}

func TestParseLineSkip(t *testing.T) {
	m := &Model{pipeline: "dv"}
	m.parseLine("SKIP (already exists): /srv/out/Foo.mkv")
	if !m.skipped || m.stage != 5 {
		t.Errorf("skipped=%v stage=%d, want true/5", m.skipped, m.stage)
	}
}

func TestShowProgress(t *testing.T) {
	// dv: only during step 2, and only with a known duration
	m := &Model{pipeline: "dv", probe: &host.ProbeResult{Duration: 100}, stage: 2, progress: 0.5}
	if !m.showProgress() {
		t.Error("dv stage 2 with duration: want progress shown")
	}
	m.stage = 4
	if m.showProgress() {
		t.Error("dv stage 4: want no progress")
	}
	m.probe = &host.ProbeResult{} // unknown duration
	m.stage = 2
	if m.showProgress() {
		t.Error("unknown duration: want no progress")
	}

	// 4k: during the encode stage
	m = &Model{pipeline: "4k", probe: &host.ProbeResult{Duration: 100}, stage: 1, progress: 0.1}
	if !m.showProgress() {
		t.Error("4k encode stage: want progress shown")
	}
}

func TestAppendLogCoalescesStats(t *testing.T) {
	m := &Model{}
	m.appendLog("Step 2: Decoding and re-encoding base layer with hevc_qsv...")
	m.appendLog("frame=  1 time=00:00:01.00")
	m.appendLog("frame=  2 time=00:00:02.00") // coalesces with the previous
	m.appendLog("some warning")
	m.appendLog("frame=  3 time=00:00:03.00") // new stats line after a non-stats line

	want := []string{
		"Step 2: Decoding and re-encoding base layer with hevc_qsv...",
		"frame=  2 time=00:00:02.00",
		"some warning",
		"frame=  3 time=00:00:03.00",
	}
	if len(m.logBuf) != len(want) {
		t.Fatalf("logBuf = %q, want %q", m.logBuf, want)
	}
	for i := range want {
		if m.logBuf[i] != want[i] {
			t.Errorf("logBuf[%d] = %q, want %q", i, m.logBuf[i], want[i])
		}
	}
}

func TestResolvePath(t *testing.T) {
	cases := []struct {
		in, remoteDir, want string
	}{
		{"/abs/path.mkv", "/r", "/abs/path.mkv"},
		{"rel.mkv", "/r", "/r/rel.mkv"},
		{"sub/rel.mkv", "/r/", "/r/sub/rel.mkv"},
	}
	for _, c := range cases {
		if got := resolvePath(c.in, c.remoteDir); got != c.want {
			t.Errorf("resolvePath(%q, %q) = %q, want %q", c.in, c.remoteDir, got, c.want)
		}
	}
}

func TestParseHMS(t *testing.T) {
	sec, err := parseHMS("1", "02", "03.50")
	if err != nil {
		t.Fatal(err)
	}
	if sec != 3723.5 {
		t.Errorf("parseHMS = %v, want 3723.5", sec)
	}
}
