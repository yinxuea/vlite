package viewerui

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

type uiICOEntry struct {
	w, h int
	bpp  uint16
	data []byte
}

func uiMakeICO(entries ...uiICOEntry) []byte {
	headerLen := 6 + 16*len(entries)
	total := headerLen
	offsets := make([]int, len(entries))
	for i, e := range entries {
		offsets[i] = total
		total += len(e.data)
	}
	out := make([]byte, total)
	binary.LittleEndian.PutUint16(out[2:4], 1)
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

func uiPNGBytes(t *testing.T, w, h int, fill func(x, y int) color.RGBA) []byte {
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

// ICO 显示加载必须绕过 WIC：选最佳帧（32px 而非第一张 16px）且认 PNG 载荷；
// ROI 区域裁剪也走同一最佳帧。
func TestLoadForDisplayICOBestFrame(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	first := uiPNGBytes(t, 16, 16, func(x, y int) color.RGBA { return red })
	best := uiPNGBytes(t, 64, 64, func(x, y int) color.RGBA {
		if x < 32 {
			return green
		}
		return blue
	})
	data := uiMakeICO(
		uiICOEntry{16, 16, 32, first},
		uiICOEntry{64, 64, 32, best},
	)
	path := filepath.Join(t.TempDir(), "app.ico")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if w, h, ok := domain.ImageSize(path); !ok || w != 64 || h != 64 {
		t.Fatalf("ImageSize = %dx%d ok=%v, want 64x64", w, h, ok)
	}

	loaded, err := LoadForDisplay(path, 200, 100)
	if err != nil {
		t.Fatalf("LoadForDisplay: %v", err)
	}
	if loaded.State.ImgW != 64 || loaded.State.ImgH != 64 {
		t.Errorf("state size = %v×%v, want 64×64", loaded.State.ImgW, loaded.State.ImgH)
	}
	if bw, bh := loaded.Store.Bounds(); bw != 64 || bh != 64 {
		t.Errorf("store size = %dx%d, want 64x64", bw, bh)
	}
	if p, ok := loaded.Store.Sample(10, 10); !ok || p.Hex() != "#00FF00" {
		t.Errorf("left pixel = %+v ok=%v, want #00FF00", p, ok)
	}
	if p, ok := loaded.Store.Sample(50, 10); !ok || p.Hex() != "#0000FF" {
		t.Errorf("right pixel = %+v ok=%v, want #0000FF", p, ok)
	}

	// ROI 解码右半边应得到蓝色，左半边得到绿色。
	right, err := decodeRegionStore(path, domain.Region{X: 32, Y: 0, W: 32, H: 64}, 32, 64)
	if err != nil {
		t.Fatalf("decodeRegionStore right: %v", err)
	}
	if p, ok := right.Sample(16, 32); !ok || p.Hex() != "#0000FF" {
		t.Errorf("right region pixel = %+v ok=%v, want #0000FF", p, ok)
	}
	left, err := decodeRegionStore(path, domain.Region{X: 0, Y: 0, W: 32, H: 64}, 32, 64)
	if err != nil {
		t.Fatalf("decodeRegionStore left: %v", err)
	}
	if p, ok := left.Sample(16, 32); !ok || p.Hex() != "#00FF00" {
		t.Errorf("left region pixel = %+v ok=%v, want #00FF00", p, ok)
	}

	// 缩略图同样选最佳帧并缩到目标边长（不放大）。
	thumb, err := LoadThumb(path, 16)
	if err != nil {
		t.Fatalf("LoadThumb: %v", err)
	}
	if w, h := thumb.Size(); w != 16 || h != 16 {
		t.Errorf("thumb size = %dx%d, want 16x16", w, h)
	}
}
