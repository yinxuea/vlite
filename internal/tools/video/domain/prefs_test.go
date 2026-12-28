package domain

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
)

// 旧版配置没有 auto_subtitle / subtitle_size 字段时，保持默认开启与中号字；
// 显式写入 false 与 3 时按用户偏好保留。
func TestGetPrefsSubtitleCompatibility(t *testing.T) {
	old := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"volume":0.8,"rate":1.25,"loop_play":true}`),
		},
	}
	p := GetPrefs(old)
	if !p.AutoSubtitle || p.SubtitleSize != 2 || p.Volume != 0.8 || !p.LoopPlay {
		t.Errorf("legacy prefs = %+v", p)
	}

	custom := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"auto_subtitle":false,"subtitle_size":3}`),
		},
	}
	p = GetPrefs(custom)
	if p.AutoSubtitle || p.SubtitleSize != 3 {
		t.Errorf("custom prefs = %+v", p)
	}

	invalid := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"subtitle_size":99}`),
		},
	}
	if p := GetPrefs(invalid); p.SubtitleSize != 2 {
		t.Errorf("invalid subtitle_size clamped to %d, want 2", p.SubtitleSize)
	}
}

// 缺 play_mode 的旧配置由 loop_play 推断，显式 play_mode 优先，
// 越界值由 Sanitize 夹回 0..2 并同步 loop_play。
func TestPlayModeCompatibilityAndSanitize(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantMode int
		wantLoop bool
	}{
		{"默认空配置", `{}`, PlayModeSequential, true},
		{"旧连播开", `{"loop_play":true}`, PlayModeSequential, true},
		{"旧连播关", `{"loop_play":false}`, PlayModeStop, false},
		{"显式连播", `{"play_mode":0,"loop_play":false}`, PlayModeSequential, true},
		{"显式单文件循环", `{"play_mode":1,"loop_play":true}`, PlayModeRepeatOne, false},
		{"显式播完停止", `{"play_mode":2}`, PlayModeStop, false},
		{"越界负值", `{"play_mode":-5}`, PlayModeSequential, true},
		{"越界正值", `{"play_mode":99}`, PlayModeStop, false},
	}
	for _, tc := range cases {
		cfg := core.ConfigWithLegacy{
			ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(tc.raw)},
		}
		p := GetPrefs(cfg)
		if p.PlayMode != tc.wantMode || p.LoopPlay != tc.wantLoop {
			t.Errorf("%s: mode=%d loop=%v, want %d/%v", tc.name, p.PlayMode, p.LoopPlay, tc.wantMode, tc.wantLoop)
		}
		// 写回后重读应完全一致。
		UpdatePrefs(&cfg, func(q *VideoPrefs) { q.PlayMode = p.PlayMode })
		again := GetPrefs(cfg)
		if again.PlayMode != tc.wantMode || again.LoopPlay != tc.wantLoop {
			t.Errorf("%s roundtrip: mode=%d loop=%v", tc.name, again.PlayMode, again.LoopPlay)
		}
	}

	p := DefaultPrefs()
	p.PlayMode = -1
	p.Sanitize()
	if p.PlayMode != PlayModeSequential || !p.LoopPlay {
		t.Errorf("sanitize(-1) = %d/%v", p.PlayMode, p.LoopPlay)
	}
	p.PlayMode = 42
	p.Sanitize()
	if p.PlayMode != PlayModeStop || p.LoopPlay {
		t.Errorf("sanitize(42) = %d/%v", p.PlayMode, p.LoopPlay)
	}
}

// UpdatePrefs 与 MigratePrefs 往返保留 play_mode；旧 legacy video_loop 也能正确推断。
func TestPlayModePrefsRoundtrip(t *testing.T) {
	cfg := core.DefaultConfig()
	for _, mode := range []int{PlayModeSequential, PlayModeRepeatOne, PlayModeStop} {
		UpdatePrefs(&cfg, func(p *VideoPrefs) { p.PlayMode = mode })
		p := GetPrefs(cfg)
		if p.PlayMode != mode || p.LoopPlay != PlayModeLoopPlay(mode) {
			t.Errorf("update mode %d → %d/%v", mode, p.PlayMode, p.LoopPlay)
		}
		var raw map[string]any
		if err := json.Unmarshal(cfg.ToolData[ToolID], &raw); err != nil {
			t.Fatal(err)
		}
		if _, ok := raw["play_mode"]; !ok {
			t.Errorf("play_mode missing in stored JSON: %s", cfg.ToolData[ToolID])
		}
	}

	for _, tc := range []struct {
		legacyLoop bool
		wantMode   int
	}{
		{true, PlayModeSequential},
		{false, PlayModeStop},
	} {
		cfg := core.ConfigWithLegacy{
			Legacy: map[string]json.RawMessage{
				"video_loop": json.RawMessage(fmtBool(tc.legacyLoop)),
			},
		}
		if !MigratePrefs(&cfg) {
			t.Fatal("MigratePrefs should report change")
		}
		p := GetPrefs(cfg)
		if p.PlayMode != tc.wantMode || p.LoopPlay != tc.legacyLoop {
			t.Errorf("migrate loop=%v → mode=%d loop=%v, want %d/%v",
				tc.legacyLoop, p.PlayMode, p.LoopPlay, tc.wantMode, tc.legacyLoop)
		}
		// 迁移是幂等的，且不能被第二次迁移改回默认。
		MigratePrefs(&cfg)
		if got := GetPrefs(cfg).PlayMode; got != tc.wantMode {
			t.Errorf("second migrate mode = %d, want %d", got, tc.wantMode)
		}
	}

	// tool_data 里已有显式 play_mode 时，迁移不被 legacy video_loop 覆盖。
	cfg = core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"play_mode":1}`)},
		Legacy:   map[string]json.RawMessage{"video_loop": json.RawMessage("true")},
	}
	MigratePrefs(&cfg)
	if got := GetPrefs(cfg).PlayMode; got != PlayModeRepeatOne {
		t.Errorf("explicit play_mode overwritten by legacy: %d", got)
	}
}

// 旧配置缺 screenshot 偏好字段时保持默认 0；显式偏好可往返，越界值由 Sanitize 夹回。
func TestCapturePrefsCompatibilityAndRoundtrip(t *testing.T) {
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"volume":0.8,"play_mode":1}`),
		},
	}
	p := GetPrefs(legacy)
	if p.CaptureDir != CaptureDirVideo || p.CaptureFormat != CaptureFormatPNG {
		t.Errorf("legacy capture prefs = %d/%d, want 0/0", p.CaptureDir, p.CaptureFormat)
	}

	cfg := core.DefaultConfig()
	for _, tc := range []struct {
		dir, format int
	}{
		{CaptureDirPictures, CaptureFormatJPEG},
		{CaptureDirVideo, CaptureFormatJPEG},
		{CaptureDirPictures, CaptureFormatPNG},
	} {
		UpdatePrefs(&cfg, func(p *VideoPrefs) {
			p.CaptureDir = tc.dir
			p.CaptureFormat = tc.format
		})
		got := GetPrefs(cfg)
		if got.CaptureDir != tc.dir || got.CaptureFormat != tc.format {
			t.Errorf("roundtrip: got %d/%d, want %d/%d", got.CaptureDir, got.CaptureFormat, tc.dir, tc.format)
		}
		var raw map[string]any
		if err := json.Unmarshal(cfg.ToolData[ToolID], &raw); err != nil {
			t.Fatal(err)
		}
		if raw["capture_dir"] != float64(tc.dir) || raw["capture_format"] != float64(tc.format) {
			t.Errorf("stored JSON = %s", cfg.ToolData[ToolID])
		}
		// MigratePrefs 不应丢失已设置的截图偏好。
		MigratePrefs(&cfg)
		if got := GetPrefs(cfg); got.CaptureDir != tc.dir || got.CaptureFormat != tc.format {
			t.Errorf("after migrate: got %d/%d", got.CaptureDir, got.CaptureFormat)
		}
	}

	// 从旧配置迁移 legacy 字段时，补齐默认截图偏好并落盘。
	old := core.ConfigWithLegacy{
		Legacy: map[string]json.RawMessage{"video_loop": json.RawMessage("true")},
	}
	if !MigratePrefs(&old) {
		t.Fatal("MigratePrefs should report change")
	}
	if got := GetPrefs(old); got.CaptureDir != CaptureDirVideo || got.CaptureFormat != CaptureFormatPNG {
		t.Errorf("migrated prefs = %d/%d", got.CaptureDir, got.CaptureFormat)
	}

	// 越界值由 Sanitize 夹回合法范围。
	bad := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"capture_dir":-5,"capture_format":99}`),
		},
	}
	if got := GetPrefs(bad); got.CaptureDir != CaptureDirVideo || got.CaptureFormat != CaptureFormatJPEG {
		t.Errorf("clamped prefs = %d/%d", got.CaptureDir, got.CaptureFormat)
	}
}

// 排序偏好在旧配置中缺省为 0；显式值可往返，越界值由 Sanitize 夹回 0..2。
func TestPlaylistSortPrefsCompatibilityAndRoundtrip(t *testing.T) {
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"volume":0.8,"play_mode":1}`),
		},
	}
	if got := GetPrefs(legacy).PlaylistSort; got != PlaylistSortName {
		t.Errorf("legacy playlist_sort = %d, want %d", got, PlaylistSortName)
	}

	cfg := core.DefaultConfig()
	for _, mode := range []int{PlaylistSortName, PlaylistSortNewest, PlaylistSortOldest} {
		UpdatePrefs(&cfg, func(p *VideoPrefs) { p.PlaylistSort = mode })
		if got := GetPrefs(cfg).PlaylistSort; got != mode {
			t.Errorf("roundtrip: got %d, want %d", got, mode)
		}
		var raw map[string]any
		if err := json.Unmarshal(cfg.ToolData[ToolID], &raw); err != nil {
			t.Fatal(err)
		}
		if raw["playlist_sort"] != float64(mode) {
			t.Errorf("stored JSON = %s", cfg.ToolData[ToolID])
		}
		// 迁移旧 legacy 字段不应丢失排序偏好。
		MigratePrefs(&cfg)
		if got := GetPrefs(cfg).PlaylistSort; got != mode {
			t.Errorf("after migrate: got %d, want %d", got, mode)
		}
	}

	bad := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"playlist_sort":-5}`),
		},
	}
	if got := GetPrefs(bad).PlaylistSort; got != PlaylistSortName {
		t.Errorf("clamped(-5) = %d, want %d", got, PlaylistSortName)
	}
	bad.ToolData[ToolID] = json.RawMessage(`{"playlist_sort":99}`)
	if got := GetPrefs(bad).PlaylistSort; got != PlaylistSortOldest {
		t.Errorf("clamped(99) = %d, want %d", got, PlaylistSortOldest)
	}
	// 从旧配置迁移 legacy 字段后，排序偏好以默认值落盘。
	old := core.ConfigWithLegacy{
		Legacy: map[string]json.RawMessage{"video_loop": json.RawMessage("true")},
	}
	if !MigratePrefs(&old) {
		t.Fatal("MigratePrefs should report change")
	}
	if got := GetPrefs(old).PlaylistSort; got != PlaylistSortName {
		t.Errorf("migrated playlist_sort = %d", got)
	}
}

// 字幕偏移在旧配置中缺省为 0；显式值可往返，越界值由 Sanitize 夹进 ±10 秒；
// MigratePrefs 不丢失已保存的偏移。
func TestSubtitleOffsetPrefs(t *testing.T) {
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{
			ToolID: json.RawMessage(`{"volume":0.8,"play_mode":1}`),
		},
	}
	if got := GetPrefs(legacy).SubtitleOffsetMs; got != 0 {
		t.Errorf("legacy subtitle_offset_ms = %d, want 0", got)
	}

	cfg := core.DefaultConfig()
	for _, want := range []int{-10000, -500, 500, 10000} {
		UpdatePrefs(&cfg, func(p *VideoPrefs) { p.SubtitleOffsetMs = want })
		if got := GetPrefs(cfg).SubtitleOffsetMs; got != want {
			t.Errorf("roundtrip: got %d, want %d", got, want)
		}
		var raw map[string]any
		if err := json.Unmarshal(cfg.ToolData[ToolID], &raw); err != nil {
			t.Fatal(err)
		}
		if raw["subtitle_offset_ms"] != float64(want) {
			t.Errorf("stored JSON = %s", cfg.ToolData[ToolID])
		}
		MigratePrefs(&cfg)
		if got := GetPrefs(cfg).SubtitleOffsetMs; got != want {
			t.Errorf("after migrate: got %d, want %d", got, want)
		}
	}

	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`{"subtitle_offset_ms":-50000}`, -MaxSubtitleOffsetMs},
		{`{"subtitle_offset_ms":50000}`, MaxSubtitleOffsetMs},
		{`{"subtitle_offset_ms":-500}`, -500},
	} {
		c := core.ConfigWithLegacy{
			ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(tc.raw)},
		}
		if got := GetPrefs(c).SubtitleOffsetMs; got != tc.want {
			t.Errorf("GetPrefs(%s) = %d, want %d", tc.raw, got, tc.want)
		}
	}
	p := DefaultPrefs()
	p.SubtitleOffsetMs = 20000
	p.Sanitize()
	if p.SubtitleOffsetMs != MaxSubtitleOffsetMs {
		t.Errorf("Sanitize(20000) = %d, want %d", p.SubtitleOffsetMs, MaxSubtitleOffsetMs)
	}
	p.SubtitleOffsetMs = -20000
	p.Sanitize()
	if p.SubtitleOffsetMs != -MaxSubtitleOffsetMs {
		t.Errorf("Sanitize(-20000) = %d, want %d", p.SubtitleOffsetMs, -MaxSubtitleOffsetMs)
	}
	if got := FormatSubtitleOffset(500); got != "+0.5 秒" || FormatSubtitleOffset(-500) != "-0.5 秒" || FormatSubtitleOffset(0) != "0 秒" {
		t.Errorf("FormatSubtitleOffset = %q / %q / %q", FormatSubtitleOffset(500), FormatSubtitleOffset(-500), FormatSubtitleOffset(0))
	}
}

// 截图叠加字幕默认开启；旧配置缺字段时保持默认，显式 false 可关闭并往返持久化。
func TestBurnSubtitlePref(t *testing.T) {
	if !DefaultPrefs().BurnSubtitle {
		t.Fatal("DefaultPrefs().BurnSubtitle should be true")
	}
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"volume":0.8}`)},
	}
	if !GetPrefs(legacy).BurnSubtitle {
		t.Error("legacy config should default burn_subtitle to true")
	}
	cfg := core.DefaultConfig()
	UpdatePrefs(&cfg, func(p *VideoPrefs) { p.BurnSubtitle = false })
	if GetPrefs(cfg).BurnSubtitle {
		t.Error("burn_subtitle=false should roundtrip")
	}
	UpdatePrefs(&cfg, func(p *VideoPrefs) { p.BurnSubtitle = true })
	if !GetPrefs(cfg).BurnSubtitle {
		t.Error("burn_subtitle=true should roundtrip")
	}
	MigratePrefs(&cfg)
	if !GetPrefs(cfg).BurnSubtitle {
		t.Error("MigratePrefs should preserve burn_subtitle")
	}
}

// 书签按文件持久化（路径大小写不敏感），非法值由 Sanitize 清理，MigratePrefs 不丢失。
func TestBookmarkPrefs(t *testing.T) {
	cfg := core.DefaultConfig()
	videoPath := `C:\Videos\Demo.mp4`
	UpdatePrefs(&cfg, func(p *VideoPrefs) {
		p.SetBookmarks(videoPath, []Bookmark{{Seconds: 12.5}, {Seconds: 40}})
	})
	got := GetPrefs(cfg).BookmarksFor(`c:\videos\demo.MP4`)
	if len(got) != 2 || got[0].Seconds != 12.5 || got[1].Seconds != 40 {
		t.Fatalf("BookmarksFor = %+v", got)
	}
	MigratePrefs(&cfg)
	if got := GetPrefs(cfg).BookmarksFor(videoPath); len(got) != 2 {
		t.Fatalf("after migrate = %+v", got)
	}
	// 坏值混合时仅保留合法条目（偏好层不知道视频时长，只清 NaN/负数）。
	cfg.ToolData[ToolID] = json.RawMessage(`{"bookmarks":{"c:\\videos\\demo.mp4":[{"seconds":-1},{"seconds":8.25},{"seconds":900}]}}`)
	got = GetPrefs(cfg).BookmarksFor(videoPath)
	if len(got) != 2 || got[0].Seconds != 8.25 || got[1].Seconds != 900 {
		t.Fatalf("sanitized bookmarks = %+v", got)
	}
	p := DefaultPrefs()
	p.SetBookmarks(videoPath, nil)
	if len(p.Bookmarks) != 0 {
		t.Errorf("empty list should delete key: %+v", p.Bookmarks)
	}
	// 超过文件数上限时按 key 字典序淘汰最旧部分。
	for i := range MaxBookmarkFiles + 5 {
		p.SetBookmarks("v"+strconv.Itoa(i)+".mp4", []Bookmark{{Seconds: 1}})
	}
	if len(p.Bookmarks) != MaxBookmarkFiles {
		t.Errorf("bookmark files = %d, want %d", len(p.Bookmarks), MaxBookmarkFiles)
	}
}

// 播放列表宽度缺省时回落默认 240px，自定义值保留，越界值夹到合法范围。
func TestGetPrefsPlaylistWidth(t *testing.T) {
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"volume":0.8}`)},
	}
	if got := GetPrefs(legacy).PlaylistWidth; got != PlaylistWidthDefault {
		t.Errorf("缺省宽度 = %d, want %d", got, PlaylistWidthDefault)
	}
	custom := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"playlist_width":320}`)},
	}
	if got := GetPrefs(custom).PlaylistWidth; got != 320 {
		t.Errorf("自定义宽度 = %d, want 320", got)
	}
	clamped := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"playlist_width":9999}`)},
	}
	if got := GetPrefs(clamped).PlaylistWidth; got != PlaylistWidthMax {
		t.Errorf("越界宽度 = %d, want %d", got, PlaylistWidthMax)
	}
	UpdatePrefs(&custom, func(p *VideoPrefs) { p.PlaylistWidth = PlaylistWidthDefault })
	if got := GetPrefs(custom).PlaylistWidth; got != PlaylistWidthDefault {
		t.Errorf("恢复默认后宽度 = %d, want %d", got, PlaylistWidthDefault)
	}
}

// 字幕颜色/位置/描边偏好：缺省回落默认、非法颜色忽略、循环切换可达全体。
func TestSubtitleCustomStylePrefs(t *testing.T) {
	legacy := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"volume":0.8}`)},
	}
	p := GetPrefs(legacy)
	if p.SubtitleColor != SubtitleColorAuto || p.SubtitlePosition != SubtitlePosBottom || p.SubtitleOutline != 1 {
		t.Errorf("缺省字幕样式 = %+v", p)
	}
	custom := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"subtitle_color":"#FFE678","subtitle_position":2,"subtitle_outline":2}`)},
	}
	p = GetPrefs(custom)
	if p.SubtitleColor != "#FFE678" || p.SubtitlePosition != SubtitlePosRaised || p.SubtitleOutline != 2 {
		t.Errorf("自定义字幕样式 = %+v", p)
	}
	bad := core.ConfigWithLegacy{
		ToolData: map[string]json.RawMessage{ToolID: json.RawMessage(`{"subtitle_color":"not-a-color","subtitle_position":99,"subtitle_outline":99}`)},
	}
	p = GetPrefs(bad)
	if p.SubtitleColor != SubtitleColorAuto || p.SubtitlePosition != SubtitlePosBottom || p.SubtitleOutline != 1 {
		t.Errorf("非法字幕样式未回落 = %+v", p)
	}
	seen := map[string]bool{}
	cur := SubtitleColorAuto
	for range 5 {
		seen[cur] = true
		cur = NextSubtitleColor(cur)
	}
	if len(seen) != 5 || cur != SubtitleColorAuto {
		t.Errorf("颜色循环 = %v next=%q", seen, cur)
	}
	for _, next := range []int{NextSubtitlePosition(0), NextSubtitlePosition(1), NextSubtitlePosition(2)} {
		if next < SubtitlePosBottom || next > SubtitlePosRaised {
			t.Errorf("位置越界: %d", next)
		}
	}
	for _, next := range []int{NextSubtitleOutline(0), NextSubtitleOutline(1), NextSubtitleOutline(2)} {
		if next < 0 || next > SubtitleOutlineMax {
			t.Errorf("描边越界: %d", next)
		}
	}
}

func fmtBool(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
