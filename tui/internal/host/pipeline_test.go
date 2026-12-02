package host

import (
	"fmt"
	"testing"
)

func TestResLabel(t *testing.T) {
	tests := []struct {
		height   int
		expected string
	}{
		{0, "4KUHD"},
		{2160, "4KUHD"},
		{4320, "4KUHD"},
		{1440, "1440p"},
		{1080, "1080p"},
		{720, "720p"},
		{576, "576p"},
		{480, "480p"},
		{3840, "3840p"},
		{250, "250p"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("height=%d", tt.height), func(t *testing.T) {
			if got := resLabel(tt.height); got != tt.expected {
				t.Errorf("resLabel(%d) = %v, want %v", tt.height, got, tt.expected)
			}
		})
	}
}
