//go:build windows

package wic

import (
	"os"
	"path/filepath"
	"testing"
)

// 细分基准：纯 WIC 解码，对比插值模式。
func benchDecodeMode(b *testing.B, name string, interp uint32) {
	path := filepath.Join("..", "..", "..", ".perfimg", name)
	if _, err := os.Stat(path); err != nil {
		b.Skipf("测试图不存在：%v", err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r, err := decodeScaled(path, 2080, interp)
		if err != nil {
			b.Fatal(err)
		}
		_ = r
	}
}

// 极限压测：500MB / 1GB BMP（scripts/gen_huge_bmp.py 生成）。
// 用 -benchtime=1x 单独跑，避免常规基准被拖慢。
func BenchmarkDecodeHuge500MB(b *testing.B) { benchDecodeMode(b, "huge_500M.bmp", 3) }
func BenchmarkDecodeHuge1GB(b *testing.B)   { benchDecodeMode(b, "huge_1G.bmp", 3) }

func BenchmarkDecodeHugeJPEG_Fant(b *testing.B)    { benchDecodeMode(b, "huge_photo.jpg", 3) }
func BenchmarkDecodeHugeJPEG_Linear(b *testing.B)  { benchDecodeMode(b, "huge_photo.jpg", 1) }
func BenchmarkDecodeHugeJPEG_Nearest(b *testing.B) { benchDecodeMode(b, "huge_photo.jpg", 0) }
func BenchmarkDecodeHugePNG_Fant(b *testing.B)     { benchDecodeMode(b, "huge.png", 3) }
func BenchmarkDecodeHugePNG_Linear(b *testing.B)   { benchDecodeMode(b, "huge.png", 1) }
