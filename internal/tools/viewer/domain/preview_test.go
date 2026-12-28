package domain

import "testing"

func TestPreviewEdgeFor(t *testing.T) {
	// 1200×900 在 200×100 视口：fit = 1/9，长边 133.3 × 1.15 ≈ 153。
	if got := PreviewEdgeFor(200, 100, 1, 1200, 900); got != 153 {
		t.Errorf("PreviewEdgeFor(200,100,1,1200,900) = %d, want 153", got)
	}
	// HiDPI 2×：翻倍到约 307，仍不超过上限。
	if got := PreviewEdgeFor(200, 100, 2, 1200, 900); got != 307 {
		t.Errorf("PreviewEdgeFor 2x = %d, want 307", got)
	}
	// 小图适应窗口不放大，但预取上限仍是 512（实际解码 fitInto 不放大）。
	if got := PreviewEdgeFor(800, 600, 1, 100, 100); got != PreviewEdge {
		t.Errorf("small image edge = %d, want %d", got, PreviewEdge)
	}
	// 视口/源尺寸非法时退回上限，绝不能返回 0 让 WIC 拒绝。
	if got := PreviewEdgeFor(0, 0, 1, 100, 100); got != PreviewEdge {
		t.Errorf("zero viewport edge = %d, want %d", got, PreviewEdge)
	}
	if got := PreviewEdgeFor(200, 100, 1, 0, 0); got != PreviewEdge {
		t.Errorf("zero source edge = %d, want %d", got, PreviewEdge)
	}
	// 极小视口下至少为 1（100000 * (1/100000) * 1.15 = 1.15 → 1）。
	if got := PreviewEdgeFor(1, 1, 1, 100000, 100000); got != 1 {
		t.Errorf("tiny edge = %d, want 1", got)
	}
}
