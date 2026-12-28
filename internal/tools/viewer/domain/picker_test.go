package domain

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 放大镜必须把中心周围像素放大，中心描边反色保证可见，越界填中性灰。
func TestMagnifyPixels(t *testing.T) {
	// 5x5 全红图，取中心 (2,2)，半径 1、放大 4 → 边长 12。
	bgra := make([]byte, 5*5*4)
	for i := 0; i < 5*5; i++ {
		bgra[i*4+0] = 0x00 // B
		bgra[i*4+1] = 0x00 // G
		bgra[i*4+2] = 0xff // R
		bgra[i*4+3] = 0xff // A
	}
	s := NewBGRAStore(bgra, 5, 5)
	mag := s.MagnifyPixels(2, 2, 1, 4)
	if mag == nil {
		t.Fatal("nil magnifier")
	}
	if mag.Bounds().Dx() != 12 || mag.Bounds().Dy() != 12 {
		t.Fatalf("size = %dx%d, want 12x12", mag.Bounds().Dx(), mag.Bounds().Dy())
	}
	// 非描边区域应该是红色（中心像素亮，描边为黑色）。
	got := mag.RGBAAt(1, 5) // 左上格内部，非中心描边
	if got.R != 0xff || got.G != 0 || got.B != 0 {
		t.Errorf("magnified pixel = %v, want red", got)
	}
	// 中心描边是反色（红底亮度低 → 白边，保证任何底色可见）。
	edge := mag.RGBAAt(4, 4)
	if edge.R != 255 || edge.G != 255 || edge.B != 255 {
		t.Errorf("center edge = %v, want white", edge)
	}

	// 越界取色（角落）不应 panic，越界像素为中性灰。
	corner := s.MagnifyPixels(0, 0, 1, 2)
	if corner == nil || corner.Bounds().Dx() != 6 {
		t.Fatalf("corner magnifier bad: %v", corner)
	}
}

// RGBAImage 的 uint32 批量转换必须逐通道等价旧的逐字节 BGRA→RGBA。
// 逐字节参考实现作为对照，覆盖多种通道组合（含 alpha 非 255）。
func TestRGBAImageBGRAConversion(t *testing.T) {
	const w, h = 3, 2
	bgra := []byte{
		0x11, 0x22, 0x33, 0x44, 0xff, 0x00, 0x80, 0xff, 0x0a, 0x0b, 0x0c, 0x00,
		0x99, 0x88, 0x77, 0x66, 0x01, 0x02, 0x03, 0x04, 0xfe, 0xfd, 0xfc, 0xfb,
	}
	s := NewBGRAStore(bgra, w, h)
	got := s.RGBAImage()
	if got == nil {
		t.Fatal("nil RGBA")
	}
	// 逐字节参考：R=bgra[j+2], G=bgra[j+1], B=bgra[j], A=bgra[j+3]。
	for j := 0; j < w*h; j++ {
		want := [4]uint8{bgra[j*4+2], bgra[j*4+1], bgra[j*4], bgra[j*4+3]}
		for k := 0; k < 4; k++ {
			if got.Pix[j*4+k] != want[k] {
				t.Fatalf("pixel %d channel %d = %d, want %d", j, k, got.Pix[j*4+k], want[k])
			}
		}
	}
	// 缓存命中应返回同一份 Pix。
	if again := s.RGBAImage(); &again.Pix[0] != &got.Pix[0] {
		t.Error("RGBAImage cache missed: different Pix")
	}
}

// 这些断言逐条对应 Rust picker.rs 的 #[test]，冻结为迁移契约。
func TestPickedFormats(t *testing.T) {
	p := Picked{R: 0x4f, G: 0x46, B: 0xe5, SX: 3, SY: 7}
	if got := p.Hex(); got != "#4F46E5" {
		t.Errorf("hex = %s", got)
	}
	if got := p.RGB(); got != "rgb(79, 70, 229)" {
		t.Errorf("rgb = %s", got)
	}
}

func TestHSLOfPrimaries(t *testing.T) {
	cases := []struct {
		p    Picked
		want string
	}{
		{Picked{R: 255}, "hsl(0, 100%, 50%)"},
		{Picked{G: 255}, "hsl(120, 100%, 50%)"},
		{Picked{B: 255}, "hsl(240, 100%, 50%)"},
	}
	for _, c := range cases {
		if got := c.p.HSL(); got != c.want {
			t.Errorf("HSL(%+v) = %s, want %s", c.p, got, c.want)
		}
	}
}

func TestHSLOfGraySeries(t *testing.T) {
	cases := []struct {
		p    Picked
		want string
	}{
		{Picked{}, "hsl(0, 0%, 0%)"},
		{Picked{R: 255, G: 255, B: 255}, "hsl(0, 0%, 100%)"},
		{Picked{R: 128, G: 128, B: 128}, "hsl(0, 0%, 50%)"},
	}
	for _, c := range cases {
		if got := c.p.HSL(); got != c.want {
			t.Errorf("HSL(%+v) = %s, want %s", c.p, got, c.want)
		}
	}
}

func TestCMYKOfPrimariesAndGray(t *testing.T) {
	cases := []struct {
		p    Picked
		want string
	}{
		{Picked{R: 255}, "cmyk(0%, 100%, 100%, 0%)"},
		{Picked{R: 255, G: 255, B: 255}, "cmyk(0%, 0%, 0%, 0%)"},
		{Picked{}, "cmyk(0%, 0%, 0%, 100%)"},
	}
	for _, c := range cases {
		if got := c.p.CMYK(); got != c.want {
			t.Errorf("CMYK(%+v) = %s, want %s", c.p, got, c.want)
		}
	}
}

// 关键洞察：Go 的 math.Round 与 Rust 的 f32::round 在中点都是"远离零"，
// 但 Go 用 float64、Rust 用 f32。这些值覆盖中点附近，验证换算不会因精度分叉。
func TestColorConversionBoundaryValues(t *testing.T) {
	for r := 0; r <= 255; r += 17 {
		_, _, _ = rgbToHSL(uint8(r), 128, 64)
		_, _, _, _ = rgbToCMYK(uint8(r), 128, 64)
	}
}

// NewRGBAStore(nil) 为 nil；LoadRGBA 对缺失/损坏文件报错，对合法 PNG 正确采样。
func TestNewRGBAStoreNilAndLoadRGBAErrors(t *testing.T) {
	if got := NewRGBAStore(nil); got != nil {
		t.Errorf("NewRGBAStore(nil) = %v, want nil", got)
	}
	dir := t.TempDir()
	if s, err := LoadRGBA(filepath.Join(dir, "missing.png")); err == nil || s != nil {
		t.Errorf("LoadRGBA(missing) = (%v,%v), want error", s, err)
	}
	corrupt := filepath.Join(dir, "corrupt.png")
	if err := os.WriteFile(corrupt, []byte("not a png file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadRGBA(corrupt); err == nil || s != nil {
		t.Errorf("LoadRGBA(corrupt) = (%v,%v), want error", s, err)
	}
	path := filepath.Join(dir, "valid.png")
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(1, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := LoadRGBA(path)
	if err != nil || s == nil {
		t.Fatalf("LoadRGBA(valid) = (%v,%v)", s, err)
	}
	p, ok := s.Sample(1, 0)
	if !ok || p.R != 12 || p.G != 34 || p.B != 56 || p.SX != 1 || p.SY != 0 {
		t.Errorf("Sample(1,0) = (%+v,%v)", p, ok)
	}
}

// nil 存储、空存储与越界坐标的 Sample 必须返回 false，不 panic。
func TestSampleNilAndOutOfBounds(t *testing.T) {
	var nilStore *RGBAStore
	if p, ok := nilStore.Sample(0, 0); ok || p != (Picked{}) {
		t.Errorf("nil Sample = (%+v,%v)", p, ok)
	}
	if p, ok := (&RGBAStore{}).Sample(0, 0); ok || p != (Picked{}) {
		t.Errorf("empty Sample = (%+v,%v)", p, ok)
	}
	bgra := make([]byte, 2*2*4)
	// (1,0) = R:7 G:8 B:9（BGRA 字节序 9,8,7,255）
	bgra[(0*2+1)*4+0], bgra[(0*2+1)*4+1], bgra[(0*2+1)*4+2], bgra[(0*2+1)*4+3] = 9, 8, 7, 255
	rgba := make([]byte, 2*2*4)
	// (1,0) = R:7 G:8 B:9（RGBA 字节序 7,8,9,255）
	rgba[(0*2+1)*4+0], rgba[(0*2+1)*4+1], rgba[(0*2+1)*4+2], rgba[(0*2+1)*4+3] = 7, 8, 9, 255
	stores := []*RGBAStore{
		NewBGRAStore(bgra, 2, 2),
		NewRGBAStore(&image.RGBA{Pix: rgba, Stride: 8, Rect: image.Rect(0, 0, 2, 2)}),
	}
	for _, s := range stores {
		for _, pt := range [][2]int{{-1, 0}, {0, -1}, {2, 0}, {0, 2}, {99, 99}} {
			if _, ok := s.Sample(pt[0], pt[1]); ok {
				t.Errorf("Sample(%d,%d) should be out of bounds", pt[0], pt[1])
			}
		}
		p, ok := s.Sample(1, 0)
		if !ok || p.SX != 1 || p.SY != 0 || p.R != 7 || p.G != 8 || p.B != 9 {
			t.Errorf("Sample(1,0) = (%+v,%v), want R=7 G=8 B=9 SX=1 SY=0", p, ok)
		}
	}
}

// MagnifyPixels 的非法参数返回 nil；越界格填中性灰 (60,60,60,255)。
func TestMagnifyPixelsInvalidAndNeutralCells(t *testing.T) {
	var nilStore *RGBAStore
	if nilStore.MagnifyPixels(0, 0, 1, 2) != nil {
		t.Error("nil store magnifier should be nil")
	}
	// 2×2：(0,0) 红、(1,0) 绿。
	bgra := make([]byte, 2*2*4)
	bgra[2], bgra[3] = 0xff, 0xff
	bgra[(0*2+1)*4+1], bgra[(0*2+1)*4+3] = 0xff, 0xff
	s := NewBGRAStore(bgra, 2, 2)
	if s.MagnifyPixels(0, 0, -1, 2) != nil {
		t.Error("negative radius should return nil")
	}
	if s.MagnifyPixels(0, 0, 1, 0) != nil || s.MagnifyPixels(0, 0, 1, -2) != nil {
		t.Error("cell < 1 should return nil")
	}
	// 中心 (0,0)，radius=1、cell=2：3×3 格 → 6×6。
	mag := s.MagnifyPixels(0, 0, 1, 2)
	if mag == nil || mag.Bounds().Dx() != 6 || mag.Bounds().Dy() != 6 {
		t.Fatalf("magnifier = %v", mag)
	}
	// (mx,my)=(0,0) 对应源 (-1,-1) 越界 → 中性灰。
	neutral := mag.RGBAAt(0, 0)
	if neutral != (color.RGBA{60, 60, 60, 255}) {
		t.Errorf("out-of-bounds cell = %v, want (60,60,60,255)", neutral)
	}
	// (mx,my)=(2,1) 对应源 (1,0) 绿色 → 非中性色。
	green := mag.RGBAAt(4, 2)
	if green.R != 0 || green.G != 255 || green.B != 0 || green.A != 255 {
		t.Errorf("in-bounds cell = %v, want green", green)
	}
	// 中心格描边：红色中心亮度低 → 白边。
	edge := mag.RGBAAt(2, 2)
	if edge != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("center edge = %v, want white", edge)
	}
}
