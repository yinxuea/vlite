package viewerui

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 切换图片后底部地址栏必须跟着变（绑定 pathLbl 信号，而不是静态 c.Path 字段）。
func TestPathBarUpdatesOnImageSwitch(t *testing.T) {
	dir := t.TempDir()
	a := writeNamedPNG(t, dir, "a.png", 16, 16, color.RGBA{255, 0, 0, 255})
	b := writeNamedPNG(t, dir, "b.png", 16, 16, color.RGBA{0, 255, 0, 255})

	loaded, err := LoadForDisplay(a, 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, a, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	c.LoadDecoded(a, loaded)

	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	// 地址栏按钮的完整路径标签是唯一的（缩略图标签只有文件名）。
	if _, ok := tt.Find(a); !ok {
		t.Fatalf("path bar should show full path of a initially, texts=%q", tt.Texts())
	}

	// 切下一张：轻量信息立即可见，地址栏不应等完整解码才更新。
	c.Step(1)
	tt.Frame()
	if c.Path != b {
		t.Fatalf("Path after Step = %q, want %q", c.Path, b)
	}
	if _, ok := tt.Find(b); !ok {
		t.Fatalf("path bar should show full path of b after switch, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find(a); ok {
		t.Fatalf("old full path a should not remain in path bar, texts=%q", tt.Texts())
	}

	// 完整解码落定后仍然是新文件。
	waitROI(t, q, func() bool { return c.Path == b && c.LoadErr.Peek() == "" && c.rgba != nil })
	tt.Frame()
	if _, ok := tt.Find(b); !ok {
		t.Fatalf("path bar after decode should still show b, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find(a); ok {
		t.Fatalf("old path a should not reappear after decode, texts=%q", tt.Texts())
	}
}
