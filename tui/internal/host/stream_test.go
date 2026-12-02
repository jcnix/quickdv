package host

import (
	"strings"
	"testing"
)

// capture collects lines emitted by scanLines.
func scanCaptured(input string) []string {
	var lines []string
	scanLines(strings.NewReader(input), func(l string) { lines = append(lines, l) })
	return lines
}

func TestScanLinesSplitsOnCRAndLF(t *testing.T) {
	// ffmpeg -stats rewrites its line in place with \r; each update must
	// arrive as its own line (this is what drives the progress bar).
	got := scanCaptured("frame=  1 time=00:00:00.00\rframe=  2 time=00:00:00.04\r")
	want := []string{"frame=  1 time=00:00:00.00", "frame=  2 time=00:00:00.04"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScanLinesMixedTerminators(t *testing.T) {
	// \n, \r, CRLF, a lone \n left over after a \r in a previous read, and an
	// unterminated final line all coexist in real output.
	got := scanCaptured("a\nb\rc\r\nd\ne")
	want := []string{"a", "b", "c", "d", "e"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScanLinesDropsEmpty(t *testing.T) {
	got := scanCaptured("a\n\nb")
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
