package ui

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 播放列表右边缘拖拽：夹在最小/最大宽度之间，松手才落盘偏好。
func TestPlaylistWidthDragAndPersist(t *testing.T) {
	c := newViewTestController()
	c.prefs = domain.DefaultPrefs()
	var saved int
	c.savePrefs = func(p domain.VideoPrefs) { saved = p.PlaylistWidth }
	c.playlistWidth.Set(domain.PlaylistWidthDefault)

	c.onPlaylistSplitterPointer(ui.PointerEvent{
		Kind: ui.PointerPress, Button: 0, Window: ui.Point{X: domain.PlaylistWidthDefault},
	})
	if !c.playlistDrag.Get() {
		t.Fatal("press should start splitter drag")
	}
	c.onPlaylistSplitterPointer(ui.PointerEvent{
		Kind: ui.PointerMove, Window: ui.Point{X: 9999},
	})
	if got := c.playlistWidth.Get(); got != domain.PlaylistWidthMax {
		t.Errorf("drag right = %d, want %d", got, domain.PlaylistWidthMax)
	}
	c.onPlaylistSplitterPointer(ui.PointerEvent{
		Kind: ui.PointerMove, Window: ui.Point{X: -100},
	})
	if got := c.playlistWidth.Get(); got != domain.PlaylistWidthMin {
		t.Errorf("drag left = %d, want %d", got, domain.PlaylistWidthMin)
	}
	if saved != 0 {
		t.Errorf("width should not be saved during drag, got %d", saved)
	}
	c.onPlaylistSplitterPointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0})
	if c.playlistDrag.Get() {
		t.Error("release should end splitter drag")
	}
	if saved != domain.PlaylistWidthMin || c.prefs.PlaylistWidth != domain.PlaylistWidthMin {
		t.Errorf("final width = saved:%d prefs:%d, want %d", saved, c.prefs.PlaylistWidth, domain.PlaylistWidthMin)
	}
	if !strings.Contains(c.osd.Get(), "播放列表宽度") {
		t.Errorf("osd = %q, want width notice", c.osd.Get())
	}
}

func TestPlaylistWidthFromPointer(t *testing.T) {
	if got := playlistWidthFromPointer(300, -20); got != 280 {
		t.Errorf("width = %d, want 280", got)
	}
	if got := playlistWidthFromPointer(-1000, 0); got != domain.PlaylistWidthMin {
		t.Errorf("width = %d, want min", got)
	}
	if got := playlistWidthFromPointer(1000, 0); got != domain.PlaylistWidthMax {
		t.Errorf("width = %d, want max", got)
	}
}

// 播放列表展开/收起走宽度动画而不是瞬间卸载。
func TestPlaylistClipWidthAnimation(t *testing.T) {
	c := newViewTestController()
	c.playlistOn.Set(true)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if r, ok := tt.Find("播放列表侧栏"); !ok || r.W != domain.PlaylistWidthDefault {
		t.Fatalf("expanded clip = %+v (%v), want width %d", r, ok, domain.PlaylistWidthDefault)
	}
	c.playlistOn.Set(false)
	tt.Advance(60 * time.Millisecond)
	mid, _ := tt.Find("播放列表侧栏")
	tt.Advance(250 * time.Millisecond)
	end, ok := tt.Find("播放列表侧栏")
	if !ok || end.W != 0 {
		t.Errorf("collapsed clip = %+v (%v), want width 0", end, ok)
	}
	if mid.W <= 0 || mid.W >= domain.PlaylistWidthDefault {
		t.Errorf("clip should animate between 0 and %d, mid = %+v", domain.PlaylistWidthDefault, mid)
	}
}

// 加密视频换片应安全拒绝，不破坏当前播放路径。
func TestSwitchPathRejectsEncryptedWithoutLosingCurrent(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\current.mp4`
	moov := make([]byte, 12)
	binary.BigEndian.PutUint32(moov[:4], 12)
	copy(moov[4:], "moovencv")
	path := filepath.Join(t.TempDir(), "drm.mp4")
	if err := os.WriteFile(path, moov, 0o644); err != nil {
		t.Fatal(err)
	}
	err := c.SwitchPath(path)
	if !errors.Is(err, domain.ErrEncryptedMedia) {
		t.Errorf("SwitchPath encrypted = %v, want ErrEncryptedMedia", err)
	}
	if c.Path != `D:\vids\current.mp4` {
		t.Errorf("current path changed to %q after rejected switch", c.Path)
	}
}

// 点击播放列表中当前正在播放的条目：只提示「正在播放中」，不重载；
// 点击其他条目仍正常触发换片。
func TestClickCurrentPlayingPlaylistItemShowsNotice(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\b.mp4`
	c.siblings = []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`}
	c.playlistOn.Set(true)
	var opened []string
	c.onOpenPath = func(p string) { opened = append(opened, p) }
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if err := tt.Click("b.mp4"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 0 {
		t.Errorf("clicking current item should not reopen: %v", opened)
	}
	if !strings.Contains(c.osd.Get(), "正在播放中") {
		t.Errorf("osd = %q, want 正在播放中", c.osd.Get())
	}
	if err := tt.Click("a.mp4"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.EqualFold(opened[0], `D:\vids\a.mp4`) {
		t.Errorf("other item should trigger switch, got %v", opened)
	}
}

// 外部打开请求指向当前播放文件时同样提示，不重建播放器。
func TestSwitchPathSameFileShowsNoticeWithoutReload(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\b.mp4`
	if err := c.SwitchPath(`D:\vids\b.mp4`); err != nil {
		t.Fatal(err)
	}
	if c.playerVer.Peek() != 0 {
		t.Error("same-path switch should not rebuild video element")
	}
	if !strings.Contains(c.osd.Get(), "正在播放中") {
		t.Errorf("osd = %q, want 正在播放中", c.osd.Get())
	}
}

func TestSamePlaybackPathAndSiblingIndex(t *testing.T) {
	if !samePlaybackPath(`D:\Vids\A.mp4`, `d:\vids\a.MP4`) {
		t.Error("Windows paths differing only in case should match")
	}
	if samePlaybackPath("", `D:\vids\a.mp4`) || samePlaybackPath(`D:\vids\a.mp4`, "") {
		t.Error("empty path should never match")
	}
	if samePlaybackPath(`D:\vids\a.mp4`, `D:\vids\b.mp4`) {
		t.Error("different files should not match")
	}
	sibs := []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`}
	if siblingIndex(sibs, `D:\VIDS\B.MP4`) != 1 || siblingIndex(sibs, `D:\vids\c.mp4`) != -1 {
		t.Error("siblingIndex mismatch")
	}
}

// 拖入当前正在播放的视频同样只提示，不重复换片；拖入其他视频正常触发。
func TestHandleFileDropCurrentVideoShowsNotice(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\b.mp4`
	var opened []string
	c.onOpenPath = func(p string) { opened = append(opened, p) }
	c.handleFileDrop([]string{`D:\vids\b.mp4`})
	if len(opened) != 0 || !strings.Contains(c.osd.Get(), "正在播放中") {
		t.Errorf("same file drop = opened:%v osd:%q", opened, c.osd.Get())
	}
	c.handleFileDrop([]string{`D:\vids\a.mp4`})
	if len(opened) != 1 || opened[0] != `D:\vids\a.mp4` {
		t.Errorf("other file drop should open, got %v", opened)
	}
}

// 只有一个视频时点排序按钮给出空操作反馈。
func TestReorderSiblingSingleItemNotice(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\only.mp4`
	c.siblings = []string{c.Path}
	c.reorderSibling(-1)
	if !strings.Contains(c.osd.Get(), "没有其他视频") {
		t.Errorf("osd = %q, want single-item notice", c.osd.Get())
	}
}
