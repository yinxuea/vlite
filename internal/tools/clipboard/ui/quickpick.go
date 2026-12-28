package clipboardui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

// QuickPickController 是 Win+V 风格的紧凑置顶快选小窗状态。
// 单击条目即写回系统剪贴板并关闭小窗；可选尽力自动粘贴到呼出前的前台窗口。
type QuickPickController struct {
	Payload store.Payload
	Search  *ui.Signal[string]
	Version *ui.Signal[uint64]
	Stick   *ui.Signal[bool] // 钉住窗口：置顶且不因失焦或复制条目而关闭
	Toasts  *toast.Stack

	Backend ClipboardBackend
	DataDir string

	LoadFn        func() store.Payload
	SaveFn        func(store.Payload)
	CloseFn       func()
	OpenFullFn    func()
	PasteFn       func()
	FocusSearchFn func()
	Post          func(func())
	AutoPaste     bool

	// ActiveID 是当前键盘高亮的条目；为空时默认第一条。
	ActiveID string

	rev      uint64
	stopTick chan struct{}
}

// NewQuickPickController 造快选控制器。
func NewQuickPickController(p store.Payload, backend ClipboardBackend, dataDir string) *QuickPickController {
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	return &QuickPickController{
		Payload: p,
		Search:  ui.NewSignal(""),
		Version: ui.NewSignal[uint64](1),
		Stick:   ui.NewSignal(false),
		Toasts:  toast.New(3),
		Backend: backend,
		DataDir: dataDir,
		rev:     store.Revision(),
	}
}

// Start 启动设置页改动的轻量轮询；Dispose 停止轮询。
func (q *QuickPickController) Start() {
	if q.stopTick != nil {
		return
	}
	q.stopTick = make(chan struct{})
	ch := q.stopTick
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ch:
				return
			case <-t.C:
				if q.Post != nil {
					q.Post(q.syncRevision)
				} else {
					q.syncRevision()
				}
			}
		}
	}()
}

func (q *QuickPickController) Dispose() {
	if q.stopTick != nil {
		close(q.stopTick)
		q.stopTick = nil
	}
}

func (q *QuickPickController) syncRevision() {
	if q.LoadFn == nil {
		return
	}
	cur := store.Revision()
	if cur == q.rev {
		return
	}
	q.rev = cur
	q.Payload = q.LoadFn()
	q.ActiveID = ""
	q.Version.Update(func(v uint64) uint64 { return v + 1 })
}

// Visible 返回快选小窗展示的条目（固定优先、上限 12 条）。
func (q *QuickPickController) Visible() []*domain.Entry {
	return domain.QuickPickEntries(&q.Payload.History, q.Search.Peek(), domain.SortRecent)
}

// ActiveEntry 返回当前高亮条目；高亮失效时回落到第一条。
func (q *QuickPickController) ActiveEntry() *domain.Entry {
	vis := q.Visible()
	if len(vis) == 0 {
		return nil
	}
	if q.ActiveID != "" {
		for _, e := range vis {
			if e.ID == q.ActiveID {
				return e
			}
		}
	}
	return vis[0]
}

// MoveActive 用方向键移动高亮；从默认第一条开始，按一次 ↓ 到第二条。
func (q *QuickPickController) MoveActive(d int) {
	vis := q.Visible()
	if len(vis) == 0 {
		return
	}
	idx := 0
	if q.ActiveID != "" {
		for i, e := range vis {
			if e.ID == q.ActiveID {
				idx = i
				break
			}
		}
	}
	next := idx + d
	if next < 0 {
		next = 0
	}
	if next >= len(vis) {
		next = len(vis) - 1
	}
	if vis[next].ID != q.ActiveID {
		q.ActiveID = vis[next].ID
		q.bump()
	}
}

// Notice 供 opener 注入的异步副作用回主线程提示使用。
func (q *QuickPickController) Notice(text string) { q.Toasts.Push(text) }

func (q *QuickPickController) bump() {
	q.Version.Update(func(v uint64) uint64 { return v + 1 })
}

func (q *QuickPickController) persist() {
	if q.SaveFn != nil {
		q.SaveFn(q.Payload)
	}
	q.rev = store.Revision()
	q.bump()
}

// Pick 把条目写回系统剪贴板并关闭小窗；可选自动粘贴到原窗口。
func (q *QuickPickController) Pick(e *domain.Entry) {
	if e == nil {
		return
	}
	if err := WriteEntry(q.Backend, q.DataDir, e); err != nil {
		q.Toasts.Push("复制失败：" + err.Error())
		return
	}
	q.Payload.History.MarkUsed(e.ID)
	q.ActiveID = ""
	q.persist()
	if q.Stick.Peek() {
		q.Toasts.Push("已复制到剪贴板：" + e.Preview(24))
		return
	}
	if q.CloseFn != nil {
		q.CloseFn()
	}
	if q.AutoPaste && q.PasteFn != nil {
		// 稍作延迟，等剪贴板与小窗焦点切换稳定后再发送 Ctrl+V。
		time.AfterFunc(120*time.Millisecond, q.PasteFn)
	}
}

// PickFirst 复制当前高亮条目（默认第一条，方向键可改，回车快捷键）。
func (q *QuickPickController) PickFirst() {
	q.Pick(q.ActiveEntry())
}

// HandleFileDrop 把拖入的小窗文件写成剪贴板文件列表并关闭。
func (q *QuickPickController) HandleFileDrop(paths []string) {
	if len(paths) == 0 || q.Backend == nil {
		return
	}
	if err := q.Backend.WriteFiles(paths); err != nil {
		q.Toasts.Push("写入文件列表失败：" + err.Error())
		return
	}
	now := time.Now()
	e := &domain.Entry{
		ID:          domain.NewID(now, ""),
		Kind:        domain.KindFiles,
		Files:       append([]string(nil), paths...),
		Text:        joinLines(paths),
		Fingerprint: domain.Fingerprint(domain.KindFiles, "", paths, nil),
		At:          now,
	}
	q.Payload.History.Add(e, q.Payload.Prefs.MaxItems)
	q.ActiveID = ""
	q.persist()
	if q.Stick.Peek() {
		q.Toasts.Push("已将 " + itoa(len(paths)) + " 个文件/文件夹放入剪贴板")
		return
	}
	if q.CloseFn != nil {
		q.CloseFn()
	}
}

// View 返回快选小窗的 Fluent 紧凑视图。
func (q *QuickPickController) View() func() {
	return func() {
		applyTheme(ui.Current())
		bar := ui.Current().TitleBar()
		b := bar.Get()
		right := float32(32)
		if b.Right > 0 {
			right = b.Right
		}
		ui.Column().Style(rootStyle).OnFileDrop(q.HandleFileDrop).Children(func() {
			ui.Row().Style(s.Of(titleRow, s.Padding(0, right+10, 0, 10))).DragWindow().Children(func() {
				ui.Spacer()
			})
			ui.Row().Style(s.Of(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 10, 6, 10), s.Gap(8),
				s.Background(cSurface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine), s.Align(s.Center))).Children(func() {
				input := ui.TextInput(q.Search).Placeholder("搜索最近复制…").Search()
				input.Style(s.Of(searchInputStyle, s.Width(s.Fill)))
				input.OnChange(func() {
					q.ActiveID = ""
					q.bump()
				})
				input.OnSubmit(func() { q.PickFirst() })
				q.FocusSearchFn = func() { input.Focus() }
				input.Focus()
				ui.Shortcut(0, ui.KeyEscape, func() {
					if q.CloseFn != nil {
						q.CloseFn()
					}
				})
				ui.Shortcut(ui.Ctrl, ui.KeyF, func() { input.Focus() })
				ui.Shortcut(0, ui.KeyUp, func() { q.MoveActive(-1) })
				ui.Shortcut(0, ui.KeyDown, func() { q.MoveActive(1) })
				ui.Shortcut(0, ui.KeyEnter, func() { q.PickFirst() })
				ui.Button(func() string {
					if q.Stick.Get() {
						return "已钉住"
					}
					return "钉住"
				}).Label("钉住快选小窗").Style(smallToolBtn,
					s.When(func() bool { return q.Stick.Get() }, smallToolBtnActive)).
					Tooltip("钉住后失焦不关闭、点条目复制也不关闭；Esc 或再按 Alt+V 关闭").
					OnClick(func() {
						q.Stick.Set(!q.Stick.Peek())
						q.bump()
						// 焦点交回搜索框，↑↓ / Enter 继续可用，不会误触按钮本身。
						if q.FocusSearchFn != nil {
							q.FocusSearchFn()
						}
					})
			})
			ui.ScrollView().Style(s.Of(s.Grow(1), s.MinHeight(0))).Children(func() {
				ui.Column().Style(s.Of(s.Gap(2), s.Padding(6, 8))).Children(func() {
					ui.Dynamic(func() {
						_ = q.Version.Get()
						_ = q.Search.Get()
						vis := q.Visible()
						if len(vis) == 0 {
							ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(24, 12), s.Gap(8), s.Align(s.Center))).Children(func() {
								ui.Text("没有匹配的剪贴板记录").Style(s.Of(s.FontSize(13), s.TextColor(cText)))
								if q.Search.Peek() != "" {
									ui.Button("清空搜索").Label("清空搜索").Style(smallToolBtn).OnClick(func() {
										q.Search.Set("")
										q.ActiveID = ""
										q.bump()
									})
								} else {
									ui.Text("复制内容后按 Alt+V 即可快速取回。").Style(emptyDesc)
								}
							})
							return
						}
						active := q.ActiveEntry()
						ui.For(func() []*domain.Entry { return vis },
							func(e *domain.Entry) uint64 {
								n := uint64(1)
								for _, r := range e.ID {
									n = n*31 + uint64(r)
								}
								return n
							},
							func(e *domain.Entry) { q.quickRow(e, active != nil && active.ID == e.ID) })
					})
				})
			})
			ui.Row().Style(s.Of(s.Width(s.Fill), s.NoShrink(true), s.Padding(6, 10), s.Gap(8), s.Align(s.Center),
				s.Background(cSurface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(cLine))).Children(func() {
				ui.Dynamic(func() {
					_ = q.Version.Get()
					ui.Text("共 " + strconv.Itoa(len(q.Payload.History.Entries)) + " 条 · ↑↓ 选择 · Enter 复制").Style(statusText)
				})
				ui.Spacer()
				ui.Button("全部历史").Label("打开完整剪贴板窗口").Style(smallToolBtn).
					OnClick(func() {
						if q.OpenFullFn != nil {
							q.OpenFullFn()
						}
					})
				ui.Button("关闭").Label("关闭快选小窗").Style(smallToolBtn).
					OnClick(func() {
						if q.CloseFn != nil {
							q.CloseFn()
						}
					})
			})
			q.Toasts.View(40)()
		})
	}
}

func (q *QuickPickController) quickRow(e *domain.Entry, active bool) {
	sub := domain.KindLabel(e.Kind) + " · " + formatTime(e.At)
	if e.Pinned {
		sub = "固定 · " + sub
	}
	if e.UseCount > 0 {
		sub += " · 复制 " + strconv.Itoa(e.UseCount) + " 次"
	}
	ui.Button("").Label("选择并复制：" + e.Preview(60)).
		Style(s.Of(rowStyle, s.Padding(6, 8), s.Justify(s.Start),
			s.When(active, rowSelected))).
		Tooltip(e.Preview(120) + "（单击复制并关闭）").
		ContextMenu(func(m *ui.Menu) { q.quickContextMenu(m, e) }).
		OnClick(func() { q.Pick(e) }).Children(func() {
		ui.Box().Style(s.Of(rowIndicator, s.When(active, rowIndicatorOn)))
		if e.Pinned {
			ui.Icon(iconPin).Style(s.Of(icon16, s.TextColor(cAccent)))
		} else {
			ui.Icon(kindIcon(string(e.Kind))).Style(icon16)
		}
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))).Children(func() {
			ui.Text(e.Preview(60)).Style(rowText)
			ui.Text(sub).Style(metaText)
		})
	})
}

func (q *QuickPickController) quickContextMenu(m *ui.Menu, e *domain.Entry) {
	m.Item("复制并关闭").OnClick(func() { q.Pick(e) })
	if e.Pinned {
		m.Item("取消固定").OnClick(func() {
			q.Payload.History.TogglePin(e.ID)
			q.persist()
		})
	} else {
		m.Item("固定此条").OnClick(func() {
			q.Payload.History.TogglePin(e.ID)
			q.persist()
		})
	}
	m.Separator()
	m.Item("打开完整历史").OnClick(func() {
		if q.OpenFullFn != nil {
			q.OpenFullFn()
		}
	})
}
