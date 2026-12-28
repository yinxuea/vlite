package domain

import (
	"image"
	"image/color"
	"testing"
)

func TestComputeHistogramBGRAAndRGBA(t *testing.T) {
	// BGRA 顺序：第一像素纯红 (B=0,G=0,R=255)，第二像素纯绿，第三像素纯蓝。
	bgra := []byte{
		0, 0, 255, 255,
		0, 255, 0, 255,
		255, 0, 0, 255,
	}
	h := ComputeHistogram(NewBGRAStore(bgra, 3, 1), 0)
	if h.Samples != 3 {
		t.Fatalf("Samples = %d, want 3", h.Samples)
	}
	if h.R[255] != 1 || h.G[255] != 1 || h.B[255] != 1 {
		t.Errorf("通道峰值不符: R255=%d G255=%d B255=%d", h.R[255], h.G[255], h.B[255])
	}
	// Rec.601 下纯红亮度 ~77，纯绿 ~150，纯蓝 ~29。
	if h.L[76] != 1 || h.L[149] != 1 || h.L[28] != 1 {
		t.Errorf("亮度分桶不符: L76=%d L149=%d L28=%d", h.L[76], h.L[149], h.L[28])
	}
	if h.Peak() != 1 {
		t.Errorf("Peak = %d, want 1", h.Peak())
	}
	bins := h.BinValues(0)
	if len(bins) != HistogramBins || bins[HistogramBins-1] != 0.25 {
		t.Errorf("R 通道降采样异常: len=%d last=%v", len(bins), bins[len(bins)-1])
	}
	rows := h.StatsRows()
	if len(rows) != 3 {
		t.Fatalf("统计行数 = %d, want 3", len(rows))
	}

	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	img.SetRGBA(1, 0, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	h2 := ComputeHistogram(NewRGBAStore(img), 0)
	if h2.Samples != 2 || h2.L[255] != 1 || h2.L[0] != 1 {
		t.Errorf("RGBA 统计不符: %+v", h2)
	}
	if h2.ShadowPct != 50 || h2.HighlightPct != 50 {
		t.Errorf("溢出比例不符: shadow=%.1f highlight=%.1f", h2.ShadowPct, h2.HighlightPct)
	}
}

func TestComputeHistogramSamplingAndEmpty(t *testing.T) {
	if !ComputeHistogram(nil, 0).Empty() {
		t.Error("nil store 应返回空直方图")
	}
	if !ComputeHistogram(NewBGRAStore(nil, 0, 0), 0).Empty() {
		t.Error("空像素应返回空直方图")
	}
	// 100×100 全白图，限制采样 100，只应统计约 100 个像素且统计值稳定。
	bgra := make([]byte, 100*100*4)
	for i := range bgra {
		bgra[i] = 255
	}
	h := ComputeHistogram(NewBGRAStore(bgra, 100, 100), 100)
	if h.Samples != 100 {
		t.Fatalf("采样数 = %d, want 100", h.Samples)
	}
	if h.L[255] != 100 || h.MeanR != 255 || h.ShadowPct != 0 || h.HighlightPct != 100 {
		t.Errorf("全白采样统计不符: %+v", h)
	}
	if got := len(ComputeHistogram(nil, 0).BinValues(3)); got != HistogramBins {
		t.Errorf("空直方图柱数 = %d", got)
	}
}
