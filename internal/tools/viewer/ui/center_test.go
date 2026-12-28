package viewerui

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 模拟 opener 时序：GeometryFromHeader → View → 首帧布局 → 后台解码完成 → LoadDecoded。
// 小图/大图都必须落在画布正中（或大图适应窗口居中），不被开窗占位尺寸带偏。
func TestInitialOpenCentersImage(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name  string
		w, h  int
		color color.RGBA
	}{
		{"small 32x32", 32, 32, color.RGBA{255, 0, 0, 255}},
		{"small 200x100", 200, 100, color.RGBA{0, 255, 0, 255}},
		{"big 1200x900", 1200, 900, color.RGBA{0, 0, 255, 255}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeNamedPNG(t, dir, c.name, c.w, c.h, c.color)
			initial := GeometryFromHeader(path, 1040, 720)
			ctrl := NewController(initial, nil, path, domain.NewKeyMap(nil))
			ctrl.SetPostUpdate(func(func()) {})
			t.Cleanup(ctrl.Dispose)
			tt := ui.NewTester(ctrl.View(), 1040, 720)
			tt.Frame() // 首帧布局：视口 1040×572（标题栏32 + 缩略图条84 + 底栏32）

			v := ctrl.State.Peek()
			if v.ViewW != 1040 || v.ViewH != 572 {
				t.Fatalf("viewport = %vx%v, want 1040x572", v.ViewW, v.ViewH)
			}
			// 解码在首帧布局前已启动，使用的是窗口占位尺寸。
			loaded, err := LoadForDisplay(path, initial.ViewW, initial.ViewH)
			if err != nil {
				t.Fatal(err)
			}
			ctrl.LoadDecoded(path, loaded)
			tt.Frame()

			v = ctrl.State.Peek()
			// 画布中心（画布坐标）
			cx, cy := v.ViewW/2, v.ViewH/2
			// 图片中心（画布坐标）
			ix := v.OffsetX + v.ImgW*v.Zoom/2
			iy := v.OffsetY + v.ImgH*v.Zoom/2
			if abs(ix-cx) > 1 || abs(iy-cy) > 1 {
				t.Errorf("image center = (%v,%v), canvas center = (%v,%v); offset=(%v,%v) zoom=%v",
					ix, iy, cx, cy, v.OffsetX, v.OffsetY, v.Zoom)
			}
		})
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
