package domain

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseSRT(t *testing.T) {
	srt := "\xEF\xBB\xBF1\r\n00:00:01,250 --> 00:00:03,500 X1:100 X2:200\r\n第一行\r\n第二行\r\n\r\n" +
		"2\r\n00:00:04.000 --> 00:00:05,000\r\nHello\r\n"
	cues := ParseSRT([]byte(srt))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != 1250*time.Millisecond || cues[0].End != 3500*time.Millisecond {
		t.Errorf("cue[0] time = %v..%v", cues[0].Start, cues[0].End)
	}
	if cues[0].Text != "第一行\n第二行" {
		t.Errorf("cue[0] text = %q", cues[0].Text)
	}
	if cues[1].Start != 4*time.Second || cues[1].Text != "Hello" {
		t.Errorf("cue[1] = %+v", cues[1])
	}
	if got := ParseSRT([]byte("bad\n00:00:01,000 -->\n\n")); len(got) != 0 {
		t.Errorf("malformed SRT should yield no cues, got %+v", got)
	}
}

func TestParseASS(t *testing.T) {
	ass := "[Script Info]\nTitle: test\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:01.23,0:00:02.50,Default,,0,0,0,,{\\an2\\pos(100,100)}有人, 说：\\N第二行\n" +
		"Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,{\\i1}斜体{\\i0}正文\\h结束\n"
	cues := ParseASS([]byte(ass))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != 1230*time.Millisecond || cues[0].End != 2500*time.Millisecond {
		t.Errorf("cue[0] time = %v..%v", cues[0].Start, cues[0].End)
	}
	if cues[0].Text != "有人, 说：\n第二行" {
		t.Errorf("cue[0] text = %q", cues[0].Text)
	}
	if cues[1].Text != "斜体正文 结束" {
		t.Errorf("cue[1] text = %q", cues[1].Text)
	}
}

func TestParseASSUTF16AndCustomFormat(t *testing.T) {
	// UTF-16LE BOM + 非默认列序（Text 在 Start 前）。
	src := "[Events]\r\nFormat: Text, Start, End\r\nDialogue: 你好,0:00:00.50,0:00:01.50\r\n"
	u := []uint16{0xFEFF}
	for _, r := range src {
		u = append(u, uint16(r))
	}
	var b []byte
	for _, v := range u {
		b = append(b, byte(v), byte(v>>8))
	}
	cues := ParseASS(b)
	if len(cues) != 1 || cues[0].Text != "你好" ||
		cues[0].Start != 500*time.Millisecond || cues[0].End != 1500*time.Millisecond {
		t.Fatalf("UTF-16/custom format = %+v", cues)
	}
}

func TestSubtitleAtBoundaries(t *testing.T) {
	cues := []SubtitleCue{
		{Start: 1 * time.Second, End: 2 * time.Second, Text: "A"},
		{Start: 2 * time.Second, End: 3 * time.Second, Text: "B"},
		{Start: 2500 * time.Millisecond, End: 4 * time.Second, Text: "C"},
	}
	cases := []struct {
		at   time.Duration
		want string
	}{
		{0, ""},
		{time.Second, "A"},
		{1999 * time.Millisecond, "A"},
		{2 * time.Second, "B"},
		{2600 * time.Millisecond, "B\nC"},
		{4 * time.Second, ""},
	}
	for _, tc := range cases {
		if got := SubtitleAt(cues, tc.at); got != tc.want {
			t.Errorf("SubtitleAt(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
}

// ASS 样式表与常用覆盖标签子集：颜色/字号/粗斜体/对齐/描边/位置/r 复位。
func TestParseASSOverrideTags(t *testing.T) {
	ass := `[Script Info]
PlayResX: 1280
PlayResY: 720

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, Bold, Italic, Alignment, Outline
Style: Default,Microsoft YaHei,32,&H00FFFFFF,0,0,2,1
Style: Sign,Microsoft YaHei,40,&H0000FFFF,-1,0,8,2

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,普通{\c&H00FF00&\b1\fs48}绿字加粗{\r}恢复
Dialogue: 0,0:00:04.00,0:00:06.00,Sign,,0,0,0,,{\pos(640,180)\an8\i1}顶部斜体
`
	cues := ParseASS([]byte(ass))
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2", len(cues))
	}
	if cues[0].Text != "普通绿字加粗恢复" {
		t.Errorf("plain text = %q", cues[0].Text)
	}
	if len(cues[0].Spans) != 3 {
		t.Fatalf("spans = %+v, want 3", cues[0].Spans)
	}
	if cues[0].Spans[0].Color != "#FFFFFF" || cues[0].Spans[0].FontSize != 32 {
		t.Errorf("base style = %+v", cues[0].Spans[0])
	}
	if cues[0].Spans[1].Color != "#00FF00" || !cues[0].Spans[1].Bold || cues[0].Spans[1].FontSize != 48 {
		t.Errorf("override span = %+v", cues[0].Spans[1])
	}
	if cues[0].Spans[2].Color != "#FFFFFF" || cues[0].Spans[2].Bold || cues[0].Spans[2].FontSize != 32 {
		t.Errorf("reset span = %+v", cues[0].Spans[2])
	}
	app := SubtitleAppearanceAt(cues, 5*time.Second)
	if !app.Bold || !app.Italic || app.Align != 8 || app.FontSize != 40 || app.Outline != 2 || app.Color != "#FFFF00" {
		t.Errorf("Sign appearance = %+v", app)
	}
	if !app.HasPos || math.Abs(app.PosX-0.5) > 0.001 || math.Abs(app.PosY-0.25) > 0.001 {
		t.Errorf("ASS \\pos normalized = (%v,%v) hasPos=%v", app.PosX, app.PosY, app.HasPos)
	}
	spans := SubtitleSpansAt(cues, 5*time.Second)
	if len(spans) != 1 || spans[0].Text != "顶部斜体" || !spans[0].Italic {
		t.Errorf("SubtitleSpansAt = %+v", spans)
	}
	if got := SubtitleAt(cues, 5*time.Second); got != "顶部斜体" {
		t.Errorf("SubtitleAt = %q", got)
	}
}

func TestFindSubtitlesAndLoad(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Movie.mp4")
	for _, name := range []string{"Movie.zh.srt", "movie.ass", "other.srt", "Movie_en.ssa"} {
		content := "1\n00:00:00,000 --> 00:00:01,000\nHi\n"
		if filepath.Ext(name) == ".ass" {
			content = "[Events]\nFormat: Start, End, Text\nDialogue: 0:00:00.00,0:00:01.00,Hi\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := FindSubtitles(video)
	want := []string{"movie.ass", "Movie.zh.srt", "Movie_en.ssa"}
	if len(got) != len(want) {
		t.Fatalf("FindSubtitles = %v, want %v", got, want)
	}
	for i := range want {
		if filepath.Base(got[i]) != want[i] {
			t.Errorf("FindSubtitles[%d] = %q, want %q", i, filepath.Base(got[i]), want[i])
		}
	}
	cues, err := LoadSubtitle(got[0])
	if err != nil || len(cues) != 1 || cues[0].Text != "Hi" {
		t.Errorf("LoadSubtitle = %+v, %v", cues, err)
	}
	if _, err := LoadSubtitle(video); err == nil {
		t.Error("video file should not load as subtitle")
	}
}
