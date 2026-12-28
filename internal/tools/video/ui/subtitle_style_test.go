package ui

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// ASS 覆盖标签解析后切成富文本片段并在视图里完整显示；用户自定义颜色优先级最高。
func TestASSStyledSubtitleRendering(t *testing.T) {
	c := newViewTestController()
	c.subtitleColor = domain.SubtitleColorYellow
	c.subtitleOutline = 2
	c.subtitlePosition = domain.SubtitlePosTop
	cues := domain.ParseASS([]byte(`[Script Info]
PlayResX: 1280
PlayResY: 720
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,{\c&H00FF00&\b1}绿色{\r}普通
`))
	if len(cues) != 1 || len(cues[0].Spans) != 2 {
		t.Fatalf("ASS spans = %+v", cues)
	}
	c.subtitleCues = cues
	c.subtitleSpans = cues[0].Spans
	c.subtitleAppearance = cues[0].Appearance
	c.subtitleText.Set(cues[0].Text)
	c.subtitleOn.Set(true)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if !tt.HasText("绿色普通") {
		t.Errorf("ASS 富文本未渲染: %q", tt.Texts())
	}
	st := c.CaptionStyle()
	if st.Color == nil || *st.Color != (color.RGBA{R: 255, G: 230, B: 120, A: 255}) {
		t.Errorf("自定义颜色未生效: %+v", st.Color)
	}
	if st.Outline != 2 || st.Position != "顶部" {
		t.Errorf("描边/位置 = %d / %q", st.Outline, st.Position)
	}
	// 无自定义颜色时回退到 ASS 样式颜色。
	c.subtitleColor = domain.SubtitleColorAuto
	if got := c.CaptionStyle().Color; got == nil || *got != (color.RGBA{R: 0, G: 255, B: 0, A: 255}) {
		t.Errorf("ASS 颜色未回退: %+v", got)
	}
}

// 截图烧录支持颜色、描边与顶部位置；即使字体缺失也不 panic。
func TestDrawCaptionOnImageWithStyle(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	_ = DrawCaptionOnImage(img, "样式字幕", CaptionStyle{
		Color: &red, Outline: 2, Position: "顶部", FontSize: 20,
	})
	_ = DrawCaptionOnImage(img, "样式字幕", CaptionStyle{
		Color: &red, Outline: 1, Position: "上移避让",
	})
}

// 带偏移的字幕查询与富文本片段转换保持一致。
func TestSubtitleSpansWithOffset(t *testing.T) {
	c := newViewTestController()
	c.subtitleOn.Set(true)
	cues := domain.ParseASS([]byte("[Events]\nFormat: Start, End, Text\nDialogue: 0:00:00.00,0:00:02.00,{\\c&HFF0000&}红字\n"))
	at := 500 * time.Millisecond
	c.subtitleCues = cues
	c.subtitleText.Set(domain.SubtitleAt(cues, at))
	c.subtitleSpans = domain.SubtitleSpansAt(cues, at)
	c.subtitleAppearance = domain.SubtitleAppearanceAt(cues, at)
	if c.subtitleText.Peek() != "红字" || len(c.subtitleSpans) != 1 {
		t.Errorf("spans = %q %+v", c.subtitleText.Peek(), c.subtitleSpans)
	}
	if c.subtitleSpans[0].Color != "#0000FF" {
		t.Errorf("ASS 颜色 = %q", c.subtitleSpans[0].Color)
	}
	uiSpans := c.subtitleUISpans()
	if len(uiSpans) != 1 || uiSpans[0].Text != "红字" {
		t.Errorf("subtitleUISpans = %+v", uiSpans)
	}
}
