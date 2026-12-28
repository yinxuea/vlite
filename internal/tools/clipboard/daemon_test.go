package clipboard

import (
	"strings"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	clipboardui "github.com/yinxuea/vlite-go/internal/tools/clipboard/ui"
)

type daemonFakeBackend struct {
	item    clipboardui.ClipboardItem
	watchFn func()
	off     bool
}

func (f *daemonFakeBackend) Snapshot() (clipboardui.ClipboardItem, error) { return f.item, nil }
func (f *daemonFakeBackend) WriteText(string) error                       { return nil }
func (f *daemonFakeBackend) WriteFiles([]string) error                    { return nil }
func (f *daemonFakeBackend) WritePNG([]byte) error                        { return nil }
func (f *daemonFakeBackend) Watch(fn func()) (func(), error) {
	f.watchFn = fn
	return func() { f.off = true }, nil
}

func TestDaemonCapturesWithoutWindowAndSyncsConfig(t *testing.T) {
	cfg := core.DefaultConfig()
	backend := &daemonFakeBackend{}
	dir := t.TempDir()
	load := func() store.Payload { return store.Load(cfg, dir) }
	save := func(p store.Payload) {
		if err := store.Save(&cfg, p, dir); err != nil {
			t.Fatal(err)
		}
	}
	d := StartDaemon(backend, dir, load, save)
	defer d.Stop()
	if backend.watchFn == nil {
		t.Fatal("daemon should register clipboard watch")
	}

	// 无窗口时触发系统剪贴板变化，应自动落盘。
	backend.item = clipboardui.ClipboardItem{Text: "copied with no window"}
	backend.watchFn()
	if got := load().History.Entries; len(got) != 1 || got[0].Text != "copied with no window" {
		t.Fatalf("background capture failed: %+v", got)
	}
	// 重复内容不新增。
	backend.watchFn()
	if len(load().History.Entries) != 1 {
		t.Fatal("duplicate should not be recorded")
	}

	// 托盘暂停应持久化并阻止后续捕获。
	d.SetPaused(true)
	if !d.Paused() || !load().Paused {
		t.Fatal("pause not persisted")
	}
	backend.item = clipboardui.ClipboardItem{Text: "while paused"}
	backend.watchFn()
	if len(load().History.Entries) != 1 {
		t.Fatal("paused daemon should not capture")
	}
	d.SetPaused(false)
	backend.watchFn()
	if len(load().History.Entries) != 2 {
		t.Fatal("resumed daemon should capture")
	}

	// 设置页关闭自动记录后，daemon 通过 Revision 感知并停捕。
	p := load()
	p.Prefs.AutoCapture = false
	save(p)
	backend.item = clipboardui.ClipboardItem{Text: "auto capture off"}
	backend.watchFn()
	if len(load().History.Entries) != 2 {
		t.Fatal("daemon ignored AutoCapture=false")
	}

	// 设置页清空历史后，daemon 不得用旧的内存状态覆盖回来。
	p = load()
	p.Prefs.AutoCapture = true
	p.History.Clear()
	save(p)
	backend.item = clipboardui.ClipboardItem{Text: "after clear"}
	backend.watchFn()
	entries := load().History.Entries
	if len(entries) != 1 || entries[0].Text != "after clear" {
		t.Fatalf("daemon overwrote cleared history: %+v", entries)
	}
}

func TestDaemonRespectsSensitiveAndStoresImages(t *testing.T) {
	cfg := core.DefaultConfig()
	dir := t.TempDir()
	p := store.Load(cfg, dir)
	p.Prefs.IgnoreSensitive = true
	if err := store.Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	backend := &daemonFakeBackend{}
	load := func() store.Payload { return store.Load(cfg, dir) }
	save := func(v store.Payload) { _ = store.Save(&cfg, v, dir) }
	d := StartDaemon(backend, dir, load, save)
	defer d.Stop()

	backend.item = clipboardui.ClipboardItem{Text: "api_key=abcdef123456"}
	backend.watchFn()
	if len(load().History.Entries) != 0 {
		t.Fatal("sensitive text should be ignored by daemon")
	}
	backend.item = clipboardui.ClipboardItem{Text: strings.Repeat("x", 300)}
	backend.watchFn()
	got := load().History.Entries
	if len(got) != 1 || got[0].Kind != domain.KindText {
		t.Fatalf("normal text capture failed: %+v", got)
	}
}
