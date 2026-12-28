package clipboardui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

type fakeBackend struct {
	item      ClipboardItem
	watchFn   func()
	offCalled bool
	lastWrite string
}

func (f *fakeBackend) Snapshot() (ClipboardItem, error) { return f.item, nil }
func (f *fakeBackend) WriteText(s string) error {
	f.lastWrite = "text:" + s
	return nil
}
func (f *fakeBackend) WriteFiles(files []string) error {
	f.lastWrite = "files:" + strings.Join(files, "|")
	return nil
}
func (f *fakeBackend) WritePNG(png []byte) error {
	f.lastWrite = "png:" + string(rune(len(png)%1000))
	return nil
}
func (f *fakeBackend) Watch(fn func()) (func(), error) {
	f.watchFn = fn
	return func() { f.offCalled = true }, nil
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestController(t *testing.T) (*Controller, *fakeBackend) {
	t.Helper()
	b := &fakeBackend{}
	c := NewController(store.Payload{Prefs: domain.DefaultPrefs()}, domain.NewKeyMap(nil), b, t.TempDir())
	c.Post = func(fn func()) { fn() }
	return c, b
}

func TestCaptureKindsDedupeAndCopyBack(t *testing.T) {
	c, b := newTestController(t)

	b.item = ClipboardItem{Text: "hello clipboard"}
	if !c.Capture() || len(c.Payload.History.Entries) != 1 {
		t.Fatal("text capture failed")
	}
	e := c.Payload.History.Entries[0]
	if e.Kind != domain.KindText || e.Text != "hello clipboard" {
		t.Fatalf("text entry = %+v", e)
	}
	if c.Capture() {
		t.Fatal("duplicate text should not add")
	}
	c.CopyEntry(e)
	if b.lastWrite != "text:hello clipboard" {
		t.Errorf("copy text = %q", b.lastWrite)
	}

	b.item = ClipboardItem{Text: "https://example.com/path"}
	if !c.Capture() || c.Payload.History.Entries[0].Kind != domain.KindLink {
		t.Fatal("link capture failed")
	}

	files := []string{`D:\docs\a.txt`, `D:\docs\b.txt`}
	b.item = ClipboardItem{Files: files, Text: strings.Join(files, "\n")}
	if !c.Capture() {
		t.Fatal("files capture failed")
	}
	fe := c.Payload.History.Entries[0]
	if fe.Kind != domain.KindFiles || len(fe.Files) != 2 {
		t.Fatalf("files entry = %+v", fe)
	}
	c.CopyEntry(fe)
	if !strings.HasPrefix(b.lastWrite, "files:") {
		t.Errorf("copy files = %q", b.lastWrite)
	}

	pngData := testPNG(t)
	b.item = ClipboardItem{PNG: pngData}
	if !c.Capture() {
		t.Fatal("png capture failed")
	}
	ie := c.Payload.History.Entries[0]
	if ie.Kind != domain.KindImage || ie.ImageW != 4 || ie.ImageH != 3 {
		t.Fatalf("image entry = %+v", ie)
	}
	if c.Bitmap(ie) == nil {
		t.Fatal("image preview bitmap should decode")
	}
	c.CopyEntry(ie)
	if !strings.HasPrefix(b.lastWrite, "png:") {
		t.Errorf("copy png = %q", b.lastWrite)
	}
	if len(c.Payload.History.Entries) != 4 {
		t.Fatalf("history len = %d, want 4", len(c.Payload.History.Entries))
	}
	for _, entry := range c.Payload.History.Entries {
		if entry.Kind == domain.KindImage {
			path := store.ImagePath(c.DataDir, entry.ImageFile)
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("image file missing: %v", err)
			}
		}
	}
}

func TestWatchPauseAndHistoryActions(t *testing.T) {
	c, b := newTestController(t)
	c.Start()
	defer c.Dispose()
	// 窗口不再自己注册系统剪贴板监听：由进程级 Daemon 统一捕获并落盘。
	if b.watchFn != nil {
		t.Fatal("window controller must not register its own clipboard watch")
	}
	b.item = ClipboardItem{Text: "auto"}
	if !c.Capture() || len(c.Payload.History.Entries) != 1 {
		t.Fatal("manual capture failed")
	}
	c.dispatch("pause")
	if !c.Paused.Peek() || !c.Payload.Paused {
		t.Fatal("pause should toggle and persist for the background daemon")
	}
	c.dispatch("pause")
	if c.Paused.Peek() || c.Payload.Paused {
		t.Fatal("resume should clear persisted pause")
	}
	// 固定 / 选择 / 搜索 / 删除 / 清空。
	b.item = ClipboardItem{Text: "second"}
	c.Capture()
	c.Select("")
	c.dispatch("select-down")
	if c.Selected() == nil {
		t.Fatal("select-down should pick first item")
	}
	c.dispatch("pin")
	if !c.Selected().Pinned {
		t.Fatal("pin failed")
	}
	c.Search.Set("second")
	if got := c.Visible(); len(got) != 1 || got[0].Text != "second" {
		t.Fatalf("filter = %v", got)
	}
	c.Select(c.Visible()[0].ID)
	c.dispatch("delete")
	if len(c.Payload.History.Entries) != 1 {
		t.Fatal("delete failed")
	}
	c.Search.Set("")
	c.dispatch("clear") // 首次仅进入确认态
	if len(c.Payload.History.Entries) != 1 {
		t.Fatal("clear should require confirmation")
	}
	c.dispatch("clear")
	if len(c.Payload.History.Entries) != 0 {
		t.Fatal("clear failed")
	}
	if b.offCalled {
		t.Fatal("watch should still be active")
	}
}

func TestPruneImagesAndSyncRevision(t *testing.T) {
	c, b := newTestController(t)
	b.item = ClipboardItem{PNG: testPNG(t)}
	c.Capture()
	e := c.Payload.History.Entries[0]
	path := store.ImagePath(c.DataDir, e.ImageFile)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	c.Payload.History.Clear()
	PruneImages(c.DataDir, c.Payload.History)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("orphan image should be pruned")
	}

	// 设置页保存后，打开中的窗口应通过 Revision 同步新历史。
	cfg := core.DefaultConfig()
	c.LoadFn = func() store.Payload { return store.Load(cfg) }
	c.syncRevision() // 版本未变，不重载
	if len(c.Payload.History.Entries) != 0 {
		t.Fatal("should not reload without revision change")
	}
	// 模拟设置页写入配置。
	p := store.Load(cfg)
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "from settings", At: time.Now()}, p.Prefs.MaxItems)
	_ = store.Save(&cfg, p)
	c.syncRevision()
	if len(c.Payload.History.Entries) != 1 || c.Payload.History.Entries[0].Text != "from settings" {
		t.Fatalf("syncRevision did not reload: %v", c.Payload.History.Entries)
	}
}

func TestClipboardInteractionInventory(t *testing.T) {
	// 权威快捷键表逐项检查：键位可解析、dispatch 有实现分支。
	for _, def := range domain.SHORTCUTS {
		for _, chord := range domain.SplitKeys(def.Keys) {
			if _, _, ok := chordToKeys(chord); !ok {
				t.Errorf("快捷键 %s (%s) 没有 MyGo 映射", chord, def.Action)
			}
		}
	}
	src, err := os.ReadFile("controller.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range domain.SHORTCUTS {
		if !strings.Contains(string(src), `"`+def.Action+`"`) {
			t.Errorf("动作 %q 缺少 dispatch 分支", def.Action)
		}
	}
	if len(filterLabels()) != 6 {
		t.Fatal("filter labels mismatch")
	}

	c, b := newTestController(t)
	c.Payload.History.Add(&domain.Entry{Kind: domain.KindText, Text: "alpha", At: time.Now()}, 100)
	c.Payload.History.Add(&domain.Entry{Kind: domain.KindText, Text: "beta", At: time.Now().Add(time.Second)}, 100)
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	if !tt.HasText("alpha") || !tt.HasText("beta") || !tt.HasText("共 2 条") {
		t.Fatalf("view missing history: %v", tt.Texts())
	}
	// 键盘路径：F5 读取、上下选择、P 固定、Ctrl+F 搜索、Esc 清空搜索、Ctrl+C 复制。
	b.item = ClipboardItem{Text: "from clipboard"}
	tt.Key(0, ui.KeyF5)
	if len(c.Payload.History.Entries) != 3 || b.lastWrite != "" {
		t.Fatal("F5 应读取剪贴板")
	}
	tt.Key(ui.Ctrl, ui.KeyC)
	if b.lastWrite != "text:from clipboard" {
		t.Errorf("Ctrl+C 复制 = %q", b.lastWrite)
	}
	tt.Key(0, ui.KeyP)
	if !c.Payload.History.Entries[0].Pinned {
		t.Error("P 应固定选中项")
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDelete)
	if len(c.Payload.History.Entries) != 2 {
		t.Error("Del 应删除选中项")
	}
	tt.Key(0, ui.KeyEscape)
	c.Search.Set("alpha")
	tt.Frame()
	if !tt.HasText("alpha") || tt.HasText("beta") {
		t.Fatalf("搜索过滤失败: %v", tt.Texts())
	}
}
