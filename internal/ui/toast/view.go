package toast

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
)

// View 返回底座 / 工具窗口的通知浮层视图：底部对齐，最新一条在最下，
// 新通知到来时旧通知向上平移，到期后淡出。bottom 为距容器底边的距离。
// 首次挂载时同时启用按需过期调度，窗口无需自己跑心跳清理。
func (st *Stack) View(bottom float32) func() {
	ver := ui.NewSignal[uint64](st.Version())
	st.Subscribe(func() { ver.Set(st.Version()) })
	st.startAutoExpire()
	return func() {
		// 容器覆盖整个可用区域以便内容靠底对齐；空白区穿透点击，
		// 只有实际的提示条与按钮接收指针事件。
		noneHit := func(float32, float32, ui.Rect) bool { return false }
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(bottom),
			s.Align(s.Center),
		)).HitTest(noneHit).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.Height(s.Fill),
				s.Justify(s.End), s.Align(s.Center), s.Gap(8),
				fluent.DynamicMotion(fluent.SideMotion),
			)).HitTest(noneHit).Children(func() {
				ui.For(func() []*Entry {
					ver.Get()
					return st.Items()
				}, func(e *Entry) uint64 { return e.ID }, func(e *Entry) {
					ui.Row().Style(s.Of(
						rowStyle(),
						s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
						fluent.DynamicMotion(fluent.FadeMotion),
					)).OnHover(func(in bool) { st.SetHovered(e.ID, in) }).Children(func() {
						ui.Text(e.Text).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text)))
						for _, a := range e.Actions {
							act := a
							btn := ui.Button(act.Label).Label(act.Label).Style(actionBtnStyle()).
								OnClick(func() {
									if act.OnClick != nil {
										_ = act.OnClick()
									}
								})
							if act.Tooltip != "" {
								btn.Tooltip(act.Tooltip)
							}
						}
					})
				})
			})
		})
	}
}

// expiryScheduler 按最早到期时刻安排一次定时器，空栈时不占用任何资源。
// 这样底座与任意工具窗口都无需再自己跑心跳 Tick 清理通知。
type expiryScheduler struct {
	stack *Stack
	mu    sync.Mutex
	timer *time.Timer
	gen   uint64
}

func (st *Stack) startAutoExpire() {
	if st.sched != nil {
		return
	}
	sc := &expiryScheduler{stack: st}
	st.sched = sc
	st.Subscribe(func() { sc.schedule() })
	sc.schedule()
}

func (sc *expiryScheduler) schedule() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.timer != nil {
		sc.timer.Stop()
		sc.timer = nil
	}
	sc.gen++
	gen := sc.gen

	now := time.Now()
	items := sc.stack.Items()
	var deadline time.Time
	for _, e := range items {
		if e.hovered {
			continue // 悬停中暂停计时，移开后由 SetHovered 重排
		}
		d := e.At.Add(e.Duration)
		if deadline.IsZero() || d.Before(deadline) {
			deadline = d
		}
	}
	if deadline.IsZero() {
		if len(items) == 0 {
			return
		}
		deadline = now.Add(250 * time.Millisecond) // 全悬停时稍后重查
	}
	wait := deadline.Sub(now)
	if wait < 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	sc.timer = time.AfterFunc(wait, func() {
		mygo.RunOnMain(func() {
			sc.mu.Lock()
			valid := gen == sc.gen
			sc.mu.Unlock()
			if !valid {
				return
			}
			sc.stack.Tick(time.Now()) // 有变化会 notify 并触发下一轮 schedule
			sc.schedule()             // 无变化时重排（如悬停重查）
		})
	})
}

// 全部使用 Fluent 语义令牌，随工具窗口的浅/深主题与系统强调色变化。
func rowStyle() s.Attr {
	return s.Of(
		s.Gap(6), s.Align(s.Center),
		s.Padding(5, 8, 5, 14), s.Radius(16),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	)
}

func actionBtnStyle() s.Attr {
	return s.Of(
		s.Height(26), s.Padding(0, 8), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent),
		s.FontSize(12), s.TextColor(s.Palette.Accent),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}
