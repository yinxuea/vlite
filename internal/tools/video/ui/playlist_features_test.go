package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 播放列表展开偏好：显式 false/true 覆盖默认的「多个视频才展开」，切换时落盘。
func newTestVideoPlayer(t *testing.T) *ui.VideoPlayer {
	t.Helper()
	player, err := ui.NewVideoPlayer(&playModeTestDecoder{nextLeft: 1})
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	t.Cleanup(func() { player.Close() })
	return player
}

func TestPlaylistOpenPreference(t *testing.T) {
	player := newTestVideoPlayer(t)
	prefs := domain.DefaultPrefs()
	open := false
	prefs.PlaylistOpen = &open
	c := NewController(`D:\vids\a.mp4`, player, domain.NewKeyMap(nil), prefs, nil, nil)
	if c.playlistOn.Get() {
		t.Error("PlaylistOpen=false should keep sidebar collapsed")
	}
	open = true
	prefs.PlaylistOpen = &open
	c2 := NewController(`D:\vids\a.mp4`, player, domain.NewKeyMap(nil), prefs, nil, nil)
	if !c2.playlistOn.Get() {
		t.Error("PlaylistOpen=true should expand sidebar")
	}
	var saved *domain.VideoPrefs
	c2.savePrefs = func(p domain.VideoPrefs) { saved = &p }
	c2.dispatch("toggle-playlist")
	if c2.playlistOn.Get() || saved == nil || saved.PlaylistOpen == nil || *saved.PlaylistOpen {
		t.Errorf("toggle did not persist collapsed state: on=%v saved=%+v", c2.playlistOn.Get(), saved)
	}
}

// 刷新列表重新扫描目录，拾取新增视频并给出反馈。
func TestRefreshPlaylist(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.mp4")
	b := filepath.Join(dir, "b.mp4")
	cPath := filepath.Join(dir, "c.mp4")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctl := NewController(a, newTestVideoPlayer(t), domain.NewKeyMap(nil), domain.DefaultPrefs(), nil, nil)
	if len(ctl.siblings) != 2 {
		t.Fatalf("initial siblings = %v, want 2", ctl.siblings)
	}
	if err := os.WriteFile(cPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ver := ctl.playlistVer.Peek()
	ctl.refreshPlaylist()
	if len(ctl.siblings) != 3 || ctl.playlistVer.Peek() != ver+1 {
		t.Errorf("after refresh siblings = %v ver = %d", ctl.siblings, ctl.playlistVer.Peek())
	}
	if !strings.Contains(ctl.osd.Get(), "3 个视频") {
		t.Errorf("osd = %q, want 3 个视频", ctl.osd.Get())
	}
}

// 播放列表条目右键菜单：当前项显示播放中，并提供定位与复制操作。
func TestPlaylistItemContextMenu(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\b.mp4`
	c.siblings = []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`}
	c.playlistOn.Set(true)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if err := tt.RightClick("b.mp4"); err != nil {
		t.Fatal(err)
	}
	items := tt.Menu()
	joined := strings.Join(items, "|")
	for _, want := range []string{"正在播放中：b.mp4", "在资源管理器中显示", "复制文件名"} {
		if !strings.Contains(joined, want) {
			t.Errorf("menu = %v, want %q", items, want)
		}
	}
}

// 换片/排序后版本号更新必须真正重建视图；ui.Show(恒 true) 不会重建，
// 会导致画面仍绑旧播放器、列表高亮不更新，这里用无窗口 Tester 守护。
func TestPlaylistRebuildOnVersion(t *testing.T) {
	c := newViewTestController()
	c.Path = `D:\vids\b.mp4`
	c.siblings = []string{`D:\vids\a.mp4`}
	c.playlistOn.Set(true)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if !tt.HasText("a.mp4") {
		t.Fatalf("initial playlist missing a.mp4: %q", tt.Texts())
	}
	c.siblings = []string{`D:\vids\new.mp4`}
	c.playlistVer.Update(func(v int) int { return v + 1 })
	tt.Frame()
	if !tt.HasText("new.mp4") || tt.HasText("a.mp4") {
		t.Errorf("playlist did not rebuild on playlistVer: %q", tt.Texts())
	}
}

// 连播自动切下一集时暂存提示，等待换片完成后显示。
func TestEndedAutoplayQueuesNotice(t *testing.T) {
	c, _ := newEndedTestController(t, domain.PlayModeSequential)
	c.handleEnded()
	if !strings.Contains(c.pendingSwitchNotice, "连播下一集") {
		t.Errorf("pendingSwitchNotice = %q, want 连播下一集", c.pendingSwitchNotice)
	}
}
