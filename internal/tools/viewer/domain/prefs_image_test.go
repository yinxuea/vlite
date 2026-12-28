package domain

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPrefsDefaultsAndSanitize(t *testing.T) {
	p := DefaultPrefs()
	if !p.Fit || !p.Strip || !p.Pathbar || !p.WrapNav || !p.CtrlWheelZoom || p.WheelPrompted {
		t.Errorf("defaults wrong: %+v", p)
	}
	if p.StripHeight != StripHeightDefault {
		t.Errorf("default strip height = %v", p.StripHeight)
	}
	p.StripHeight = 9999
	p.Sanitize()
	if p.StripHeight != StripHeightMax {
		t.Errorf("clamp high = %v", p.StripHeight)
	}
	p.StripHeight = 0
	p.Sanitize()
	if p.StripHeight != StripHeightDefault {
		t.Errorf("clamp zero = %v", p.StripHeight)
	}
}

func TestSniffFormatAndImageSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "head.png")
	img := image.NewRGBA(image.Rect(0, 0, 300, 600))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if got := FormatLabel(path); got != "PNG" {
		t.Errorf("FormatLabel = %q, want PNG", got)
	}
	w, h, ok := ImageSize(path)
	if !ok || w != 300 || h != 600 {
		t.Errorf("ImageSize = (%d,%d,%v), want (300,600,true)", w, h, ok)
	}
	if err := ValidateFile(path); err != nil {
		t.Errorf("ValidateFile: %v", err)
	}
	// 0 字节文件
	empty := filepath.Join(t.TempDir(), "empty.png")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFile(empty); err == nil {
		t.Error("empty file should fail validation")
	}
}

// AVIF 头部嗅探与 ispe 尺寸解析（ISOBMFF 嵌套盒），含损坏数据保护。
func TestAVIFHeaderAndSize(t *testing.T) {
	box := func(typ string, payload []byte) []byte {
		b := make([]byte, 8+len(payload))
		binary.BigEndian.PutUint32(b[0:4], uint32(len(b)))
		copy(b[4:8], typ)
		copy(b[8:], payload)
		return b
	}
	ftyp := box("ftyp", append([]byte("avif\x00\x00\x00\x00"), []byte("avifmif1")...))
	ispe := make([]byte, 12)
	binary.BigEndian.PutUint32(ispe[4:8], 1600)
	binary.BigEndian.PutUint32(ispe[8:12], 900)
	metaPayload := append([]byte{0, 0, 0, 0}, box("iprp", box("ipco", box("ispe", ispe)))...)
	head := append(append(ftyp, box("meta", metaPayload)...), make([]byte, 64)...)

	if got := SniffFormat(head); got != FormatAVIF {
		t.Errorf("SniffFormat = %q, want AVIF", got)
	}
	if w, h, ok := avifSize(head); !ok || w != 1600 || h != 900 {
		t.Errorf("avifSize = (%d,%d,%v), want (1600,900,true)", w, h, ok)
	}
	if _, _, ok := avifSize(append(ftyp, 0xff, 0xff, 0xff, 0xff)); ok {
		t.Error("损坏的 ispe 盒不应返回有效尺寸")
	}
	if isAVIFHeader([]byte("not an avif file at all")) {
		t.Error("普通字节不应被识别为 AVIF")
	}
}

func TestInfoHelpers(t *testing.T) {
	if got := DirWithSep("E:/tmp/vlite"); got != `E:\tmp\vlite\` {
		t.Errorf("DirWithSep = %q", got)
	}
	if got := DirWithSep(`E:\`); got != `E:\` {
		t.Errorf("drive root = %q", got)
	}
	m := ImageMeta{Width: 1600, Height: 2400, Bytes: 128 * 1024, Format: "JPEG", Orientation: 6}
	if m.Dimensions() != "1600 × 2400" {
		t.Errorf("Dimensions = %q", m.Dimensions())
	}
	if m.SizeText() != "128 KB" {
		t.Errorf("SizeText = %q", m.SizeText())
	}
	if m.Megapixels() != "3.8 MP" {
		t.Errorf("Megapixels = %q", m.Megapixels())
	}
	if OrientationText(6) != "顺时针 90°（竖拍）" || OrientationText(1) != "正常" {
		t.Error("OrientationText wrong")
	}
	// 有地址段时先扣 300px 预留宽：900→600 Full，720→420 Compact，600→300 Minimal
	if DensityFor(900, true) != DensityFull || DensityFor(720, true) != DensityCompact || DensityFor(600, true) != DensityMinimal {
		t.Error("DensityFor wrong")
	}
	if MetaText(m, false, DensityFull) != "无法读取图片信息" {
		t.Error("MetaText should warn when no meta")
	}
	if !IsPortrait(m, true) {
		t.Error("1600x2400 should be portrait")
	}
}

func TestSlideNextInterval(t *testing.T) {
	s := NewSlideState()
	if s.Interval != 3 {
		t.Fatalf("default interval = %d", s.Interval)
	}
	if s.NextInterval() != 5 || s.NextInterval() != 2 || s.NextInterval() != 3 {
		t.Errorf("interval cycle wrong: %d", s.Interval)
	}
}

var _ = color.RGBA{}
