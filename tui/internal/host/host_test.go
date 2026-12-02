package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListMKVs(t *testing.T) {
	dir := t.TempDir()
	mk := func(rel string) string {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Included: up to three levels below dir (find -maxdepth 3 semantics).
	mk("a.mkv")
	mk("sub/b.mkv")
	mk("sub/deep/c.mkv")
	// Excluded: too deep, or inside a transcoded/ dir at any level.
	mk("sub/deep/deeper/d.mkv")
	mk("transcoded/e.mkv")
	mk("sub/transcoded/f.mkv")
	// Ignored: not an mkv.
	mk("sub/notes.txt")

	got, err := ListMKVs(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{dir + "/a.mkv", dir + "/sub/b.mkv", dir + "/sub/deep/c.mkv"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestListMKVsMissingDir(t *testing.T) {
	if _, err := ListMKVs("/nonexistent-dir-xyz"); err == nil {
		t.Fatal("expected error for missing dir")
	}
}

func TestParsePGSSubtitles(t *testing.T) {
	// A text sub precedes the PGS subs: the ordinals must count it too.
	out := `[STREAM]
index=1
codec_name=h264
codec_type=video
[/STREAM]
[STREAM]
index=2
codec_name=mov_text
codec_type=subtitle
TAG:language=eng
TAG:title=English Text
[/STREAM]
[STREAM]
index=3
codec_name=hdmv_pgs_subtitle
codec_type=subtitle
TAG:language=eng
TAG:title=English
[/STREAM]
[STREAM]
index=4
codec_name=hdmv_pgs_subtitle
codec_type=subtitle
TAG:language=eng
TAG:title=English SDH
[/STREAM]
[STREAM]
index=5
codec_name=aac
codec_type=audio
[/STREAM]
`
	got := parsePGSSubtitles(out)
	if len(got) != 2 {
		t.Fatalf("got %d tracks, want 2: %+v", len(got), got)
	}
	want := []PGSSubtitle{
		{Index: 1, Language: "eng", Title: "English"},
		{Index: 2, Language: "eng", Title: "English SDH"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParsePGSSubtitlesNoPGS(t *testing.T) {
	out := `[STREAM]
index=2
codec_name=mov_text
codec_type=subtitle
TAG:language=eng
[/STREAM]
`
	if got := parsePGSSubtitles(out); len(got) != 0 {
		t.Fatalf("got %d tracks, want 0: %+v", len(got), got)
	}
}

func TestParseSubs(t *testing.T) {
	cases := []struct {
		in      string
		keep    bool
		wantErr bool
	}{
		{"", false, false}, // empty = default (drop)
		{"drop", false, false},
		{"Drop", false, false},
		{" copy ", true, false},
		{"COPY", true, false},
		{"transcode", false, true},
		{"keep", false, true},
	}
	for _, c := range cases {
		keep, err := ParseSubs(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseSubs(%q): expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseSubs(%q): unexpected error %v", c.in, err)
			continue
		}
		if keep != c.keep {
			t.Errorf("ParseSubs(%q) = %v, want %v", c.in, keep, c.keep)
		}
	}
}

func TestHwDecodeSupported(t *testing.T) {
	cases := []struct {
		codec string
		want  bool
	}{
		{"hevc", true},       // UHD Blu-ray
		{"h264", true},       // remuxed H.264
		{"mpeg2video", true}, // older / SD discs
		{"vc1", false},       // regular 1080p Blu-ray → must use the software decoder
		{"vc1_1", false},
		{"mpeg4", false},
		{"av1", false}, // not in the allowlist → safe software fallback
		{"", false},    // unknown → safe software fallback
	}
	for _, c := range cases {
		if got := hwDecodeSupported(c.codec); got != c.want {
			t.Errorf("hwDecodeSupported(%q) = %v, want %v", c.codec, got, c.want)
		}
	}
}

func TestHwAccelArgs(t *testing.T) {
	if got := hwAccelArgs(true, "/dev/dri/renderD128"); len(got) != 4 ||
		got[0] != "-hwaccel" || got[1] != "qsv" || got[2] != "-hwaccel_device" || got[3] != "/dev/dri/renderD128" {
		t.Errorf("hwAccelArgs(true) = %v", got)
	}
	if got := hwAccelArgs(false, "/dev/dri/renderD128"); got != nil {
		t.Errorf("hwAccelArgs(false) = %v, want nil", got)
	}
}

func TestParseProbeVideoCodec(t *testing.T) {
	// Regular 1080p Blu-ray: VC-1 video, DTS audio. codec_name precedes
	// codec_type within a stream, as ffprobe emits it.
	out := `[STREAM]
index=0
codec_name=vc1
codec_long_name=SMPTE VC-1
profile=Advanced
codec_type=video
width=1920
height=1080
TAG:language=eng
[/STREAM]
[STREAM]
index=1
codec_name=dts
codec_type=audio
TAG:title=Surround 5.1
[/STREAM]
[FORMAT]
TAG:title=Some Movie
duration=5400.0
[/FORMAT]
`
	p := parseProbe(out)
	if p.VideoCodec != "vc1" {
		t.Errorf("VideoCodec = %q, want vc1", p.VideoCodec)
	}
	if p.Width != 1920 || p.Height != 1080 {
		t.Errorf("size = %dx%d, want 1920x1080", p.Width, p.Height)
	}
	if p.Title != "Some Movie" {
		t.Errorf("Title = %q, want Some Movie", p.Title)
	}
	if p.HasDV || p.DVP7 {
		t.Errorf("DV flags set for plain VC-1: HasDV=%v DVP7=%v", p.HasDV, p.DVP7)
	}
}

func TestParseProbeVideoCodecDV(t *testing.T) {
	// UHD DV P7: HEVC video with DV side data → hw decode is safe.
	out := `[STREAM]
index=0
codec_name=hevc
profile=Main 10
codec_type=video
width=3840
height=2160
dv_profile=7
el_present_flag=1
[/STREAM]
`
	p := parseProbe(out)
	if p.VideoCodec != "hevc" {
		t.Errorf("VideoCodec = %q, want hevc", p.VideoCodec)
	}
	if !p.HasDV || !p.DVP7 {
		t.Errorf("DV flags = HasDV:%v DVP7:%v, want both true", p.HasDV, p.DVP7)
	}
	if !hwDecodeSupported(p.VideoCodec) {
		t.Errorf("hevc should be QSV-decodable")
	}
}
