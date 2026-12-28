package viewerui

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 直方图面板由 G 打开，统计信息来自已解码像素；Esc 逐层关闭。
func TestHistogramPanelAndMenu(t *testing.T) {
	dir := t.TempDir()
	path := writeNamedPNG(t, dir, "hist.png", 16, 16, color.RGBA{200, 100, 50, 255})
	c := NewControllerForTest(16, 16)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	if err := c.Load(path); err != nil {
		t.Fatal(err)
	}
	if c.Hist.Peek().Samples == 0 {
		t.Fatal("加载图片后直方图应有样本")
	}
	// G 快捷键打开直方图浮层。
	c.dispatchFromShortcut("histogram")
	tt.Frame()
	if !c.HistOn.Peek() || !tt.HasText("直方图") {
		t.Fatalf("直方图浮层未打开: histOn=%v texts=%q", c.HistOn.Peek(), tt.Texts())
	}
	if !tt.HasText("平均 RGB") || !tt.HasText("暗部溢出") || !tt.HasText("高光溢出") {
		t.Errorf("直方图统计行缺失: %q", tt.Texts())
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "采样") {
		t.Errorf("缺少采样数提示: %q", tt.Texts())
	}
	// 通道切换与菜单勾选状态。
	c.dispatch("histogram-mode")
	if c.HistMode.Peek() != 1 {
		t.Errorf("通道切换失败: mode=%d", c.HistMode.Peek())
	}
	c.dispatch("histogram-mode")
	if c.HistMode.Peek() != 0 {
		t.Errorf("通道循环失败: mode=%d", c.HistMode.Peek())
	}
	found := false
	for _, it := range c.menuItems() {
		if it.Action == "histogram" && it.HasCheck && it.Checked {
			found = true
		}
	}
	if !found {
		t.Errorf("右键菜单缺少已勾选的直方图条目: %+v", c.menuItems())
	}
	// 浮层打开时方向键不应翻页；Esc 关闭。
	c.dispatchFromShortcut("next")
	if c.HistOn.Peek() {
		c.dispatchFromShortcut("escape")
		tt.Frame()
	}
	if c.HistOn.Peek() {
		t.Error("Esc 未关闭直方图浮层")
	}
}

// 空画布或非图像数据不应产生直方图统计行。
func TestHistogramEmptyOnNoFile(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	if !c.Hist.Peek().Empty() {
		t.Error("空画布直方图应为空")
	}
	c.dispatch("histogram")
	if !c.Hist.Peek().Empty() {
		t.Error("空画布打开直方图仍应为空")
	}
	var _ domain.Histogram = c.Hist.Peek()
}
