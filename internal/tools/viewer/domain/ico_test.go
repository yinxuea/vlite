package domain

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

type testICOEntry struct {
	w, h int
	bpp  uint16
	data []byte
}

func makeICO(entries ...testICOEntry) []byte {
	headerLen := 6 + 16*len(entries)
	total := headerLen
	offsets := make([]int, len(entries))
	for i, e := range entries {
		offsets[i] = total
		total += len(e.data)
	}
	out := make([]byte, total)
	binary.LittleEndian.PutUint16(out[2:4], 1) // type=1 图标
	binary.LittleEndian.PutUint16(out[4:6], uint16(len(entries)))
	for i, e := range entries {
		base := 6 + i*16
		if e.w == 256 {
			out[base] = 0
		} else {
			out[base] = byte(e.w)
		}
		if e.h == 256 {
			out[base+1] = 0
		} else {
			out[base+1] = byte(e.h)
		}
		binary.LittleEndian.PutUint16(out[base+4:base+6], 1)
		binary.LittleEndian.PutUint16(out[base+6:base+8], e.bpp)
		binary.LittleEndian.PutUint32(out[base+8:base+12], uint32(len(e.data)))
		binary.LittleEndian.PutUint32(out[base+12:base+16], uint32(offsets[i]))
		copy(out[offsets[i]:], e.data)
	}
	return out
}

func pngEntryBytes(t *testing.T, w, h int, fill func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fill(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 多尺寸 ICO 的文件头尺寸要取最佳项（位深优先、面积次之），不是第一项。
func TestICOSizePicksBestEntry(t *testing.T) {
	small := makeICO(testICOEntry{16, 16, 32, nil}, testICOEntry{32, 32, 32, nil})
	if w, h, ok := icoSize(small); !ok || w != 32 || h != 32 {
		t.Errorf("multi-size icoSize = %dx%d ok=%v, want 32x32", w, h, ok)
	}
	// 0 宽高表示 256。
	big := makeICO(testICOEntry{256, 256, 32, nil})
	if w, h, ok := icoSize(big); !ok || w != 256 || h != 256 {
		t.Errorf("256 icoSize = %dx%d ok=%v, want 256x256", w, h, ok)
	}
	// 位深优先于面积：32bpp 的 16px 胜过 8bpp 的 64px。
	mixed := makeICO(testICOEntry{64, 64, 8, nil}, testICOEntry{16, 16, 32, nil})
	if w, h, ok := icoSize(mixed); !ok || w != 16 || h != 16 {
		t.Errorf("bpp-first icoSize = %dx%d ok=%v, want 16x16", w, h, ok)
	}
	if _, _, ok := icoSize([]byte{0, 0, 1, 0, 2, 0}); ok {
		t.Error("truncated directory should be invalid")
	}
}

// 最佳帧是 PNG 载荷时，应选面积更大的那张并正确解码像素。
func TestDecodeICOBestPNGFrame(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	entries := makeICO(
		testICOEntry{16, 16, 32, pngEntryBytes(t, 16, 16, func(x, y int) color.RGBA { return red })},
		testICOEntry{32, 32, 32, pngEntryBytes(t, 32, 32, func(x, y int) color.RGBA { return blue })},
	)
	path := filepath.Join(t.TempDir(), "multi.ico")
	if err := os.WriteFile(path, entries, 0o644); err != nil {
		t.Fatal(err)
	}
	if w, h, ok := ImageSize(path); !ok || w != 32 || h != 32 {
		t.Fatalf("ImageSize = %dx%d ok=%v, want 32x32", w, h, ok)
	}
	img, err := DecodeICO(path)
	if err != nil {
		t.Fatalf("DecodeICO: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("decoded size = %dx%d, want 32x32", b.Dx(), b.Dy())
	}
	if got := img.RGBAAt(16, 16); got != blue {
		t.Errorf("center pixel = %+v, want blue %+v", got, blue)
	}
}

// 24bpp BMP DIB 载荷：行自下而上、行 4 字节对齐；AND 掩码位为 1 的像素透明。
func TestDecodeICO24BitDIB(t *testing.T) {
	// 2×2：左上红、右上绿、左下蓝、右下白；左上由 AND 掩码标成透明。
	var dib bytes.Buffer
	hdr := make([]byte, 40)
	binary.LittleEndian.PutUint32(hdr[0:4], 40)
	binary.LittleEndian.PutUint32(hdr[4:8], 2)  // width
	binary.LittleEndian.PutUint32(hdr[8:12], 4) // 实际高度 2，ICO 存 2 倍
	binary.LittleEndian.PutUint16(hdr[12:14], 1)
	binary.LittleEndian.PutUint16(hdr[14:16], 24)
	dib.Write(hdr)
	// 底行（先存）：左蓝 BGR(255,0,0)、右白 BGR(255,255,255)、补齐 2 字节。
	dib.Write([]byte{255, 0, 0, 255, 255, 255, 0, 0})
	// 顶行：左红 BGR(0,0,255)、右绿 BGR(0,255,0)。
	dib.Write([]byte{0, 0, 255, 0, 255, 0, 0, 0})
	// AND 掩码：底行不透明 [0,0,0,0]；顶行左透明 0x80。
	dib.Write([]byte{0, 0, 0, 0, 0x80, 0, 0, 0})

	data := makeICO(testICOEntry{2, 2, 24, dib.Bytes()})
	path := filepath.Join(t.TempDir(), "dib24.ico")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := DecodeICO(path)
	if err != nil {
		t.Fatalf("DecodeICO: %v", err)
	}
	cases := []struct {
		x, y int
		want color.RGBA
	}{
		{0, 0, color.RGBA{}},                   // 掩码透明
		{1, 0, color.RGBA{0, 255, 0, 255}},     // 绿
		{0, 1, color.RGBA{0, 0, 255, 255}},     // 蓝
		{1, 1, color.RGBA{255, 255, 255, 255}}, // 白
	}
	for _, c := range cases {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("pixel(%d,%d) = %+v, want %+v", c.x, c.y, got, c.want)
		}
	}
}

// 32bpp BMP DIB：保留 alpha 通道并转成 image.RGBA 的预乘像素。
func TestDecodeICO32BitDIBAlpha(t *testing.T) {
	var dib bytes.Buffer
	hdr := make([]byte, 40)
	binary.LittleEndian.PutUint32(hdr[0:4], 40)
	binary.LittleEndian.PutUint32(hdr[4:8], 1)
	binary.LittleEndian.PutUint32(hdr[8:12], 2) // 1px 高，ICO 存 2
	binary.LittleEndian.PutUint16(hdr[12:14], 1)
	binary.LittleEndian.PutUint16(hdr[14:16], 32)
	dib.Write(hdr)
	// 1×1 BGRA：A=128，直通色 R=200 G=100 B=50。
	dib.Write([]byte{50, 100, 200, 128})

	data := makeICO(testICOEntry{1, 1, 32, dib.Bytes()})
	path := filepath.Join(t.TempDir(), "dib32.ico")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	img, err := DecodeICO(path)
	if err != nil {
		t.Fatalf("DecodeICO: %v", err)
	}
	// 预乘：200*128/255≈100，100*128/255≈50，50*128/255≈25。
	want := color.RGBA{100, 50, 25, 128}
	if got := img.RGBAAt(0, 0); got != want {
		t.Errorf("pixel = %+v, want %+v", got, want)
	}
}

func TestDecodeICOInvalid(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.ico")
	if err := os.WriteFile(bad, []byte("not an ico"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeICO(bad); err == nil {
		t.Error("invalid ICO should fail")
	}
	if _, err := DecodeICO(filepath.Join(dir, "missing.ico")); err == nil {
		t.Error("missing ICO should fail")
	}
}
