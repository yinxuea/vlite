package clipboardui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/storage"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

func TestPaginationInMemoryMode(t *testing.T) {
	c, b := newTestController(t)
	c.PageSize = 2
	for i := 0; i < 5; i++ {
		b.item = ClipboardItem{Text: fmt.Sprintf("entry-%d", i)}
		c.Capture()
	}
	if got := c.TotalCount(); got != 5 {
		t.Fatalf("total = %d, want 5", got)
	}
	if got := c.PageCount(); got != 3 {
		t.Fatalf("page count = %d, want 3", got)
	}
	if vis := c.Visible(); len(vis) != 2 {
		t.Fatalf("page 0 len = %d, want 2", len(vis))
	}
	c.dispatch("next-page")
	if c.Page.Peek() != 1 {
		t.Fatalf("page = %d, want 1", c.Page.Peek())
	}
	if vis := c.Visible(); len(vis) != 2 {
		t.Fatalf("page 1 len = %d", len(vis))
	}
	c.dispatch("last-page")
	if c.Page.Peek() != 2 || len(c.Visible()) != 1 {
		t.Fatalf("last page = %d len=%d", c.Page.Peek(), len(c.Visible()))
	}
	c.dispatch("prev-page")
	if c.Page.Peek() != 1 {
		t.Fatalf("prev page = %d", c.Page.Peek())
	}
	c.dispatch("first-page")
	if c.Page.Peek() != 0 {
		t.Fatalf("first page = %d", c.Page.Peek())
	}
	// 切到搜索后页码重置，结果总数随筛选变化。
	c.Search.Set("entry-3")
	c.Page.Set(0)
	c.syncSelectionToVisible()
	if c.TotalCount() != 1 || c.PageCount() != 1 {
		t.Fatalf("search total=%d pages=%d", c.TotalCount(), c.PageCount())
	}
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	c.Search.Set("")
	c.syncSelectionToVisible()
	tt.Frame()
	if !tt.HasText("第 1/3 页") {
		t.Fatalf("status bar missing pagination: %v", tt.Texts())
	}
}

func TestSQLiteBackedControllerQueryAndPagination(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	storage.SetDefault(st)
	t.Cleanup(func() {
		storage.SetDefault(nil)
		_ = st.Close()
	})
	cfg := core.DefaultConfig()
	b := &fakeBackend{}
	c := NewController(store.Payload{Prefs: domain.DefaultPrefs()}, domain.NewKeyMap(nil), b, dir)
	c.Post = func(fn func()) { fn() }
	c.PageSize = 2
	c.LoadFn = func() store.Payload { return store.Load(cfg, dir) }
	c.SaveFn = func(p store.Payload) {
		cp := cfg
		if err := store.Save(&cp, p, dir); err != nil {
			t.Fatal(err)
		}
		cfg = cp
	}
	for i := 0; i < 5; i++ {
		b.item = ClipboardItem{Text: fmt.Sprintf("sqlite-entry-%d", i)}
		c.Capture()
	}
	b.item = ClipboardItem{Text: "sqlite full text needle-alpha"}
	c.Capture()
	if got := c.TotalCount(); got != 6 {
		t.Fatalf("sqlite total = %d, want 6", got)
	}
	if got := c.PageCount(); got != 3 {
		t.Fatalf("sqlite pages = %d, want 3", got)
	}
	c.SetPage(2)
	if vis := c.Visible(); len(vis) != 2 {
		t.Fatalf("sqlite last page len = %d", len(vis))
	}
	c.SetPage(0)
	if vis := c.Visible(); len(vis) != 2 || !strings.HasPrefix(vis[0].Text, "sqlite") {
		t.Fatalf("sqlite page 0 = %+v", vis)
	}
	// 全文搜索走 SQLite 存储。
	c.Search.Set("needle-alpha")
	c.Page.Set(0)
	c.syncSelectionToVisible()
	vis := c.Visible()
	if len(vis) != 1 || !strings.Contains(vis[0].Text, "needle-alpha") {
		t.Fatalf("sqlite search = %+v", vis)
	}
	if got := c.TotalCount(); got != 1 {
		t.Fatalf("sqlite search total = %d", got)
	}
}
