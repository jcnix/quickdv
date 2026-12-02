package host

import (
	"bufio"
	"io"
)

// Stream carries the live output of a transcode run.
//
// Ch delivers one output line at a time; Done receives exactly one value (the
// exit code) after the last line has been drained, then closes. The ordering
// guarantee (all lines before Done) is what lets the UI show a complete log on
// the result screen.
type Stream struct {
	Ch   chan string
	Done chan int

	r *runner
}

// StartPipeline launches the transcode pipeline (ffmpeg / dovi_tool /
// mkvmerge) directly on this machine — i.e. inside the quickdv container — and
// streams its combined output. There is no bash or nested docker: the TUI owns
// the pipeline (see pipeline.go). probe may be nil; the runner re-probes the
// input for its title in that case.
func StartPipeline(cfg PipelineConfig, probe *ProbeResult) (*Stream, error) {
	s := &Stream{
		Ch:   make(chan string, 128),
		Done: make(chan int, 1),
	}
	r := &runner{emit: func(line string) { s.Ch <- line }}
	s.r = r
	go func() {
		code := runPipeline(r, cfg, probe)
		s.Done <- code
		close(s.Ch)
		close(s.Done)
	}()
	return s, nil
}

// Cancel kills the currently-running pipeline child (ffmpeg, dovi_tool, or
// mkvmerge) so a cancelled job doesn't keep encoding in the background.
func (s *Stream) Cancel() {
	if s.r != nil {
		s.r.killActive()
	}
}

// scanLines reads lines from r and forwards each to emit. Used to stream a
// pipeline child's stdout/stderr live (the ffmpeg -stats lines are what drive
// the progress bar). Lines are split on both \n and \r: ffmpeg rewrites its
// stats line in place with \r, and those updates must arrive as individual
// lines for the progress bar to move.
func scanLines(r io.Reader, emit func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	sc.Split(splitCRorLF)
	for sc.Scan() {
		if line := sc.Text(); line != "" {
			emit(line)
		}
	}
}

// splitCRorLF is like bufio.ScanLines but also treats a lone \r as a line
// terminator (needed for ffmpeg's \r-based stats line). CRLF sequences yield
// a single line; a \r and \n that land in separate reads yield one line plus
// one empty line (which scanLines drops).
func splitCRorLF(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\n':
			return i + 1, data[:i], nil
		case '\r':
			if i+1 < len(data) && data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			return i + 1, data[:i], nil
		}
	}
	return 0, nil, nil
}
