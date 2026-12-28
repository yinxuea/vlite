// Package viewer 的邻居预取尺寸计算：对应 Rust viewer/scaled.rs 的 preview_edge_for。
// 纯算术：按视口与源尺寸算预取预览解码的输出边长上限。
package domain

import "math"

// PreviewEdge 是邻居预取预览的最大长边（像素），对齐 Rust PREFETCH_EDGE。
// 预览只用于翻页瞬间占位，随后由完整底图替换，不必解到视口 2×。
const PreviewEdge = 512

// PreviewEdgeFor 按当前视口、DPI 与源图尺寸算预取预览的目标长边：
// 适应窗口时的物理长边再留 15% 余量，并夹在 [1, PreviewEdge] 内。
func PreviewEdgeFor(viewW, viewH, scaleFactor float64, srcW, srcH int) uint32 {
	if srcW <= 0 || srcH <= 0 {
		return PreviewEdge
	}
	if viewW <= 0 || viewH <= 0 {
		return PreviewEdge
	}
	sf := scaleFactor
	if sf <= 0 {
		sf = 1
	}
	fit := math.Min(viewW/float64(srcW), viewH/float64(srcH))
	edge := math.Max(float64(srcW), float64(srcH)) * fit * sf * 1.15
	if math.IsNaN(edge) || math.IsInf(edge, 0) || edge < 1 {
		return 1
	}
	if edge >= PreviewEdge {
		return PreviewEdge
	}
	return uint32(math.Round(edge))
}
