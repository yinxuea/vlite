package viewerui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// newMotionTestController 造一个带 Tester 的控制器，供浮层显隐动效测试使用。
func newMotionTestController(t *testing.T) (*Controller, *ui.Tester) {
	t.Helper()
	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	return c, tt
}

// 信息面板的居中容器带 viewerFadeMotion：淡入 150ms、淡出 100ms；
// 退出动画结束后节点移除，tt.Animating() 归假。遮罩无动画，避免退出期间拦截点击。
func TestOverlayFadeInAndOut(t *testing.T) {
	c, tt := newMotionTestController(t)

	c.InfoOn.Set(true)
	tt.Frame()
	if !tt.HasExactText("图片信息") {
		t.Fatalf("info panel should appear, texts=%q", tt.Texts())
	}
	if !tt.Animating() {
		t.Error("showing info panel should animate its fade-in")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.Animating() {
		t.Error("info panel fade-in should finish within 250ms")
	}
	if !tt.HasExactText("图片信息") {
		t.Fatal("info panel should stay visible after fade-in")
	}

	c.InfoOn.Set(false)
	tt.Frame()
	if !tt.Animating() {
		t.Error("hiding info panel should animate its fade-out")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.Animating() {
		t.Error("info panel fade-out should finish within 250ms")
	}
	if tt.HasExactText("图片信息") {
		t.Fatalf("info panel should disappear after fade-out, texts=%q", tt.Texts())
	}
}

// 错误面板同样走淡入淡出，且退出后节点消失（PassThrough 保持画布交互）。
func TestErrorPanelFadeInAndOut(t *testing.T) {
	c, tt := newMotionTestController(t)

	c.LoadErr.Set("测试解码失败")
	tt.Frame()
	if !tt.HasText("无法显示这张图片") || !tt.HasText("测试解码失败") {
		t.Fatalf("error panel should appear, texts=%q", tt.Texts())
	}
	if !tt.Animating() {
		t.Error("showing error panel should animate its fade-in")
	}
	tt.Advance(250 * time.Millisecond)

	c.LoadErr.Set("")
	tt.Frame()
	if !tt.Animating() {
		t.Error("hiding error panel should animate its fade-out")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("无法显示这张图片") {
		t.Fatalf("error panel should disappear after fade-out, texts=%q", tt.Texts())
	}
}

// ReduceMotion 下浮层立即出现/消失，不产生动画（viewerNoMotion 负时长令牌）。
func TestOverlayFadeRespectsReduceMotion(t *testing.T) {
	c, tt := newMotionTestController(t)
	tt.SetReduceMotion(true)

	c.InfoOn.Set(true)
	tt.Frame()
	if !tt.HasExactText("图片信息") {
		t.Fatalf("info panel should appear with ReduceMotion, texts=%q", tt.Texts())
	}
	if tt.Animating() {
		t.Error("ReduceMotion should not animate info panel fade-in")
	}

	c.InfoOn.Set(false)
	tt.Frame()
	if tt.HasExactText("图片信息") {
		t.Fatalf("info panel should disappear immediately with ReduceMotion, texts=%q", tt.Texts())
	}
	if tt.Animating() {
		t.Error("ReduceMotion should not animate info panel fade-out")
	}

	c.LoadErr.Set("测试解码失败")
	tt.Frame()
	if !tt.HasText("无法显示这张图片") {
		t.Fatal("error panel should appear immediately with ReduceMotion")
	}
	if tt.Animating() {
		t.Error("ReduceMotion should not animate error panel fade-in")
	}
	c.LoadErr.Set("")
	tt.Frame()
	if tt.HasText("无法显示这张图片") {
		t.Fatal("error panel should disappear immediately with ReduceMotion")
	}
	if tt.Animating() {
		t.Error("ReduceMotion should not animate error panel fade-out")
	}
}

// 工具栏按钮悬停走 120ms 颜色过渡（viewerHoverMotion）。
func TestToolbarHoverColorTransition(t *testing.T) {
	_, tt := newMotionTestController(t)

	if err := tt.Hover("上一张"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Error("hovering toolbar button should animate its color transition")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.Animating() {
		t.Error("toolbar hover color transition should finish within 250ms")
	}
}
