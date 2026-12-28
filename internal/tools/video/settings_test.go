package video

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 设置页用 action 行循环切换播放模式，按钮文案与落盘结果同步。
func TestPlayModeSettingCyclesAndPersists(t *testing.T) {
	cfg := core.DefaultConfig()
	defs := Settings(cfg)
	keys := map[string]tools.SettingDef{}
	for _, d := range defs {
		if d.Key == "" || d.Label == "" {
			t.Errorf("setting missing key/label: %+v", d)
		}
		if _, dup := keys[d.Key]; dup {
			t.Errorf("duplicate setting key %q", d.Key)
		}
		keys[d.Key] = d
	}
	d, ok := keys["play_mode"]
	if !ok {
		t.Fatal("play_mode setting missing")
	}
	if d.Kind != "action" || d.Label != "播放模式" || d.OnAction == nil {
		t.Fatalf("play_mode setting = %+v", d)
	}
	if d.ActionLabel != domain.PlayModeLabel(domain.PlayModeSequential) {
		t.Errorf("initial action label = %q", d.ActionLabel)
	}

	for _, want := range []int{
		domain.PlayModeRepeatOne, domain.PlayModeStop, domain.PlayModeSequential,
	} {
		// 每次进入设置页重新求值，按钮文案应显示当前模式。
		cur := findPlayMode(Settings(cfg))
		if cur.ActionLabel != domain.PlayModeLabel(domain.GetPrefs(cfg).PlayMode) {
			t.Errorf("action label %q out of sync with prefs %d", cur.ActionLabel, domain.GetPrefs(cfg).PlayMode)
		}
		cur.OnAction(&cfg)
		p := domain.GetPrefs(cfg)
		if p.PlayMode != want || p.LoopPlay != domain.PlayModeLoopPlay(want) {
			t.Errorf("after action: mode=%d loop=%v, want %d", p.PlayMode, p.LoopPlay, want)
		}
	}
}

// 截图保存位置与格式用两个 action 行循环切换，按钮文案与落盘结果同步。
func TestCaptureSettingsCycleAndPersist(t *testing.T) {
	cfg := core.DefaultConfig()
	defs := Settings(cfg)
	keys := map[string]tools.SettingDef{}
	for _, d := range defs {
		if _, dup := keys[d.Key]; dup {
			t.Errorf("duplicate setting key %q", d.Key)
		}
		keys[d.Key] = d
	}
	dirDef, ok := keys["capture_dir"]
	if !ok || dirDef.Kind != "action" || dirDef.OnAction == nil || dirDef.Label != "截图保存位置" {
		t.Fatalf("capture_dir setting = %+v", dirDef)
	}
	formatDef, ok := keys["capture_format"]
	if !ok || formatDef.Kind != "action" || formatDef.OnAction == nil || formatDef.Label != "截图格式" {
		t.Fatalf("capture_format setting = %+v", formatDef)
	}
	if dirDef.ActionLabel != domain.CaptureDirLabel(domain.CaptureDirVideo) ||
		formatDef.ActionLabel != domain.CaptureFormatLabel(domain.CaptureFormatPNG) {
		t.Errorf("initial labels = %q / %q", dirDef.ActionLabel, formatDef.ActionLabel)
	}

	for _, want := range []struct {
		dir, format int
	}{
		{domain.CaptureDirPictures, domain.CaptureFormatJPEG},
		{domain.CaptureDirVideo, domain.CaptureFormatPNG},
	} {
		curDir, curFormat := findSetting(Settings(cfg), "capture_dir"), findSetting(Settings(cfg), "capture_format")
		p := domain.GetPrefs(cfg)
		if curDir.ActionLabel != domain.CaptureDirLabel(p.CaptureDir) ||
			curDir.Desc != domain.CaptureDirDesc(p.CaptureDir) ||
			curFormat.ActionLabel != domain.CaptureFormatLabel(p.CaptureFormat) ||
			curFormat.Desc != domain.CaptureFormatDesc(p.CaptureFormat) {
			t.Errorf("labels/descs out of sync with prefs %+v", p)
		}
		curDir.OnAction(&cfg)
		curFormat.OnAction(&cfg)
		got := domain.GetPrefs(cfg)
		if got.CaptureDir != want.dir || got.CaptureFormat != want.format {
			t.Errorf("after action: %d/%d, want %d/%d", got.CaptureDir, got.CaptureFormat, want.dir, want.format)
		}
	}
}

// 播放列表排序设置行循环切换三种模式，按钮文案与落盘结果同步。
func TestPlaylistSortSettingCyclesAndPersists(t *testing.T) {
	cfg := core.DefaultConfig()
	defs := Settings(cfg)
	keys := map[string]tools.SettingDef{}
	for _, d := range defs {
		if _, dup := keys[d.Key]; dup {
			t.Errorf("duplicate setting key %q", d.Key)
		}
		keys[d.Key] = d
	}
	d, ok := keys["playlist_sort"]
	if !ok || d.Kind != "action" || d.Label != "播放列表排序" || d.OnAction == nil {
		t.Fatalf("playlist_sort setting = %+v", d)
	}
	if d.ActionLabel != domain.PlaylistSortLabel(domain.PlaylistSortName) {
		t.Errorf("initial action label = %q", d.ActionLabel)
	}
	for _, want := range []int{
		domain.PlaylistSortNewest, domain.PlaylistSortOldest, domain.PlaylistSortName,
	} {
		cur := findSetting(Settings(cfg), "playlist_sort")
		p := domain.GetPrefs(cfg)
		if cur.ActionLabel != domain.PlaylistSortLabel(p.PlaylistSort) ||
			cur.Desc != domain.PlaylistSortDesc(p.PlaylistSort) {
			t.Errorf("label/desc out of sync with prefs %+v", p)
		}
		cur.OnAction(&cfg)
		if got := domain.GetPrefs(cfg).PlaylistSort; got != want {
			t.Errorf("after action: sort=%d, want %d", got, want)
		}
	}
}

// 续播记录设置行一键清空 Progress，并落盘到 tool_data["video"]。
func TestClearProgressSetting(t *testing.T) {
	cfg := core.DefaultConfig()
	d := findSetting(Settings(cfg), "clear_progress")
	if d.Kind != "action" || d.Label != "续播记录" || d.ActionLabel != "清空" || d.OnAction == nil {
		t.Fatalf("clear_progress setting = %+v", d)
	}

	now := uint64(time.Now().Unix())
	domain.UpdatePrefs(&cfg, func(p *domain.VideoPrefs) {
		p.Record(`D:\v\a.mp4`, 42.5, 120, now)
		p.Record(`D:\v\b.mkv`, 88, 180, now)
	})
	if _, ok := domain.GetPrefs(cfg).Resume(`D:\v\a.mp4`, now); !ok {
		t.Fatal("测试前置：续播记录应存在")
	}

	d.OnAction(&cfg)
	p := domain.GetPrefs(cfg)
	if len(p.Progress) != 0 {
		t.Errorf("清空后 Progress = %v, want empty", p.Progress)
	}
	if _, ok := p.Resume(`D:\v\a.mp4`, now); ok {
		t.Error("清空后不应有续播位置")
	}
	var raw map[string]any
	if err := json.Unmarshal(cfg.ToolData[domain.ToolID], &raw); err != nil {
		t.Fatal(err)
	}
	progress, ok := raw["progress"].(map[string]any)
	if !ok || len(progress) != 0 {
		t.Errorf("落盘 progress = %v", raw["progress"])
	}
}

// 时间书签设置行一键清空所有视频的书签，但不影响续播记录。
func TestClearBookmarksSetting(t *testing.T) {
	cfg := core.DefaultConfig()
	d := findSetting(Settings(cfg), "clear_bookmarks")
	if d.Kind != "action" || d.Label != "时间书签" || d.ActionLabel != "清空" || d.OnAction == nil {
		t.Fatalf("clear_bookmarks setting = %+v", d)
	}
	now := uint64(time.Now().Unix())
	domain.UpdatePrefs(&cfg, func(p *domain.VideoPrefs) {
		p.SetBookmarks(`D:\v\a.mp4`, []domain.Bookmark{{Seconds: 12}, {Seconds: 30}})
		p.Record(`D:\v\a.mp4`, 42.5, 120, now)
	})
	if got := domain.GetPrefs(cfg).BookmarksFor(`D:\v\a.mp4`); len(got) != 2 {
		t.Fatalf("测试前置：书签应存在: %+v", got)
	}
	d.OnAction(&cfg)
	p := domain.GetPrefs(cfg)
	if len(p.Bookmarks) != 0 {
		t.Errorf("清空后 Bookmarks = %v", p.Bookmarks)
	}
	if _, ok := p.Resume(`D:\v\a.mp4`, now); !ok {
		t.Error("清空书签不应影响续播记录")
	}
}

// 字幕字号设置行循环切换小/中/大，按钮文案与落盘结果同步。
func TestSubtitleSizeSettingCyclesAndPersists(t *testing.T) {
	cfg := core.DefaultConfig()
	for _, want := range []int{3, 1, 2} {
		cur := findSetting(Settings(cfg), "subtitle_size")
		p := domain.GetPrefs(cfg)
		if cur.Kind != "action" || cur.ActionLabel != domain.SubtitleSizeLabel(p.SubtitleSize) {
			t.Errorf("subtitle_size label = %q, want %q", cur.ActionLabel, domain.SubtitleSizeLabel(p.SubtitleSize))
		}
		cur.OnAction(&cfg)
		if got := domain.GetPrefs(cfg).SubtitleSize; got != want {
			t.Errorf("subtitle_size = %d, want %d", got, want)
		}
	}
}

func findSetting(defs []tools.SettingDef, key string) tools.SettingDef {
	for _, d := range defs {
		if d.Key == key {
			return d
		}
	}
	return tools.SettingDef{}
}

func findPlayMode(defs []tools.SettingDef) tools.SettingDef {
	for _, d := range defs {
		if d.Key == "play_mode" {
			return d
		}
	}
	return tools.SettingDef{}
}
