// Package toast 是底座与所有工具共用的通知浮层组件：纯状态与 MyGo 视图分离。
// 底座窗口、图片查看器、视频播放器各自持有一个 Stack 实例；新通知追加到栈底，
// 旧通知自然上移，到期后淡出，不再出现「新通知顶掉上一条」的情况。
//
// 用法：窗口持有一个 toast.New(3)，视图里挂 Toasts.View(bottom)()，
// 之后直接 Toasts.Push(msg) 即可；组件自行调度过期，窗口无需手写心跳 Tick。
// 所有 Stack 操作应在窗口主线程执行（与 MyGo Signal 一致）。
package toast

import "time"

const (
	// DefaultDuration 是普通提示的停留时间。
	DefaultDuration = 3 * time.Second
	// ActionDuration 是带操作按钮提示的停留时间，留出点击时间。
	ActionDuration = 10 * time.Second
	// DefaultMax 是同时显示的最大条数。
	DefaultMax = 3
)

// Action 是提示条尾部的一个 Fluent 文字按钮。
type Action struct {
	Label   string
	Tooltip string
	OnClick func() error
}

// Entry 是一条不可变通知（hovered 仅由 Stack 内部维护）。
type Entry struct {
	ID       uint64
	Text     string
	At       time.Time
	Duration time.Duration
	Actions  []Action
	hovered  bool
}

// Option 配置一条通知的停留时间与操作按钮。
type Option func(*Entry)

// WithDuration 覆盖默认停留时间（<=0 使用 DefaultDuration）。
func WithDuration(d time.Duration) Option {
	return func(e *Entry) {
		if d > 0 {
			e.Duration = d
		}
	}
}

// WithActions 在提示条尾部追加操作按钮。
func WithActions(actions ...Action) Option {
	return func(e *Entry) { e.Actions = append(e.Actions, actions...) }
}

// Stack 是一个工具窗口的通知队列，只保存最新 max 条。
// 内部以 *Entry 存放：MyGo 的 ui.For 按指针相等复用旧行，
// 新通知到来时旧行只平移而不重建，才能保持上移动画。
type Stack struct {
	entries   []*Entry
	nextID    uint64
	ver       uint64
	max       int
	listeners []func()
	sched     *expiryScheduler // View 首次挂载时启动的按需过期调度
}

// Subscribe 注册变更回调，供视图把纯状态变化桥接到 MyGo Signal。
func (s *Stack) Subscribe(fn func()) { s.listeners = append(s.listeners, fn) }

func (s *Stack) notify() {
	for _, fn := range s.listeners {
		fn()
	}
}

// New 创建容量为 max 的通知栈（max<=0 取 DefaultMax）。
func New(max int) *Stack {
	if max <= 0 {
		max = DefaultMax
	}
	return &Stack{max: max}
}

// Push 追加一条通知并返回其 ID；超出容量时丢弃最旧的一条。
func (s *Stack) Push(text string, opts ...Option) uint64 {
	return s.PushAt(time.Now(), text, opts...)
}

// PushAt 与 Push 相同，但显式指定出现时刻，便于测试控制过期。
func (s *Stack) PushAt(now time.Time, text string, opts ...Option) uint64 {
	s.nextID++
	e := &Entry{ID: s.nextID, Text: text, At: now, Duration: DefaultDuration}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	if e.Duration <= 0 {
		e.Duration = DefaultDuration
	}
	s.entries = append(s.entries, e)
	if len(s.entries) > s.max {
		s.entries = s.entries[len(s.entries)-s.max:]
	}
	s.ver++
	s.notify()
	return e.ID
}

// Items 返回当前通知列表（时间从旧到新，最新在末尾）。
func (s *Stack) Items() []*Entry {
	out := make([]*Entry, len(s.entries))
	copy(out, s.entries)
	return out
}

// Version 返回栈的修订号；视图用它跟踪 Push/Tick/Clear 变化。
func (s *Stack) Version() uint64 { return s.ver }

// Tick 清理所有已到期的通知，返回是否发生变化。
// 悬停中的通知不会过期，鼠标移开后重新计时。
func (s *Stack) Tick(now time.Time) bool {
	kept := s.entries[:0]
	changed := false
	for _, e := range s.entries {
		if !e.hovered && now.Sub(e.At) >= e.Duration {
			changed = true
			continue
		}
		kept = append(kept, e)
	}
	for i := len(kept); i < len(s.entries); i++ {
		s.entries[i] = nil
	}
	s.entries = kept
	if changed {
		s.ver++
		s.notify()
	}
	return changed
}

// SetHovered 标记某条通知是否被鼠标悬停；移开时重新计时。
func (s *Stack) SetHovered(id uint64, on bool) {
	for i := range s.entries {
		if s.entries[i].ID != id {
			continue
		}
		if on {
			s.entries[i].hovered = true
		} else if s.entries[i].hovered {
			s.entries[i].hovered = false
			s.entries[i].At = time.Now()
			s.notify() // 让自动过期调度按新的到期时刻重排
		}
		return
	}
}

// Clear 清空所有通知。
func (s *Stack) Clear() {
	if len(s.entries) == 0 {
		return
	}
	s.entries = nil
	s.ver++
	s.notify()
}
