// Package viewer 的幻灯片状态机：播放/停止、间隔、随机顺序、计时推进。
// 对应 Rust viewer/slideshow.rs：间隔固定 2/3/5 秒三档，默认 3 秒。
package domain

import "math/rand"

// SlideIntervals 是可选的播放间隔（秒），与 Rust INTERVALS 对齐。
var SlideIntervals = []int{2, 3, 5}

// SlideState 是幻灯片的可测试状态。
type SlideState struct {
	Playing  bool
	Interval int // 秒
	Shuffle  bool
	ticks    int
	rng      *rand.Rand
}

// NewSlideState 建默认状态（间隔 3 秒，非随机）。
func NewSlideState() SlideState {
	return SlideState{Interval: 3}
}

// Toggle 起停幻灯片。
func (s *SlideState) Toggle() bool {
	s.Playing = !s.Playing
	s.ticks = 0
	return s.Playing
}

// Stop 停止，返回是否发生了从播放到停止的变化。
func (s *SlideState) Stop() bool {
	if !s.Playing {
		return false
	}
	s.Playing = false
	s.ticks = 0
	return true
}

// SetInterval 设置间隔并夹取到 [1, 60] 秒（兼容旧接口）。
func (s *SlideState) SetInterval(sec int) {
	if sec < 1 {
		sec = 1
	}
	if sec > 60 {
		sec = 60
	}
	s.Interval = sec
}

// NextInterval 切到下一个间隔档位（2 → 3 → 5 → 2）。
func (s *SlideState) NextInterval() int {
	s.Interval = NextSlideInterval(s.Interval)
	s.ticks = 0
	return s.Interval
}

// NextSlideInterval 返回下一档幻灯片间隔；非法值回到第一档。
func NextSlideInterval(sec int) int {
	for i, v := range SlideIntervals {
		if v == sec {
			return SlideIntervals[(i+1)%len(SlideIntervals)]
		}
	}
	return SlideIntervals[0]
}

// IntervalText 返回菜单里的间隔文案，如 "3 秒"。
func (s SlideState) IntervalText() string { return itoa(s.Interval) + " 秒" }

// ToggleShuffle 切换随机顺序。
func (s *SlideState) ToggleShuffle() bool {
	s.Shuffle = !s.Shuffle
	return s.Shuffle
}

// Tick 累计一次定时事件；到达间隔返回 true（调用方据此翻页）。
func (s *SlideState) Tick() bool {
	if !s.Playing {
		return false
	}
	s.ticks++
	if s.ticks >= s.Interval {
		s.ticks = 0
		return true
	}
	return false
}

// NextIndex 根据是否随机返回下一张下标。
func (s *SlideState) NextIndex(current, n int) int {
	if n <= 0 {
		return 0
	}
	if !s.Shuffle || n == 1 {
		return (current + 1) % n
	}
	if s.rng == nil {
		s.rng = rand.New(rand.NewSource(int64(n + current + s.Interval)))
	}
	next := s.rng.Intn(n)
	if next == current {
		next = (next + 1 + s.rng.Intn(n-1)) % n
	}
	return next
}
