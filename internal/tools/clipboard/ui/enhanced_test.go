package clipboardui

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

func TestPointerSelectDoubleClickAndBatchActions(t *testing.T) {
	c, b := newTestController(t)
	for _, txt := range []string{"one", "two", "three", "four"} {
		b.item = ClipboardItem{Text: txt}
		c.Capture()
	}
	vis := c.Visible()
	if len(vis) != 4 {
		t.Fatalf("visible = %d, want 4", len(vis))
	}
	ids := []string{vis[0].ID, vis[1].ID, vis[2].ID, vis[3].ID}

	// 双击复制单行。
	c.PointerSelect(ids[0], 2, 0)
	if b.lastWrite != "text:four" {
		t.Errorf("double-click copy = %q", b.lastWrite)
	}
	// Ctrl 多选 + Shift 范围选。
	c.PointerSelect(ids[0], 1, 0)
	c.PointerSelect(ids[1], 1, ui.Ctrl)
	if len(c.SelectedEntries()) != 2 {
		t.Fatalf("ctrl select = %d, want 2", len(c.SelectedEntries()))
	}
	c.PointerSelect(ids[3], 1, ui.Shift)
	if len(c.SelectedEntries()) != 4 {
		t.Fatalf("shift range = %d, want 4", len(c.SelectedEntries()))
	}
	// 批量复制：多条文本用空行合并，并累计使用次数。
	b.lastWrite = ""
	c.dispatch("copy-selected")
	if !strings.Contains(b.lastWrite, "text:four") || !strings.Contains(b.lastWrite, "\n\none") {
		t.Errorf("batch copy = %q", b.lastWrite)
	}
	if c.Payload.History.ByID(ids[0]).UseCount != 2 {
		t.Errorf("usage count = %d, want 2 (double-click + batch)", c.Payload.History.ByID(ids[0]).UseCount)
	}
	// 批量固定与批量删除 + 撤销。
	c.dispatch("pin")
	pinned := 0
	for _, e := range c.Payload.History.Entries {
		if e.Pinned {
			pinned++
		}
	}
	if pinned != 4 {
		t.Fatalf("pinned = %d, want 4", pinned)
	}
	c.dispatch("delete")
	if len(c.Payload.History.Entries) != 0 {
		t.Fatal("batch delete failed")
	}
	c.dispatch("undo")
	if len(c.Payload.History.Entries) != 4 {
		t.Fatal("undo should restore all entries")
	}
}

func TestClearConfirmSensitiveAndAlwaysOnTop(t *testing.T) {
	c, b := newTestController(t)
	topOn := false
	c.AlwaysOnTopFn = func(on bool) { topOn = on }
	b.item = ClipboardItem{Text: "secret"}
	c.Capture()
	if len(c.Payload.History.Entries) != 1 {
		t.Fatal("first capture failed")
	}
	// 开启敏感过滤后，含密码/密钥标记的内容不记录。
	c.Payload.Prefs.IgnoreSensitive = true
	b.item = ClipboardItem{Text: "api_key=abcdef123456"}
	if c.Capture() {
		t.Fatal("sensitive text should be ignored")
	}
	b.item = ClipboardItem{Text: "normal text"}
	if !c.Capture() {
		t.Fatal("normal text should still be captured")
	}
	// 置顶开关持久化到偏好。
	c.dispatch("toggle-top")
	if !topOn || !c.TopMost.Peek() || !c.Payload.Prefs.AlwaysOnTop {
		t.Fatal("toggle-top did not apply")
	}
	// 清空需要二次确认，且可撤销。
	c.dispatch("clear")
	if len(c.Payload.History.Entries) != 2 || !c.ClearArmed.Peek() {
		t.Fatal("first clear should only arm")
	}
	c.dispatch("clear")
	if len(c.Payload.History.Entries) != 0 {
		t.Fatal("second clear should empty history")
	}
	c.dispatch("undo")
	if len(c.Payload.History.Entries) != 2 {
		t.Fatal("undo after clear should restore")
	}
}

func TestTimeRangeSortAndPinnedFilter(t *testing.T) {
	c, _ := newTestController(t)
	h := &c.Payload.History
	now := time.Now()
	h.Add(&domain.Entry{Kind: domain.KindText, Text: "old", At: now.Add(-10 * 24 * time.Hour), UseCount: 99}, 100)
	h.Add(&domain.Entry{Kind: domain.KindText, Text: "recent", At: now, UseCount: 1}, 100)
	h.Add(&domain.Entry{Kind: domain.KindText, Text: "fav", At: now.Add(-time.Hour), UseCount: 5, Pinned: true}, 100)

	c.Filter.Set(5) // 只看固定
	if got := c.Visible(); len(got) != 1 || got[0].Text != "fav" {
		t.Fatalf("pinned filter = %v", got)
	}
	c.Filter.Set(0)
	c.TimeRange.Set(domain.TimeToday)
	if got := c.Visible(); len(got) != 2 {
		t.Fatalf("today filter = %v", got)
	}
	c.TimeRange.Set(domain.TimeWeek)
	if got := c.Visible(); len(got) != 2 {
		t.Fatalf("week filter = %v", got)
	}
	c.TimeRange.Set(domain.TimeAll)
	c.SortMode.Set(domain.SortFrequent)
	got := c.Visible()
	if len(got) != 3 || got[0].Text != "fav" || got[1].Text != "old" {
		t.Fatalf("frequent sort = %v", got)
	}
}

func TestFileDropAndContextMenuInventory(t *testing.T) {
	c, b := newTestController(t)
	c.RevealFn = func(string) {}
	c.OpenURLFn = func(string) {}
	c.SaveImageFn = func([]byte, string) {}
	c.Search.Set("")
	for _, txt := range []string{"https://example.com/a", "first", "second"} {
		b.item = ClipboardItem{Text: txt}
		c.Capture()
	}
	// 拖入文件写回剪贴板并记入历史（含 FileList 后端）、无窗口测试无原生剪贴板。
	c.HandleFileDrop([]string{`D:\a.txt`})
	if len(c.Payload.History.Entries) != 4 {
		t.Fatal("file drop should append entry")
	}
	c.Select("")
	c.Select(c.Visible()[0].ID)
	c.dispatch("open-item") // 链接打开钩子不报错

	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	for _, want := range []string{"筛选：固定", "时间：全部", "排序：时间优先", "窗口置顶开关", "清空历史"} {
		if !tt.HasText(want) {
			t.Errorf("toolbar missing %q: %v", want, tt.Texts())
		}
	}
	if err := tt.RightClick("first"); err != nil {
		t.Fatalf("right click row: %v", err)
	}
	menu := tt.Menu()
	joined := strings.Join(menu, "|")
	for _, want := range []string{"复制回剪贴板", "以纯文本复制", "固定此条", "删除此条"} {
		if !strings.Contains(joined, want) {
			t.Errorf("item context menu missing %q: %v", want, menu)
		}
	}
	tt.CloseMenu()
}

func TestFilterSwitchSyncsSelectionAndClearCountdown(t *testing.T) {
	c, b := newTestController(t)
	for _, txt := range []string{"https://example.com/a", "plain note"} {
		b.item = ClipboardItem{Text: txt}
		c.Capture()
	}
	// 默认选中最新文本；点击「筛选：链接」后按钮状态与详情应同步切换。
	vis := c.Visible()
	c.Select(vis[0].ID)
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	if err := tt.Click("筛选：链接"); err != nil {
		t.Fatalf("click link filter: %v", err)
	}
	if c.Filter.Peek() != 2 {
		t.Fatalf("filter = %d, want 2", c.Filter.Peek())
	}
	if got := c.Selected(); got == nil || got.Kind != domain.KindLink {
		t.Fatalf("filter switch should select visible entry: %v", got)
	}
	// 无匹配结果时清空选中，详情不留旧内容。
	c.Search.Set("not-exists")
	c.syncSelectionToVisible()
	if c.Selected() != nil || c.SelectedID.Peek() != "" {
		t.Fatal("empty filter should clear selection")
	}
	c.Search.Set("")
	c.syncSelectionToVisible()

	// 多选固定状态变化驱动「全部固定」文案。
	c.dispatch("select-all")
	if c.allSelectedPinned() {
		t.Fatal("none pinned yet")
	}
	c.dispatch("pin")
	if !c.allSelectedPinned() {
		t.Fatal("all pinned should be detected")
	}

	// 清空二次确认带倒计时，Esc 立即解除。
	c.dispatch("clear")
	if c.ClearLeft() <= 0 || !c.ClearArmed.Peek() {
		t.Fatal("clear should arm with countdown")
	}
	tt.Frame()
	if !tt.HasText("确认清空") {
		t.Errorf("countdown button text missing: %v", tt.Texts())
	}
	c.dispatch("escape")
	if c.ClearArmed.Peek() || c.ClearLeft() != 0 {
		t.Fatal("escape should disarm clear confirmation")
	}
}

func TestStorePrefsRoundTripNewFields(t *testing.T) {
	cfg := core.DefaultConfig()
	p := store.Load(cfg)
	p.Prefs.AlwaysOnTop = true
	p.Prefs.IgnoreSensitive = true
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "hello", UseCount: 3, At: time.Now()}, p.Prefs.MaxItems)
	if err := store.Save(&cfg, p); err != nil {
		t.Fatal(err)
	}
	back := store.Load(cfg)
	if !back.Prefs.AlwaysOnTop || !back.Prefs.IgnoreSensitive ||
		len(back.History.Entries) != 1 || back.History.Entries[0].UseCount != 3 {
		t.Fatalf("round trip = %+v", back)
	}
}

// sampleButtonBG 取按钮左内缘的背景像素，避开中间文字，用来验证选中态是否真正重绘。
func sampleButtonBG(img *image.RGBA, r ui.Rect) color.RGBA {
	return img.RGBAAt(int(r.X+3), int(r.Y+r.H/2))
}

func TestFilterButtonBackgroundFollowsClicks(t *testing.T) {
	c, b := newTestController(t)
	b.item = ClipboardItem{Text: "https://example.com/a"}
	c.Capture()
	b.item = ClipboardItem{Text: "plain text"}
	c.Capture()

	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	rects := map[string]ui.Rect{}
	for _, name := range []string{"筛选：全部", "筛选：文本", "筛选：链接"} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("filter button not found: %s", name)
		}
		rects[name] = r
	}
	bg := func(name string) color.RGBA { return sampleButtonBG(tt.Image(), rects[name]) }
	// 蓝色强调底与中性灰底的显著区别：B 通道明显高于 R；颜色动效需推进时间到稳态。
	isAccent := func(c color.RGBA) bool { return int(c.B)-int(c.R) > 40 }
	tt.Advance(time.Second)
	if !isAccent(bg("筛选：全部")) || isAccent(bg("筛选：文本")) || isAccent(bg("筛选：链接")) {
		t.Fatalf("initial selection wrong: all=%v text=%v link=%v",
			bg("筛选：全部"), bg("筛选：文本"), bg("筛选：链接"))
	}
	// 依次点击「文本」「链接」「全部」，每次都应有且仅有对应按钮是强调色。
	for _, name := range []string{"筛选：文本", "筛选：链接", "筛选：全部"} {
		if err := tt.Click(name); err != nil {
			t.Fatalf("click %s: %v", name, err)
		}
		tt.Advance(time.Second)
		for _, other := range []string{"筛选：全部", "筛选：文本", "筛选：链接"} {
			got := bg(other)
			if isAccent(got) != (other == name) {
				t.Errorf("after click %s: %s bg = %v (accent=%v)", name, other, got, isAccent(got))
			}
		}
	}
}

func TestToggleButtonsShowActiveBackground(t *testing.T) {
	c, _ := newTestController(t)
	c.Payload.History.Add(&domain.Entry{Kind: domain.KindText, Text: "hello", At: time.Now()}, 100)
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	tt.Advance(time.Second)
	dist := func(a, b color.RGBA) int {
		d := 0
		for _, v := range []int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
			if v < 0 {
				v = -v
			}
			d += v
		}
		return d
	}
	for _, label := range []string{"时间范围", "排序模式", "窗口置顶开关", "暂停或恢复自动捕获", "清空历史"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("button not found: %s", label)
		}
		before := sampleButtonBG(tt.Image(), r)
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
		tt.Advance(time.Second)
		after := sampleButtonBG(tt.Image(), r)
		if dist(before, after) < 12 {
			t.Errorf("%s background did not change on click: %v -> %v", label, before, after)
		}
	}
}
