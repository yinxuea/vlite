// 剪贴板工具控制器：状态与动作分发（无窗口可单测），视图在 view.go。
package clipboardui

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

// FilterKinds 是筛选分段控件与 domain.Kind 的对应顺序（最后一项为只看固定）。
var FilterKinds = []domain.Kind{"", domain.KindText, domain.KindLink, domain.KindFiles, domain.KindImage, domain.KindPinned}

// undoSnapshot 保存一次删除/清空前的历史快照，用于「撤销」按钮与 Ctrl+Z。
type undoSnapshot struct {
	Label   string
	Entries []*domain.Entry
}

// Controller 持有剪贴板历史、偏好与界面信号。
type Controller struct {
	Payload    store.Payload
	Keys       domain.KeyMap
	Search     *ui.Signal[string]
	Filter     *ui.Signal[int]
	TimeRange  *ui.Signal[int]
	SortMode   *ui.Signal[int]
	SelectedID *ui.Signal[string]
	Version    *ui.Signal[uint64]
	Paused     *ui.Signal[bool]
	TopMost    *ui.Signal[bool]
	ClearArmed *ui.Signal[bool]
	EditingID  *ui.Signal[string] // 正在编辑的条目 ID（"" 表示未编辑）
	EditText   *ui.Signal[string] // 编辑中的文本
	ShowSource *ui.Signal[bool]   // 文档预览是否显示源码
	Page       *ui.Signal[int]    // 当前页码（从 0 开始）
	Toasts     *toast.Stack

	Backend ClipboardBackend
	DataDir string

	// 多选状态：SelectedIDs 为空表示仅按 SelectedID 单选。
	SelectedIDs map[string]bool
	AnchorID    string
	undo        *undoSnapshot

	// 宿主/opener 注入的副作用。
	LoadFn        func() store.Payload
	SaveFn        func(store.Payload)
	RevealFn      func(path string)
	OpenURLFn     func(url string)
	SaveImageFn   func(png []byte, name string)
	AlwaysOnTopFn func(on bool)
	FocusSearchFn func()
	QuickPickFn   func()
	Post          func(func())
	CloseFn       func()

	SearchFocused bool
	EditFocused   bool
	// PageSize 是列表每页条数；<=0 时使用默认值 DefaultPageSize。
	PageSize int

	images        map[string]*ui.Bitmap
	rev           uint64
	stopTick      chan struct{}
	clearTimer    *time.Timer
	clearDeadline time.Time
}

// NewController 造控制器；backend 可为 nil（仅测试 UI 布局时）。
func NewController(p store.Payload, keys domain.KeyMap, backend ClipboardBackend, dataDir string) *Controller {
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	return &Controller{
		Payload:     p,
		Keys:        keys,
		Search:      ui.NewSignal(""),
		Filter:      ui.NewSignal(0),
		TimeRange:   ui.NewSignal(domain.TimeAll),
		SortMode:    ui.NewSignal(domain.SortRecent),
		SelectedID:  ui.NewSignal(""),
		Version:     ui.NewSignal[uint64](1),
		Paused:      ui.NewSignal(p.Paused),
		TopMost:     ui.NewSignal(p.Prefs.AlwaysOnTop),
		ClearArmed:  ui.NewSignal(false),
		EditingID:   ui.NewSignal(""),
		EditText:    ui.NewSignal(""),
		ShowSource:  ui.NewSignal(false),
		Page:        ui.NewSignal(0),
		PageSize:    DefaultPageSize,
		Toasts:      toast.New(3),
		Backend:     backend,
		DataDir:     dataDir,
		SelectedIDs: map[string]bool{},
		Post:        mygo.RunOnMain,
		images:      map[string]*ui.Bitmap{},
		rev:         store.Revision(),
	}
}

// Start 订阅后台 Daemon / 设置页的持久化改动并同步视图；系统剪贴板监听由进程级 Daemon 统一持有。
func (c *Controller) Start() {
	if c.stopTick != nil {
		return
	}
	PruneImages(c.DataDir, c.Payload.History)
	if c.AlwaysOnTopFn != nil {
		c.AlwaysOnTopFn(c.Payload.Prefs.AlwaysOnTop)
	}
	c.stopTick = make(chan struct{})
	ch := c.stopTick
	go func() {
		t := time.NewTicker(400 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ch:
				return
			case <-t.C:
				c.post(func() {
					c.syncRevision()
					// 清空确认倒计时每秒刷新按钮文字，到点自动解除。
					if c.ClearArmed.Peek() && !c.clearDeadline.IsZero() {
						if time.Now().After(c.clearDeadline) {
							c.ClearArmed.Set(false)
							c.clearDeadline = time.Time{}
							c.bump()
						} else {
							c.bump()
						}
					}
				})
			}
		}
	}()
}

func (c *Controller) post(fn func()) {
	if c.Post != nil {
		c.Post(fn)
		return
	}
	fn()
}

// Dispose 停止视图同步并释放图片位图（不影响进程级后台捕获）。
func (c *Controller) Dispose() {
	if c.stopTick != nil {
		close(c.stopTick)
		c.stopTick = nil
	}
	if c.clearTimer != nil {
		c.clearTimer.Stop()
		c.clearTimer = nil
	}
	c.images = map[string]*ui.Bitmap{}
}

// DefaultPageSize 是剪贴板列表每页默认条数。
const DefaultPageSize = 50

func (c *Controller) pageSize() int {
	if c.PageSize <= 0 {
		return DefaultPageSize
	}
	return c.PageSize
}

func (c *Controller) filterKind() domain.Kind {
	idx := c.Filter.Peek()
	if idx < 0 || idx >= len(FilterKinds) {
		idx = 0
	}
	return FilterKinds[idx]
}

// QueryOptions 返回当前界面筛选条件对应的查询参数。
func (c *Controller) QueryOptions() store.QueryOptions {
	return store.QueryOptions{
		Search:    c.Search.Peek(),
		Kind:      c.filterKind(),
		TimeRange: c.TimeRange.Peek(),
		Sort:      c.SortMode.Peek(),
		Limit:     c.pageSize(),
		Offset:    c.Page.Peek() * c.pageSize(),
	}
}

// PageData 返回当前页的查询结果（SQLite 模式走 SQL 分页，内存模式走 FilterWith 分页）。
func (c *Controller) PageData() store.Page {
	opts := c.QueryOptions()
	if store.SQLiteActive() {
		if page, err := store.Query(core.ConfigWithLegacy{}, opts, c.DataDir); err == nil {
			return page
		}
	}
	return store.QueryPayload(c.Payload, opts)
}

// TotalCount 返回当前筛选条件下的总条数。
func (c *Controller) TotalCount() int {
	return c.PageData().Total
}

// PageCount 返回总页数（至少 1）。
func (c *Controller) PageCount() int {
	page := c.PageData()
	n := (page.Total + c.pageSize() - 1) / c.pageSize()
	if n < 1 {
		n = 1
	}
	return n
}

// SetPage 切换页码并夹取到合法范围，随后同步选中项。
func (c *Controller) SetPage(p int) {
	total := c.PageCount()
	if p < 0 {
		p = 0
	}
	if p >= total {
		p = total - 1
	}
	if c.Page.Peek() != p {
		c.Page.Set(p)
	}
	c.syncSelectionToVisible()
	c.bump()
}

// syncRevision 感知设置页对偏好或历史的修改（含清空历史、置顶开关）。
func (c *Controller) syncRevision() {
	if c.LoadFn == nil {
		return
	}
	cur := store.Revision()
	if cur == c.rev {
		return
	}
	c.rev = cur
	c.Payload = c.LoadFn()
	PruneImages(c.DataDir, c.Payload.History)
	if c.Paused.Peek() != c.Payload.Paused {
		c.Paused.Set(c.Payload.Paused)
	}
	if c.TopMost.Peek() != c.Payload.Prefs.AlwaysOnTop {
		c.TopMost.Set(c.Payload.Prefs.AlwaysOnTop)
		if c.AlwaysOnTopFn != nil {
			c.AlwaysOnTopFn(c.Payload.Prefs.AlwaysOnTop)
		}
	}
	if c.Selected() == nil {
		c.clearSelection()
	}
	if id := c.EditingID.Peek(); id != "" {
		if c.Payload.History.ByID(id) == nil {
			c.EditingID.Set("")
			c.EditFocused = false
		} else {
			// 编辑中后台又有新剪贴板内容时只刷新数据，不重建详情页，
			// 否则 TextArea 被重新挂载会丢光标和选区。
			return
		}
	}
	c.Version.Update(func(v uint64) uint64 { return v + 1 })
}

// Visible 返回按搜索词、类型、时间范围和排序模式筛选后的条目。
func (c *Controller) Visible() []*domain.Entry {
	return c.PageData().Entries
}

// Selected 返回主选中条目；被过滤掉时返回 nil。
func (c *Controller) Selected() *domain.Entry {
	for _, e := range c.Visible() {
		if e.ID == c.SelectedID.Peek() {
			return e
		}
	}
	return nil
}

// SelectedEntries 返回当前选中的全部条目（多选时按可见顺序）。
func (c *Controller) SelectedEntries() []*domain.Entry {
	vis := c.Visible()
	if len(c.SelectedIDs) == 0 {
		if e := c.Selected(); e != nil {
			return []*domain.Entry{e}
		}
		return nil
	}
	out := make([]*domain.Entry, 0, len(c.SelectedIDs))
	for _, e := range vis {
		if c.SelectedIDs[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

func (c *Controller) clearSelection() {
	if c.EditingID.Peek() != "" {
		c.EditingID.Set("")
		c.EditFocused = false
	}
	c.SelectedIDs = map[string]bool{}
	c.AnchorID = ""
	c.SelectedID.Set("")
	c.bump()
}

// syncSelectionToVisible 在切换搜索/类型/时间/排序后同步选中状态：
// 当前选中项若被筛掉，就自动选中结果第一条，避免右侧详情还显示上一条无关内容。
func (c *Controller) syncSelectionToVisible() {
	c.clampPage()
	vis := c.Visible()
	kept := map[string]bool{}
	for _, e := range vis {
		kept[e.ID] = true
	}
	changed := false
	for id := range c.SelectedIDs {
		if !kept[id] {
			delete(c.SelectedIDs, id)
			changed = true
		}
	}
	if c.Selected() == nil {
		if len(vis) > 0 {
			c.AnchorID = vis[0].ID
			c.SelectedID.Set(vis[0].ID)
		} else {
			c.AnchorID = ""
			c.SelectedID.Set("")
		}
		changed = true
	}
	if changed || len(vis) == 0 {
		c.bump()
	}
}

// clampPage 把当前页夹取到合法范围（筛选后结果变少时回到最后一页）。
func (c *Controller) clampPage() {
	total := c.PageData().Total
	pages := (total + c.pageSize() - 1) / c.pageSize()
	if pages < 1 {
		pages = 1
	}
	p := c.Page.Peek()
	if p < 0 {
		p = 0
	}
	if p >= pages {
		p = pages - 1
	}
	if p != c.Page.Peek() {
		c.Page.Set(p)
	}
}

// allSelectedPinned 供多选详情按钮动态显示「全部固定 / 全部取消固定」。
func (c *Controller) allSelectedPinned() bool {
	items := c.SelectedEntries()
	if len(items) == 0 {
		return false
	}
	for _, e := range items {
		if !e.Pinned {
			return false
		}
	}
	return true
}

// ClearLeft 返回「清空历史」二次确认的剩余秒数。
func (c *Controller) ClearLeft() int {
	if !c.ClearArmed.Peek() || c.clearDeadline.IsZero() {
		return 0
	}
	d := int(time.Until(c.clearDeadline).Seconds()) + 1
	if d < 0 {
		return 0
	}
	return d
}

// Select 单选并重置多选。
func (c *Controller) Select(id string) {
	if cur := c.EditingID.Peek(); cur != "" && cur != id {
		c.EditingID.Set("")
		c.EditFocused = false
	}
	c.SelectedIDs = map[string]bool{}
	c.AnchorID = id
	if c.SelectedID.Peek() != id {
		c.SelectedID.Set(id)
	}
	c.bump()
}

// toggleSelect 用 Ctrl 点击切换一个条目的多选状态。
func (c *Controller) toggleSelect(id string) {
	if c.SelectedIDs == nil {
		c.SelectedIDs = map[string]bool{}
	}
	// 从单选状态 Ctrl 点击时，先把当前选中项纳入集合，再切换目标项，
	// 这样「先点一条，再 Ctrl 点另一条」自然得到两条多选。
	if len(c.SelectedIDs) == 0 {
		if cur := c.SelectedID.Peek(); cur != "" && cur != id {
			c.SelectedIDs[cur] = true
		}
	}
	if c.SelectedIDs[id] {
		delete(c.SelectedIDs, id)
	} else {
		c.SelectedIDs[id] = true
	}
	c.AnchorID = id
	if c.SelectedID.Peek() != id {
		c.SelectedID.Set(id)
	}
	c.bump()
}

// rangeSelect 用 Shift 点击选中锚点到目标之间的连续区间。
func (c *Controller) rangeSelect(id string) {
	vis := c.Visible()
	start, end := -1, -1
	for i, e := range vis {
		if e.ID == c.AnchorID {
			start = i
		}
		if e.ID == id {
			end = i
		}
	}
	if start < 0 || end < 0 {
		c.Select(id)
		return
	}
	if start > end {
		start, end = end, start
	}
	if c.SelectedIDs == nil || len(c.SelectedIDs) == 0 {
		c.SelectedIDs = map[string]bool{}
		c.SelectedIDs[c.AnchorID] = true
	}
	for i := start; i <= end; i++ {
		c.SelectedIDs[vis[i].ID] = true
	}
	c.SelectedID.Set(id)
	c.bump()
}

// PointerSelect 由列表 OnPointer 调用：双击复制、Ctrl 多选、Shift 范围选、普通单选。
func (c *Controller) PointerSelect(id string, clicks int, mods ui.Modifiers) {
	if clicks >= 2 && mods == 0 {
		c.Select(id)
		c.dispatch("copy-selected")
		return
	}
	if clicks >= 2 {
		c.Select(id)
		return
	}
	switch {
	case mods&ui.Shift != 0:
		c.rangeSelect(id)
	case mods&ui.Ctrl != 0:
		c.toggleSelect(id)
	default:
		c.Select(id)
	}
}

func (c *Controller) bump() {
	c.Version.Update(func(v uint64) uint64 { return v + 1 })
}

func (c *Controller) persist() {
	if c.SaveFn != nil {
		c.SaveFn(c.Payload)
	}
	c.rev = store.Revision()
	c.bump()
}

func (c *Controller) notice(text string) { c.Toasts.Push(text) }

// Notice 供 opener 注入的异步副作用回主线程提示使用。
func (c *Controller) Notice(text string) { c.notice(text) }

func (c *Controller) noticeUndo(label string) {
	c.Toasts.Push(label+"成功", toast.WithActions(toast.Action{
		Label: "撤销",
		OnClick: func() error {
			c.dispatch("undo")
			return nil
		},
	}))
}

// Capture 从系统剪贴板读取一次并记录历史，返回是否产生新条目（F5 手动读取用）。
func (c *Controller) Capture() bool {
	if c.Backend == nil {
		return false
	}
	item, err := c.Backend.Snapshot()
	if err != nil {
		return false
	}
	added, e := AppendCaptured(&c.Payload, item, c.DataDir)
	if !added {
		return false
	}
	c.persist()
	c.Select(e.ID)
	return true
}

func (c *Controller) entryFromItem(item ClipboardItem) (*domain.Entry, bool) {
	return EntryFromItem(item, c.Payload.Prefs, c.DataDir)
}

// CopyEntry 把某条历史写回系统剪贴板并累计使用次数。
func (c *Controller) CopyEntry(e *domain.Entry) {
	if e == nil || c.Backend == nil {
		c.notice("没有可复制的条目")
		return
	}
	if err := WriteEntry(c.Backend, c.DataDir, e); err != nil {
		c.notice("复制到剪贴板失败：" + err.Error())
		return
	}
	c.Payload.History.MarkUsed(e.ID)
	c.persist()
	c.notice("已复制到剪贴板：" + e.Preview(24))
}

// StartEdit 进入选中条目的编辑态，文本框填入当前可编辑文本。
func (c *Controller) StartEdit() {
	e := c.Selected()
	if e == nil {
		c.notice("请先选择一条历史")
		return
	}
	if !e.Editable() {
		c.notice("图片内容暂不支持编辑")
		return
	}
	if c.EditingID.Peek() == e.ID {
		return
	}
	c.SelectedIDs = map[string]bool{}
	c.EditingID.Set(e.ID)
	c.EditText.Set(e.EditableText())
	c.EditFocused = true
	c.bump()
}

// CancelEdit 放弃编辑态，保留原内容。
func (c *Controller) CancelEdit() {
	if c.EditingID.Peek() == "" {
		return
	}
	c.EditingID.Set("")
	c.EditFocused = false
	c.bump()
}

// SaveEdit 把编辑框里的内容写回历史条目并持久化。
func (c *Controller) SaveEdit() {
	id := c.EditingID.Peek()
	if id == "" {
		return
	}
	changed, ok := c.Payload.History.EditContent(id, c.EditText.Peek())
	if !ok {
		c.notice("内容不能为空；图片不支持文本编辑")
		return
	}
	c.EditingID.Set("")
	c.EditFocused = false
	if changed {
		c.persist()
		c.notice("已保存修改")
		return
	}
	c.bump()
}

// ToggleSource 在文档渲染预览与源码之间切换。
func (c *Controller) ToggleSource() {
	c.ShowSource.Set(!c.ShowSource.Peek())
	c.bump()
}

// Bitmap 按条目缓存图片预览位图，避免每次重绘都解码 PNG。
func (c *Controller) Bitmap(e *domain.Entry) *ui.Bitmap {
	if e == nil || e.Kind != domain.KindImage {
		return nil
	}
	if b, ok := c.images[e.ID]; ok {
		return b
	}
	path := store.ImagePath(c.DataDir, e.ImageFile)
	if path == "" {
		return nil
	}
	data, err := store.ReadImage(c.DataDir, e.ImageFile)
	if err != nil {
		return nil
	}
	src, err := ui.DecodeImage(data)
	if err != nil {
		return nil
	}
	bmp, ok := src.(*ui.Bitmap)
	if !ok {
		return nil
	}
	c.images[e.ID] = bmp
	return bmp
}

// PruneImages 删除历史不再引用的 PNG 缓存文件。
func PruneImages(dataDir string, h domain.History) {
	store.PruneImages(dataDir, h)
}

// HandleFileDrop 把拖入窗口的文件写成系统文件列表并加入历史。
func (c *Controller) HandleFileDrop(paths []string) {
	if len(paths) == 0 || c.Backend == nil {
		return
	}
	if err := c.Backend.WriteFiles(paths); err != nil {
		c.notice("写入文件列表失败：" + err.Error())
		return
	}
	e, ok := c.entryFromItem(ClipboardItem{Files: paths, Text: joinLines(paths)})
	if ok {
		c.Payload.History.Add(e, c.Payload.Prefs.MaxItems)
		c.persist()
		c.Select(e.ID)
	}
	c.notice("已将 " + itoa(len(paths)) + " 个文件/文件夹放入剪贴板")
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// dispatch 是所有按钮、右键菜单与快捷键的统一动作入口。
func (c *Controller) dispatch(action string) {
	switch action {
	case "edit":
		c.StartEdit()
	case "save-edit":
		c.SaveEdit()
	case "cancel-edit":
		c.CancelEdit()
	case "toggle-source":
		c.ToggleSource()
	case "copy-selected":
		items := c.SelectedEntries()
		if len(items) == 0 {
			c.notice("请先选择一条历史")
			return
		}
		if c.Backend == nil {
			return
		}
		if len(items) == 1 {
			c.CopyEntry(items[0])
			return
		}
		var files []string
		allFiles := true
		texts := make([]string, 0, len(items))
		for _, e := range items {
			c.Payload.History.MarkUsed(e.ID)
			if e.Kind == domain.KindImage {
				allFiles = false
				continue
			}
			if e.Kind == domain.KindFiles && len(e.Files) > 0 {
				files = append(files, e.Files...)
			} else {
				allFiles = false
			}
			texts = append(texts, e.Text)
		}
		var err error
		if allFiles && len(files) > 0 {
			err = c.Backend.WriteFiles(files)
		} else {
			err = c.Backend.WriteText(strings.Join(texts, "\n\n"))
		}
		if err != nil {
			c.notice("复制到剪贴板失败：" + err.Error())
			return
		}
		c.persist()
		c.notice("已复制 " + itoa(len(items)) + " 条到剪贴板")
	case "copy-plain-text":
		e := c.Selected()
		if e == nil || c.Backend == nil {
			c.notice("请先选择一条历史")
			return
		}
		if e.Kind == domain.KindImage {
			c.notice("图片没有纯文本内容")
			return
		}
		text := e.Text
		if e.Kind == domain.KindFiles {
			text = joinLines(e.Files)
		}
		if err := c.Backend.WriteText(text); err != nil {
			c.notice("复制失败：" + err.Error())
			return
		}
		c.Payload.History.MarkUsed(e.ID)
		c.persist()
		c.notice("已按纯文本复制")
	case "pin":
		items := c.SelectedEntries()
		if len(items) == 0 {
			c.notice("请先选择一条历史")
			return
		}
		anyUnpinned := false
		ids := map[string]bool{}
		for _, e := range items {
			ids[e.ID] = true
			if !e.Pinned {
				anyUnpinned = true
			}
		}
		changed := c.Payload.History.SetPin(ids, anyUnpinned)
		if len(changed) == 0 {
			c.notice("所选条目固定状态一致")
			return
		}
		c.persist()
		if anyUnpinned {
			c.notice("已固定 " + itoa(len(changed)) + " 条")
		} else {
			c.notice("已取消固定 " + itoa(len(changed)) + " 条")
		}
	case "delete":
		if c.EditingID.Peek() != "" {
			c.EditingID.Set("")
			c.EditFocused = false
		}
		items := c.SelectedEntries()
		if len(items) == 0 {
			c.notice("请先选择一条历史")
			return
		}
		ids := map[string]bool{}
		for _, e := range items {
			ids[e.ID] = true
		}
		removed := c.Payload.History.RemoveIDs(ids)
		if len(removed) == 0 {
			return
		}
		// 图片文件暂不删除：用户点「撤销」还能恢复预览；下次窗口启动清理孤儿文件。
		c.undo = &undoSnapshot{Label: "删除 " + itoa(len(removed)) + " 条", Entries: removed}
		for _, e := range removed {
			delete(c.images, e.ID)
		}
		c.clearSelection()
		c.persist()
		c.noticeUndo("删除 " + itoa(len(removed)) + " 条")
	case "clear":
		if c.EditingID.Peek() != "" {
			c.EditingID.Set("")
			c.EditFocused = false
		}
		if !c.ClearArmed.Peek() {
			c.armClear()
			return
		}
		c.ClearArmed.Set(false)
		c.clearDeadline = time.Time{}
		if c.clearTimer != nil {
			c.clearTimer.Stop()
			c.clearTimer = nil
		}
		if len(c.Payload.History.Entries) == 0 {
			c.notice("历史已是空的")
			return
		}
		snapshot := append([]*domain.Entry(nil), c.Payload.History.Entries...)
		c.Payload.History.Clear()
		c.undo = &undoSnapshot{Label: "清空历史", Entries: snapshot}
		c.images = map[string]*ui.Bitmap{}
		c.clearSelection()
		c.persist()
		c.noticeUndo("清空历史")
	case "undo":
		if c.undo == nil || len(c.undo.Entries) == 0 {
			c.notice("没有可撤销的操作")
			return
		}
		snap := c.undo
		c.undo = nil
		c.Payload.History.Restore(snap.Entries, c.Payload.Prefs.MaxItems)
		c.persist()
		c.notice("已撤销：" + snap.Label)
	case "save-image":
		e := c.Selected()
		if e == nil || e.Kind != domain.KindImage || c.SaveImageFn == nil {
			return
		}
		path := store.ImagePath(c.DataDir, e.ImageFile)
		if path == "" {
			c.notice("图片缓存不可用")
			return
		}
		png, err := store.ReadImage(c.DataDir, e.ImageFile)
		if err != nil {
			c.notice("读取图片失败：" + err.Error())
			return
		}
		c.SaveImageFn(png, "clipboard-"+e.ID[:8]+".png")
	case "open-item":
		e := c.Selected()
		if e == nil {
			c.notice("请先选择一条历史")
			return
		}
		switch e.Kind {
		case domain.KindLink:
			if c.OpenURLFn != nil {
				c.post(func() { c.OpenURLFn(e.Text) })
			}
		case domain.KindFiles:
			if len(e.Files) > 0 && c.RevealFn != nil {
				path := e.Files[0]
				c.post(func() { c.RevealFn(path) })
			}
		default:
			c.notice("该条目没有可打开的目标")
		}
	case "reveal-file":
		e := c.Selected()
		if e == nil || len(e.Files) == 0 || c.RevealFn == nil {
			return
		}
		path := e.Files[0]
		c.post(func() { c.RevealFn(path) })
	case "search":
		if c.FocusSearchFn != nil {
			c.FocusSearchFn()
		}
	case "capture":
		if c.Capture() {
			c.notice("已读取剪贴板")
		} else {
			c.notice("剪贴板没有新增可记录的内容")
		}
	case "pause":
		v := !c.Paused.Peek()
		c.Paused.Set(v)
		c.Payload.Paused = v
		c.persist()
		if v {
			c.notice("已暂停后台捕获（托盘与快选小窗同步）")
		} else {
			c.notice("已恢复后台捕获")
		}
	case "toggle-top":
		v := !c.TopMost.Peek()
		c.TopMost.Set(v)
		c.Payload.Prefs.AlwaysOnTop = v
		if c.AlwaysOnTopFn != nil {
			c.AlwaysOnTopFn(v)
		}
		c.persist()
		if v {
			c.notice("已开启窗口置顶")
		} else {
			c.notice("已取消窗口置顶")
		}
	case "select-all":
		vis := c.Visible()
		if len(vis) == 0 {
			return
		}
		c.SelectedIDs = map[string]bool{}
		for _, e := range vis {
			c.SelectedIDs[e.ID] = true
		}
		c.AnchorID = vis[0].ID
		c.SelectedID.Set(vis[0].ID)
		c.bump()
	case "select-up":
		c.selectDelta(-1)
	case "select-down":
		c.selectDelta(1)
	case "select-first":
		c.selectAt(0)
	case "select-last":
		c.selectAt(len(c.Visible()) - 1)
	case "prev-page":
		c.SetPage(c.Page.Peek() - 1)
	case "next-page":
		c.SetPage(c.Page.Peek() + 1)
	case "first-page":
		c.SetPage(0)
	case "last-page":
		c.SetPage(c.PageCount() - 1)
	case "page-up":
		c.selectDelta(-10)
	case "page-down":
		c.selectDelta(10)
	case "escape":
		c.ClearArmed.Set(false)
		c.clearDeadline = time.Time{}
		switch {
		case c.Search.Peek() != "":
			c.Search.Set("")
		case len(c.SelectedIDs) > 1:
			c.clearSelection()
		case c.SelectedID.Peek() != "":
			c.clearSelection()
		}
	case "quick-pick":
		if c.QuickPickFn != nil {
			c.QuickPickFn()
		}
	case "close":
		if c.CloseFn != nil {
			c.CloseFn()
		}
	}
}

func (c *Controller) armClear() {
	c.ClearArmed.Set(true)
	c.clearDeadline = time.Now().Add(5 * time.Second)
	c.notice("再点一次「清空历史」确认清空全部记录")
	if c.clearTimer != nil {
		c.clearTimer.Stop()
	}
	c.clearTimer = time.AfterFunc(5*time.Second, func() {
		c.post(func() {
			c.ClearArmed.Set(false)
			c.bump()
		})
	})
}

func (c *Controller) selectAt(idx int) {
	vis := c.Visible()
	if len(vis) == 0 {
		c.clearSelection()
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(vis) {
		idx = len(vis) - 1
	}
	c.Select(vis[idx].ID)
}

func (c *Controller) selectDelta(d int) {
	vis := c.Visible()
	if len(vis) == 0 {
		c.clearSelection()
		return
	}
	idx := -1
	for i, e := range vis {
		if e.ID == c.SelectedID.Peek() {
			idx = i
			break
		}
	}
	if idx < 0 {
		if d > 0 {
			idx = 0
		} else {
			idx = len(vis) - 1
		}
	} else {
		idx += d
		if idx < 0 {
			idx = 0
		}
		if idx >= len(vis) {
			idx = len(vis) - 1
		}
	}
	c.Select(vis[idx].ID)
}

// dispatchFromShortcut 是快捷键入口；搜索框有焦点时不让单键快捷键抢占输入。
func (c *Controller) dispatchFromShortcut(action string) {
	if c.EditFocused {
		return
	}
	if c.EditingID.Peek() != "" {
		if action == "escape" {
			c.CancelEdit()
		}
		return
	}
	if c.SearchFocused {
		if action == "escape" || action == "search" {
			c.dispatch(action)
		}
		return
	}
	c.dispatch(action)
}
