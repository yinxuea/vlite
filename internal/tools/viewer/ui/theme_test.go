package viewerui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func themePixel(tt *ui.Tester) (r, g, b uint8) {
	img := tt.Image()
	// 800×600 窗口：标题栏 32px、缩略图条 84px、底栏 32px；画布区纵坐标约 32..484，
	// (10, 200) 落在画布空白背景上。
	c := img.RGBAAt(10, 200)
	return c.R, c.G, c.B
}

// 查看器主题必须跟随主程序浅/深色（共用 fluent 令牌），不再固定深色。
func TestViewerFollowsAppTheme(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	tt := ui.NewTesterWith(c.View(), 800, 600, ui.TesterOptions{Dark: false})
	tt.Frame()

	// 浅色主题背景 #F3F3F3。
	if r, g, b := themePixel(tt); r < 230 || g < 230 || b < 230 {
		t.Fatalf("light viewer background = (%d,%d,%d), want light #F3F3F3", r, g, b)
	}

	// 深色主题背景 #202020。
	tt.SetDark(true)
	tt.Frame()
	if r, g, b := themePixel(tt); r > 60 || g > 60 || b > 60 {
		t.Fatalf("dark viewer background = (%d,%d,%d), want dark #202020", r, g, b)
	}

	// 切回浅色仍然生效（不是一次性设置）。
	tt.SetDark(false)
	tt.Frame()
	if r, g, b := themePixel(tt); r < 230 || g < 230 || b < 230 {
		t.Fatalf("re-light viewer background = (%d,%d,%d), want light #F3F3F3", r, g, b)
	}
}
