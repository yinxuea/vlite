package domain

import "testing"

// 细分基准：BGRA→RGBA 通道转换的成本。
// 尺寸对齐 LoadForDisplay 在 1040x720 视口下的输出（约 2080x1387）。
func BenchmarkRGBAImageFromBGRA(b *testing.B) {
	const w, h = 2080, 1387
	bgra := make([]byte, w*h*4)
	s := NewBGRAStore(bgra, w, h)
	b.ReportAllocs()
	b.SetBytes(int64(w * h * 4))
	for i := 0; i < b.N; i++ {
		s.rgba = nil // 强制每次重转，测纯转换成本
		rgba := s.rGBAImageConvert()
		if rgba == nil {
			b.Fatal("nil rgba")
		}
	}
}

// 缓存命中路径：转换一次后重复取用应为零成本。
func BenchmarkRGBAImageCached(b *testing.B) {
	const w, h = 2080, 1387
	bgra := make([]byte, w*h*4)
	s := NewBGRAStore(bgra, w, h)
	_ = s.RGBAImage() // 预热缓存
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.RGBAImage()
	}
}
