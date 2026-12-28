// 开窗速度相关的回归测试：占位几何、异步解码装配、从已解码像素生成导航图。
package viewerui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/platform/wic"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 文件头尺寸预构造的占位视图必须带上真实宽高：这样窗口一出现就是 fit 好的，
// 而不是等解码完再突然跳变。
func TestGeometryFromHeader(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	path := filepath.Join(t.TempDir(), "header.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	v := GeometryFromHeader(path, 100, 100)
	if v.ImgW != 40 || v.ImgH != 20 {
		t.Errorf("header geometry = %vx%v, want 40x20", v.ImgW, v.ImgH)
	}
	if v.Zoom <= 0 || v.Zoom > 1 {
		t.Errorf("fit zoom = %v, want (0,1]", v.Zoom)
	}
}

// 导航图必须来自已解码的主图像素，而不是第二次 WIC 解码；
// 这里只验证缩放结果尺寸正确且不放大。
func TestThumbFromStore(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 6), uint8(y * 12), 128, 255})
		}
	}
	// 走 LoadRGBA 做 store（避免依赖 WIC 测试图），验证缩略图来自已有像素。
	path := filepath.Join(t.TempDir(), "thumb.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	s, err := domain.LoadRGBA(path)
	if err != nil {
		t.Fatal(err)
	}

	bm := ThumbFromStore(s, 8)
	if bm == nil {
		t.Fatal("ThumbFromStore returned nil")
	}
	w, h := bm.Size()
	if w != 8 || h != 4 {
		t.Errorf("thumb size = %dx%d, want 8x4", w, h)
	}
	// 不放大：目标边长大于原图时返回原尺寸位图。
	bm2 := ThumbFromStore(s, 400)
	w2, h2 := bm2.Size()
	if w2 != 40 || h2 != 20 {
		t.Errorf("upscale guard size = %dx%d, want 40x20", w2, h2)
	}
}

// 异步开窗的首帧反馈：LoadAsync 立即把 Loading 置真，窗口占位可见；
// 装配由 LoadDecoded 在主线程完成（RunOnMain 在测试里没有事件循环泵，故直接测装配）。
func TestLoadAsyncSetsLoadingAndAssembly(t *testing.T) {
	path := writeTestPNG(t)
	c := NewController(domain.NewViewState(8, 8, 200, 100), nil, "", domain.NewKeyMap(nil))
	tt := ui.NewTester(c.View(), 400, 300)
	_ = tt

	c.LoadAsync(path)
	if !c.Loading.Peek() {
		t.Fatal("Loading should be true right after LoadAsync")
	}

	loaded, err := LoadForDisplay(path, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	c.LoadDecoded(path, loaded)
	if c.Path != path {
		t.Errorf("path = %q, want %q", c.Path, path)
	}
	if c.bm == nil || c.rgba == nil {
		t.Error("assembly should populate bitmap and pixel store")
	}
}

// 解码错误提示必须区分「不支持/缺解码器」与一般失败，不再一律说「数据已损坏」。
func TestDecodeErrorText(t *testing.T) {
	if got := DecodeErrorText(nil); got != "" {
		t.Errorf("nil error should map to empty text, got %q", got)
	}
	unsupported := DecodeErrorText(fmt.Errorf("wrap: %w", wic.ErrUnsupported))
	if !strings.Contains(unsupported, "解码扩展") {
		t.Errorf("unsupported error should mention codec extension, got %q", unsupported)
	}
	other := DecodeErrorText(errors.New("invalid size"))
	if !strings.Contains(other, "invalid size") || strings.Contains(other, "数据已损坏") {
		t.Errorf("generic error should surface detail without stale wording, got %q", other)
	}
}
