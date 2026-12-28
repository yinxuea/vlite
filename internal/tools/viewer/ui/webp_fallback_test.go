// 静态 WebP 兜底回归：WIC 缺失 WebP 解码器时用 x/image/webp 整帧解码，
// 整图按 fitDisplayEdge 缩小，ROI 按显示源尺寸映射后裁切缩放。
package viewerui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

var staticWebP = filepath.Join("testdata", "static.webp")

// checkPixel 校验 store 在 (x,y) 的 RGB 值。
func checkPixel(t *testing.T, store *domain.RGBAStore, x, y int, wantR, wantG, wantB uint8) {
	t.Helper()
	p, ok := store.Sample(x, y)
	if !ok {
		t.Fatalf("Sample(%d,%d) failed", x, y)
	}
	if p.R != wantR || p.G != wantG || p.B != wantB {
		t.Errorf("Sample(%d,%d) = (%d,%d,%d), want (%d,%d,%d)",
			x, y, p.R, p.G, p.B, wantR, wantG, wantB)
	}
}

// 整图兜底：64×48 夹具按长边 32 缩到 32×24，左半红右半蓝。
func TestStaticWebPWholeFallback(t *testing.T) {
	outW, outH := fitDisplayEdge(64, 48, 32)
	if outW != 32 || outH != 24 {
		t.Fatalf("fitDisplayEdge = %dx%d, want 32x24", outW, outH)
	}
	region := domain.Region{X: 0, Y: 0, W: 64, H: 48}
	store, err := decodeStaticWebP(staticWebP, region, 64, 48, outW, outH)
	if err != nil {
		t.Fatalf("decodeStaticWebP: %v", err)
	}
	if w, h := store.Bounds(); w != 32 || h != 24 {
		t.Fatalf("bounds = %dx%d, want 32x24", w, h)
	}
	checkPixel(t, store, 8, 12, 255, 0, 0)
	checkPixel(t, store, 24, 12, 0, 0, 255)
}

// ROI 兜底：左半/右半各自裁切并缩放到目标尺寸，颜色正确。
func TestStaticWebPROIFallback(t *testing.T) {
	left, err := decodeStaticWebP(staticWebP,
		domain.Region{X: 0, Y: 0, W: 32, H: 48}, 64, 48, 16, 24)
	if err != nil {
		t.Fatalf("left: %v", err)
	}
	if w, h := left.Bounds(); w != 16 || h != 24 {
		t.Fatalf("left bounds = %dx%d, want 16x24", w, h)
	}
	checkPixel(t, left, 4, 12, 255, 0, 0)
	checkPixel(t, left, 14, 12, 255, 0, 0)

	right, err := decodeStaticWebP(staticWebP,
		domain.Region{X: 32, Y: 0, W: 32, H: 48}, 64, 48, 16, 24)
	if err != nil {
		t.Fatalf("right: %v", err)
	}
	if w, h := right.Bounds(); w != 16 || h != 24 {
		t.Fatalf("right bounds = %dx%d, want 16x24", w, h)
	}
	checkPixel(t, right, 1, 12, 0, 0, 255)
	checkPixel(t, right, 14, 12, 0, 0, 255)
}

// ROI 按显示源尺寸映射到实际帧：显示尺寸 32×24 的左半区域映射到实际 64×48 的左半。
func TestStaticWebPROIMapsSourceSize(t *testing.T) {
	store, err := decodeStaticWebP(staticWebP,
		domain.Region{X: 0, Y: 0, W: 16, H: 24}, 32, 24, 16, 24)
	if err != nil {
		t.Fatalf("decodeStaticWebP: %v", err)
	}
	if w, h := store.Bounds(); w != 16 || h != 24 {
		t.Fatalf("bounds = %dx%d, want 16x24", w, h)
	}
	checkPixel(t, store, 4, 12, 255, 0, 0)
	checkPixel(t, store, 14, 12, 255, 0, 0)
}

// 超预算：按源尺寸 40MP 在解码前就报错，文案对齐 Rust。
func TestStaticWebPOverBudget(t *testing.T) {
	_, err := decodeStaticWebP(staticWebP, domain.Region{}, 8000, 5000, 100, 100)
	if err == nil {
		t.Fatal("over-budget decode should fail")
	}
	if err.Error() != "图片过大，且当前系统缺少 WebP 解码器，无法解码" {
		t.Fatalf("error = %q, want budget message", err)
	}
}

// 40MP 的 VP8X 文件头：WIC 解不了、文件头超预算，decodeStore 应返回预算文案。
func TestDecodeStoreWebPOverBudget(t *testing.T) {
	head := make([]byte, 30)
	copy(head[0:4], "RIFF")
	copy(head[8:12], "WEBP")
	copy(head[12:16], "VP8X")
	// VP8X 画布宽高各存 24bit 小端的 (值-1)：10000×4000 ≈ 40MP。
	wm, hm := 10000-1, 4000-1
	head[24] = byte(wm)
	head[25] = byte(wm >> 8)
	head[26] = byte(wm >> 16)
	head[27] = byte(hm)
	head[28] = byte(hm >> 8)
	head[29] = byte(hm >> 16)
	path := filepath.Join(t.TempDir(), "huge.webp")
	if err := os.WriteFile(path, head, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := decodeStore(path, 512)
	if err == nil {
		t.Fatal("huge WebP decodeStore should fail")
	}
	if !strings.Contains(err.Error(), "图片过大，且当前系统缺少 WebP 解码器，无法解码") {
		t.Fatalf("error = %q, want budget message", err)
	}
}

// WIC 路径（Win11 有解码器）或兜底路径（Win10 缺解码器）都应能打开静态 WebP。
func TestDecodeStoreStaticWebP(t *testing.T) {
	store, err := decodeStore(staticWebP, 64)
	if err != nil {
		t.Fatalf("decodeStore: %v", err)
	}
	if w, h := store.Bounds(); w != 64 || h != 48 {
		t.Fatalf("bounds = %dx%d, want 64x48", w, h)
	}
	checkPixel(t, store, 8, 24, 255, 0, 0)
	checkPixel(t, store, 56, 24, 0, 0, 255)
}

// ROI 集成：WIC 区域解码成功或走静态兜底，左右半裁切颜色都应正确。
func TestDecodeRegionStoreStaticWebP(t *testing.T) {
	left, err := decodeRegionStore(staticWebP, domain.Region{X: 0, Y: 0, W: 32, H: 48}, 16, 24)
	if err != nil {
		t.Fatalf("left: %v", err)
	}
	if w, h := left.Bounds(); w != 16 || h != 24 {
		t.Fatalf("left bounds = %dx%d, want 16x24", w, h)
	}
	checkPixel(t, left, 4, 12, 255, 0, 0)

	right, err := decodeRegionStore(staticWebP, domain.Region{X: 32, Y: 0, W: 32, H: 48}, 16, 24)
	if err != nil {
		t.Fatalf("right: %v", err)
	}
	if w, h := right.Bounds(); w != 16 || h != 24 {
		t.Fatalf("right bounds = %dx%d, want 16x24", w, h)
	}
	checkPixel(t, right, 12, 12, 0, 0, 255)
}
