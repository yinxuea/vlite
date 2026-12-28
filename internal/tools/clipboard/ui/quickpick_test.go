package clipboardui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

func newQuickPickTest(t *testing.T) (*QuickPickController, *fakeBackend) {
	t.Helper()
	b := &fakeBackend{}
	p := store.Payload{Prefs: domain.DefaultPrefs()}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "alpha", At: time.Now()}, 100)
	p.History.Add(&domain.Entry{Kind: domain.KindLink, Text: "https://example.com", At: time.Now().Add(time.Second)}, 100)
	q := NewQuickPickController(p, b, t.TempDir())
	return q, b
}

func TestQuickPickPickClosesAndAutoPaste(t *testing.T) {
	q, b := newQuickPickTest(t)
	closed := 0
	pasted := 0
	q.CloseFn = func() { closed++ }
	q.PasteFn = func() { pasted++ }
	q.AutoPaste = true
	vis := q.Visible()
	if len(vis) != 2 || vis[0].Text != "https://example.com" {
		t.Fatalf("visible = %v", vis)
	}
	q.Pick(vis[0])
	if b.lastWrite != "text:https://example.com" || closed != 1 {
		t.Fatalf("pick: write=%q closed=%d", b.lastWrite, closed)
	}
	if q.Payload.History.ByID(vis[0].ID).UseCount != 1 {
		t.Fatal("pick should count usage")
	}
	// 自动粘贴在 120ms 后触发；此处只验证不提前触发以免测试依赖时钟。
	if pasted != 0 {
		t.Fatal("auto paste should be deferred until dialog closes")
	}
	q.Dispose()
}

func TestQuickPickViewKeyboardAndContextMenu(t *testing.T) {
	q, b := newQuickPickTest(t)
	closed := 0
	q.CloseFn = func() { closed++ }
	q.OpenFullFn = func() {}
	b.lastWrite = ""
	tt := ui.NewTester(q.View(), 420, 440)
	tt.Frame()
	if !tt.HasText("alpha") || !tt.HasText("全部历史") {
		t.Fatalf("quick pick view missing texts: %v", tt.Texts())
	}
	// 回车复制第一条并关闭。
	tt.Key(0, ui.KeyEnter)
	if b.lastWrite != "text:https://example.com" || closed != 1 {
		t.Fatalf("Enter should copy first: write=%q closed=%d", b.lastWrite, closed)
	}
	// Esc 关闭。
	tt.Key(0, ui.KeyEscape)
	if closed != 2 {
		t.Fatal("Esc should close quick pick")
	}
	// 条目右键菜单。
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatalf("right click: %v", err)
	}
	menu := strings.Join(tt.Menu(), "|")
	for _, want := range []string{"复制并关闭", "固定此条", "打开完整历史"} {
		if !strings.Contains(menu, want) {
			t.Errorf("quick pick menu missing %q: %s", want, menu)
		}
	}
	tt.CloseMenu()
}

func TestQuickPickArrowHighlightAndSearchReset(t *testing.T) {
	q, b := newQuickPickTest(t)
	closed := 0
	q.CloseFn = func() { closed++ }
	tt := ui.NewTester(q.View(), 420, 440)
	tt.Frame()
	if got := q.ActiveEntry(); got == nil || got.Text != "https://example.com" {
		t.Fatalf("default active = %v", got)
	}
	tt.Key(0, ui.KeyDown)
	if got := q.ActiveEntry(); got == nil || got.Text != "alpha" {
		t.Fatalf("down should highlight second: %v", got)
	}
	tt.Key(0, ui.KeyUp)
	if got := q.ActiveEntry(); got == nil || got.Text != "https://example.com" {
		t.Fatalf("up should highlight first: %v", got)
	}
	// 搜索后高亮回落到第一条匹配项，回车复制匹配项而非旧高亮。
	q.Search.Set("alpha")
	q.ActiveID = ""
	q.bump()
	tt.Frame()
	if got := q.ActiveEntry(); got == nil || got.Text != "alpha" {
		t.Fatalf("search should reset active: %v", got)
	}
	b.lastWrite = ""
	tt.Key(0, ui.KeyEnter)
	if b.lastWrite != "text:alpha" || closed != 1 {
		t.Fatalf("Enter should copy highlighted: write=%q closed=%d", b.lastWrite, closed)
	}
}

func TestQuickPickSyncRevisionAndFileDrop(t *testing.T) {
	q, _ := newQuickPickTest(t)
	cfg := core.DefaultConfig()
	q.LoadFn = func() store.Payload { return store.Load(cfg) }
	q.syncRevision()
	if len(q.Visible()) != 2 {
		t.Fatal("no revision change should not reload")
	}
	p := store.Load(cfg)
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "from settings", At: time.Now()}, p.Prefs.MaxItems)
	_ = store.Save(&cfg, p)
	q.syncRevision()
	if len(q.Visible()) != 1 || q.Visible()[0].Text != "from settings" {
		t.Fatalf("syncRevision = %v", q.Visible())
	}
	closed := 0
	q.CloseFn = func() { closed++ }
	q.HandleFileDrop([]string{`D:\a.png`})
	if closed != 1 || len(q.Payload.History.Entries) != 2 {
		t.Fatal("file drop should append and close quick pick")
	}
	if q.Payload.History.Entries[0].Kind != domain.KindFiles {
		t.Fatal("dropped file entry should be files kind")
	}
	q.Dispose()
}

func TestQuickPickStickButtonAndCopyWithoutClose(t *testing.T) {
	q, b := newQuickPickTest(t)
	closed := 0
	q.CloseFn = func() { closed++ }
	tt := ui.NewTester(q.View(), 420, 440)
	tt.Frame()
	tt.Advance(time.Second)
	r, ok := tt.Find("钉住快选小窗")
	if !ok {
		t.Fatal("stick button not found")
	}
	idle := sampleButtonBG(tt.Image(), r)
	if err := tt.Click("钉住快选小窗"); err != nil {
		t.Fatalf("click stick: %v", err)
	}
	tt.Advance(time.Second)
	if !q.Stick.Peek() || !tt.HasText("已钉住") {
		t.Fatalf("stick toggle failed: stick=%v texts=%v", q.Stick.Peek(), tt.Texts())
	}
	accent := sampleButtonBG(tt.Image(), r)
	if int(accent.B)-int(accent.R) < 10 || int(idle.B)-int(idle.R) >= 10 {
		t.Errorf("stick button background did not activate: idle=%v accent=%v", idle, accent)
	}
	// 钉住后焦点回到搜索框，Enter 可继续复制且小窗不关闭。
	b.lastWrite = ""
	tt.Key(0, ui.KeyEnter)
	if b.lastWrite != "text:https://example.com" || closed != 0 {
		t.Fatalf("sticked pick should not close: write=%q closed=%d", b.lastWrite, closed)
	}
	// 取消钉住后恢复复制即关闭。
	if err := tt.Click("钉住快选小窗"); err != nil {
		t.Fatalf("unclick stick: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	if closed != 1 {
		t.Fatalf("unsticked pick should close: closed=%d", closed)
	}
}
