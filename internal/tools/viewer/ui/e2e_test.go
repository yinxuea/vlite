package viewerui

import (
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 端到端：造一张已知颜色的 PNG → 走 domain.LoadRGBA 另存 → 按源坐标取色，
// 验证 Go 侧"另存 RGBA"路线真的能取到正确像素（评估里被标记为红/待实测的黑骨头）。
func TestDecodeAndPickRealPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	// (0,0)=红 (1,0)=绿 (0,1)=蓝 (1,1)=白，与 Rust picker.rs 的 block() 对应
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	img.Set(1, 0, color.RGBA{0, 255, 0, 255})
	img.Set(0, 1, color.RGBA{0, 0, 255, 255})
	img.Set(1, 1, color.RGBA{255, 255, 255, 255})

	path := filepath.Join(t.TempDir(), "four.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	store, err := domain.LoadRGBA(path)
	if err != nil {
		t.Fatalf("domain.LoadRGBA: %v", err)
	}
	cases := []struct {
		x, y int
		want string
	}{
		{0, 0, "#FF0000"},
		{1, 0, "#00FF00"},
		{0, 1, "#0000FF"},
		{1, 1, "#FFFFFF"},
	}
	for _, c := range cases {
		p, ok := store.Sample(c.x, c.y)
		if !ok {
			t.Errorf("sample(%d,%d) failed", c.x, c.y)
			continue
		}
		if got := p.Hex(); got != c.want {
			t.Errorf("sample(%d,%d) = %s, want %s", c.x, c.y, got, c.want)
		}
	}
	// 越界必须返回 false
	if _, ok := store.Sample(4, 0); ok {
		t.Error("out-of-bounds sample should fail")
	}
}

// 新的显示路径：WIC 直解 → Bitmap + BGRA 取色，一次解码同时喂给显示与取色。
func TestLoadForDisplayWIC(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 30), uint8(y * 30), 200, 255})
		}
	}
	path := filepath.Join(t.TempDir(), "wic.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	loaded, err := LoadForDisplay(path, 800, 600)
	if err != nil {
		t.Fatalf("LoadForDisplay: %v", err)
	}
	if loaded.Bmp == nil {
		t.Fatal("display bitmap should be available")
	}
	if loaded.State.ImgW != 8 || loaded.State.ImgH != 8 {
		t.Errorf("size = %v×%v, want 8×8", loaded.State.ImgW, loaded.State.ImgH)
	}
	p, ok := loaded.Store.Sample(3, 4)
	if !ok || p.Hex() != "#5A78C8" {
		t.Errorf("WIC pick = %+v, ok=%v, want #5A78C8", p, ok)
	}
}

// 通过 domain.LoadForWindow 走完整开窗链路：图片尺寸 → fit → 取色仍可用。
func TestLoadForWindowPipeline(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	img.Set(100, 50, color.RGBA{79, 70, 229, 255})
	path := filepath.Join(t.TempDir(), "brand.png")
	f, _ := os.Create(path)
	_ = png.Encode(f, img)
	f.Close()

	loaded, err := domain.LoadForWindow(path, 800, 600)
	if err != nil {
		t.Fatalf("domain.LoadForWindow: %v", err)
	}
	if loaded.State.ImgW != 200 || loaded.State.ImgH != 100 {
		t.Errorf("size = %v×%v", loaded.State.ImgW, loaded.State.ImgH)
	}
	// 小图适应窗口不放大（Rust f4）：200×100 在 800×600 视口 zoom=1
	if diff := loaded.State.Zoom - 1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("fit zoom = %v, want 1", loaded.State.Zoom)
	}
	if loaded.Store == nil {
		t.Fatal("store should be available for picking")
	}
	p, ok := loaded.Store.Sample(100, 50)
	if !ok || p.Hex() != "#4F46E5" {
		t.Errorf("pick center = %+v,%v", p, ok)
	}
}
