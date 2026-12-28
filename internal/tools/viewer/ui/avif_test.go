package viewerui

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	gavif "github.com/gen2brain/gav1d/avif"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// writeTestAVIF 生成一张可用于端到端解码验证的 AVIF 图片（左红右蓝）。
func writeTestAVIF(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				img.SetRGBA(x, y, color.RGBA{230, 30, 30, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{30, 40, 230, 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := gavif.Encode(&buf, img, gavif.EncodeOptions{Quality: 100, Speed: 10}); err != nil {
		t.Fatalf("生成测试 AVIF 失败: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// AVIF 在缺少 WIC 解码扩展的机器上走纯 Go gav1d 兜底：
// 从文件头嗅探、尺寸、整体显示、缩略图到高清 ROI 全链路都要可用。
func TestAVIFEndToEnd(t *testing.T) {
	dir := t.TempDir()
	path := writeTestAVIF(t, dir, "red-blue.avif", 64, 48)

	if !domain.IsImage(path) {
		t.Fatal("AVIF 未列入可打开图片类型")
	}
	head, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// ReadHead 只读前 512KB，这里 head 即整文件。
	if got := domain.SniffFormat(head); got != domain.FormatAVIF {
		t.Errorf("SniffFormat = %q, want AVIF", got)
	}
	if w, h, ok := domain.ImageSize(path); !ok || w != 64 || h != 48 {
		t.Errorf("ImageSize = %dx%d (%v), want 64x48", w, h, ok)
	}
	if got := domain.FormatLabel(path); got != "AVIF" {
		t.Errorf("FormatLabel = %q, want AVIF", got)
	}

	view, err := LoadForDisplay(path, 200, 100)
	if err != nil {
		t.Fatalf("LoadForDisplay(AVIF) 失败: %v", err)
	}
	w, h := view.Store.Bounds()
	if w != 64 || h != 48 {
		t.Errorf("解码尺寸 = %dx%d, want 64x48", w, h)
	}
	left, ok := view.Store.Sample(10, 20)
	if !ok || left.R < 180 || left.B > 80 {
		t.Errorf("左半区颜色 = %+v, want 偏红", left)
	}
	right, ok := view.Store.Sample(50, 20)
	if !ok || right.B < 180 || right.R > 80 {
		t.Errorf("右半区颜色 = %+v, want 偏蓝", right)
	}

	if bmp, err := LoadThumb(path, 24); err != nil || bmp == nil {
		t.Errorf("LoadThumb(AVIF) 失败: %v", err)
	}
	store, err := decodeStore(path, 24)
	if err != nil {
		t.Fatalf("decodeStore(AVIF, 24) 失败: %v", err)
	}
	if sw, sh := store.Bounds(); sw != 24 || sh != 18 {
		t.Errorf("缩小尺寸 = %dx%d, want 24x18", sw, sh)
	}

	roi, err := decodeRegionStore(path, domain.Region{X: 0, Y: 0, W: 32, H: 48}, 32, 48)
	if err != nil {
		t.Fatalf("decodeRegionStore(AVIF) 失败: %v", err)
	}
	p, ok := roi.Sample(10, 20)
	if !ok || p.R < 180 || p.B > 80 {
		t.Errorf("ROI 左半区颜色 = %+v, want 偏红", p)
	}
}

// 损坏的 AVIF 必须给出可读错误，不能 panic 或静默当成有效图片。
func TestAVIFCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.avif")
	if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00avif"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadForDisplay(path, 200, 100); err == nil {
		t.Error("损坏的 AVIF 应解码失败")
	} else if DecodeErrorText(err) == "" {
		t.Error("损坏的 AVIF 应给出可见错误提示")
	}
}
