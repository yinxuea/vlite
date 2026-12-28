//go:build windows

package viewerui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 性能基准：走完整显示加载链路（WIC 直解 → EXIF → BGRA→RGBA → Bitmap）。
// 用 .perfimg 下的真实测试图（见 scripts/gen_perf_images.py）；文件不存在则跳过。
func benchLoadForDisplay(b *testing.B, name string) {
	path := filepath.Join("..", "..", "..", "..", ".perfimg", name)
	if _, err := os.Stat(path); err != nil {
		b.Skipf("测试图 %s 不存在：%v", path, err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v, err := LoadForDisplay(path, 1040, 720)
		if err != nil {
			b.Fatal(err)
		}
		_ = v
	}
}

// 完整开窗链路：LoadForDisplay + NewController + SetBitmap（用户实际感受的成本）。
func benchOpenWindow(b *testing.B, name string) {
	path := filepath.Join("..", "..", "..", "..", ".perfimg", name)
	if _, err := os.Stat(path); err != nil {
		b.Skipf("测试图 %s 不存在：%v", path, err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		loaded, err := LoadForDisplay(path, 1040, 720)
		if err != nil {
			b.Fatal(err)
		}
		c := NewController(loaded.State, loaded.Store, path, domain.NewKeyMap(nil))
		c.SetBitmap(loaded.Bmp)
	}
}

func BenchmarkOpenWindowHugePNG(b *testing.B) { benchOpenWindow(b, "huge.png") }
func BenchmarkOpenWindowTiny(b *testing.B)    { benchOpenWindow(b, "tiny.png") }

func BenchmarkLoadForDisplayHugePNG(b *testing.B)  { benchLoadForDisplay(b, "huge.png") }
func BenchmarkLoadForDisplayHugeJPEG(b *testing.B) { benchLoadForDisplay(b, "huge_photo.jpg") }
func BenchmarkLoadForDisplayNoiseBig(b *testing.B) { benchLoadForDisplay(b, "noise_big.png") }
func BenchmarkLoadForDisplayTiny(b *testing.B)     { benchLoadForDisplay(b, "tiny.png") }
