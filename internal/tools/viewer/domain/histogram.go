// Package viewer 的图片直方图：从已解码的 BGRA / RGBA 缓存直接统计
// R / G / B / 亮度分布与曝光统计，不额外解码原图。纯逻辑可单测。
package domain

import (
	"fmt"
	"math"
)

// HistogramBins 是显示用的降采样柱数（256 级合并到 64 柱，避免过密）。
const HistogramBins = 64

// HistogramMaxSamples 是单张图统计的采样上限：超大图按等距步进抽样，
// 保证翻页时的额外开销恒定在毫秒级且内存不随图片尺寸增长。
const HistogramMaxSamples = 120000

// Histogram 是 R/G/B/亮度四通道的 256 级直方图与曝光统计。
type Histogram struct {
	R, G, B, L   [256]uint32
	Samples      uint64
	MeanR        float64
	MeanG        float64
	MeanB        float64
	ShadowPct    float64 // 亮度 ≤ 8 的像素占比（暗部溢出）
	HighlightPct float64 // 亮度 ≥ 247 的像素占比（高光溢出）
}

// Empty 返回是否没有有效样本。
func (h Histogram) Empty() bool { return h.Samples == 0 }

// Peak 返回四通道中的最大柱值（忽略纯黑/纯白端点，避免纯色背景压扁整条曲线），
// 供归一化绘制；若有效区间全为 0 则回退到包含端点的峰值。
func (h Histogram) Peak() uint32 {
	maxOf := func(lo, hi int) uint32 {
		var p uint32
		for i := lo; i < hi; i++ {
			if h.R[i] > p {
				p = h.R[i]
			}
			if h.G[i] > p {
				p = h.G[i]
			}
			if h.B[i] > p {
				p = h.B[i]
			}
			if h.L[i] > p {
				p = h.L[i]
			}
		}
		return p
	}
	if p := maxOf(1, 255); p > 0 {
		return p
	}
	return maxOf(0, 256)
}

// BinValues 把 256 级直方图降采样到 HistogramBins 柱并归一化到 [0,1]，
// 便于 UI 按固定柱数绘制而不依赖最大柱值是否为 0。
func (h Histogram) BinValues(channel int) []float32 {
	out := make([]float32, HistogramBins)
	peak := h.Peak()
	if peak == 0 {
		return out
	}
	var src *[256]uint32
	switch channel {
	case 0:
		src = &h.R
	case 1:
		src = &h.G
	case 2:
		src = &h.B
	default:
		src = &h.L
	}
	per := 256 / HistogramBins
	for i := range out {
		var sum uint32
		for j := 0; j < per; j++ {
			sum += src[i*per+j]
		}
		v := float64(sum) / float64(per) / float64(peak)
		if v > 1 {
			v = 1
		}
		out[i] = float32(v)
	}
	return out
}

// StatsRows 返回信息面板可展示的曝光统计行。
func (h Histogram) StatsRows() []ImageInfo {
	if h.Empty() {
		return nil
	}
	return []ImageInfo{
		{"平均 RGB", fmt.Sprintf("%.0f / %.0f / %.0f", h.MeanR, h.MeanG, h.MeanB)},
		{"暗部溢出", fmt.Sprintf("%.1f%%", h.ShadowPct)},
		{"高光溢出", fmt.Sprintf("%.1f%%", h.HighlightPct)},
	}
}

// ComputeHistogram 按等距步进从 RGBAStore 采样最多 maxSamples 个像素。
// maxSamples <= 0 时使用 HistogramMaxSamples。BGRA 缓存直接按 B,G,R 下标读，
// 与取色/像素换算保持同一通道顺序。
func ComputeHistogram(store *RGBAStore, maxSamples int) Histogram {
	var h Histogram
	if store == nil {
		return h
	}
	if maxSamples <= 0 {
		maxSamples = HistogramMaxSamples
	}
	w, hPx := store.Bounds()
	if w <= 0 || hPx <= 0 {
		return h
	}
	total := uint64(w) * uint64(hPx)
	step := uint64(1)
	if total > uint64(maxSamples) {
		step = total / uint64(maxSamples)
		if step < 1 {
			step = 1
		}
	}
	var sumR, sumG, sumB uint64
	var shadows, highlights uint64
	for idx := uint64(0); idx < total; idx += step {
		sx := int(idx % uint64(w))
		sy := int(idx / uint64(w))
		p, ok := store.Sample(sx, sy)
		if !ok {
			continue
		}
		h.R[p.R]++
		h.G[p.G]++
		h.B[p.B]++
		// Rec.601 整数亮度，避免浮点开销；与常见直方图软件一致。
		luma := uint8((77*uint32(p.R) + 150*uint32(p.G) + 29*uint32(p.B)) >> 8)
		h.L[luma]++
		sumR += uint64(p.R)
		sumG += uint64(p.G)
		sumB += uint64(p.B)
		if luma <= 8 {
			shadows++
		}
		if luma >= 247 {
			highlights++
		}
		h.Samples++
	}
	if h.Samples == 0 {
		return h
	}
	n := float64(h.Samples)
	h.MeanR = math.Round(float64(sumR)/n*10) / 10
	h.MeanG = math.Round(float64(sumG)/n*10) / 10
	h.MeanB = math.Round(float64(sumB)/n*10) / 10
	h.ShadowPct = math.Round(float64(shadows)/n*1000) / 10
	h.HighlightPct = math.Round(float64(highlights)/n*1000) / 10
	return h
}
