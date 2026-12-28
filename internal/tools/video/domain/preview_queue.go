// Package domain 的预览调度：合并高频拖动/悬停请求，按 CPU 空闲度与解码耗时自适应节流。
package domain

import "time"

// PreviewKind 区分低清悬停缩略图与拖动时的画面实时预览。
type PreviewKind int

const (
	PreviewHover PreviewKind = iota
	PreviewScrub
)

// PreviewRequest 是一次后台解码请求；Gen 用于丢弃过期结果。
type PreviewRequest struct {
	Kind PreviewKind
	Path string
	At   time.Duration
	Gen  uint64
}

// PreviewQueue 为每类预览只保留最新一条请求，拖动优先于悬停。
// 单 worker 顺序消费，保证 CPU 不被多路解码打满，也不堆积过期目标。
type PreviewQueue struct {
	hover *PreviewRequest
	scrub *PreviewRequest
}

// Push 覆盖同类型的旧请求（latest wins）。
func (q *PreviewQueue) Push(r PreviewRequest) {
	cp := r
	switch r.Kind {
	case PreviewScrub:
		q.scrub = &cp
	default:
		q.hover = &cp
	}
}

// Take 取出最高优先级的一条请求：拖动优先，其次悬停；空队列返回 ok=false。
func (q *PreviewQueue) Take() (PreviewRequest, bool) {
	if q.scrub != nil {
		r := *q.scrub
		q.scrub = nil
		return r, true
	}
	if q.hover != nil {
		r := *q.hover
		q.hover = nil
		return r, true
	}
	return PreviewRequest{}, false
}

// Clear 丢弃所有待处理请求。
func (q *PreviewQueue) Clear() { q.hover, q.scrub = nil, nil }

// ClearHover 只丢弃悬停请求，避免影响正在进行的拖动预览。
func (q *PreviewQueue) ClearHover() { q.hover = nil }

// ClearScrub 只丢弃拖动请求。
func (q *PreviewQueue) ClearScrub() { q.scrub = nil }

// Len 返回待处理请求条数（0..2）。
func (q *PreviewQueue) Len() int {
	n := 0
	if q.hover != nil {
		n++
	}
	if q.scrub != nil {
		n++
	}
	return n
}

// PreviewDelay 决定下一次解码派发的等待时间，策略是「实时优先、不吝啬性能」：
//   - CPU 空闲比例 ≥ 15%（配置够跑）：0 等待，鼠标一动就立刻派发，单 worker 串行解码，
//     队列只保留最新目标，天然不会积压过时帧；
//   - 只有 CPU 真正饱和（< 15%）时才按上次解码耗时做轻微退避，避免主线程卡顿。
func PreviewDelay(lastCost time.Duration, idleRatio float64, kind PreviewKind) time.Duration {
	if idleRatio < 0 {
		idleRatio = 0
	}
	if idleRatio > 1 {
		idleRatio = 1
	}
	if idleRatio >= 0.15 {
		return 0
	}
	if lastCost <= 0 {
		return 20 * time.Millisecond
	}
	backoff := lastCost
	if backoff > 60*time.Millisecond {
		backoff = 60 * time.Millisecond
	}
	if kind == PreviewHover && backoff < 20*time.Millisecond {
		backoff = 20 * time.Millisecond
	}
	return backoff
}
