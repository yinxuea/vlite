package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// seekableTestDecoder 支持任意 Seek 目标的无窗口解码器，用固定 1 秒帧让
// VideoPlayer.Position() 停在 Seek 的点上，便于精确测试字幕时间偏移。
type seekableTestDecoder struct {
	at time.Duration
}

func (d *seekableTestDecoder) Next() (ui.VideoFrame, error) {
	return ui.VideoFrame{
		Image:    image.NewRGBA(image.Rect(0, 0, 2, 2)),
		Duration: time.Second,
	}, nil
}

func (d *seekableTestDecoder) Rewind() error {
	d.at = 0
	return nil
}

func (d *seekableTestDecoder) Seek(at time.Duration) (time.Duration, error) {
	d.at = at
	return at, nil
}

func newSubtitleOffsetTestController(t *testing.T) *Controller {
	t.Helper()
	dec := &seekableTestDecoder{}
	player, err := ui.NewVideoPlayer(dec)
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	t.Cleanup(func() { player.Close() })
	c := newViewTestController()
	c.Player = player
	c.Keys = domain.NewKeyMap(nil)
	c.prefs = domain.DefaultPrefs()
	c.Path = filepath.Join(t.TempDir(), "demo.mp4")
	return c
}

func writeTestSubtitle(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 三条新快捷键定义无冲突，且 chordToKeys 正确映射到 MyGo 键位。
func TestSubtitleOffsetShortcutDefs(t *testing.T) {
	want := map[string]struct{ keys, label string }{
		"subtitle-offset-back":    {"<", "字幕提前 0.5 秒"},
		"subtitle-offset-forward": {">", "字幕延后 0.5 秒"},
		"cycle-subtitle":          {"n", "切换同目录字幕"},
	}
	seenKeys := map[string]string{}
	for _, def := range domain.Shortcuts {
		keys := domain.SplitKeys(def.Keys)
		if len(keys) == 0 {
			t.Errorf("empty shortcut for %s", def.Action)
		}
		for _, chord := range keys {
			if other, ok := seenKeys[chord]; ok {
				t.Errorf("duplicate key %q: %s and %s", chord, other, def.Action)
			}
			seenKeys[chord] = def.Action
		}
		if w, ok := want[def.Action]; ok {
			if def.Keys != w.keys || def.Label != w.label {
				t.Errorf("%s = %q/%q, want %q/%q", def.Action, def.Keys, def.Label, w.keys, w.label)
			}
			if got := domain.NewKeyMap(nil).KeysWith(def.Action); got != w.keys {
				t.Errorf("keymap %s = %q, want %q", def.Action, got, w.keys)
			}
			if _, _, ok := chordToKeys(w.keys); !ok {
				t.Errorf("chordToKeys(%q) failed for %s", w.keys, def.Action)
			}
		}
	}
	if mods, key, ok := chordToKeys("<"); !ok || mods != ui.Shift || key != ui.KeyComma {
		t.Errorf("chordToKeys(<) = %v/%v/%v", mods, key, ok)
	}
	if mods, key, ok := chordToKeys(">"); !ok || mods != ui.Shift || key != ui.KeyPeriod {
		t.Errorf("chordToKeys(>) = %v/%v/%v", mods, key, ok)
	}
}

// < / > 按 0.5 秒步进调整字幕查询偏移并夹进 ±10 秒，OSD 与偏好同步，关窗写回。
func TestSubtitleOffsetKeysAndBoundaries(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	var saved []domain.VideoPrefs
	c.savePrefs = func(p domain.VideoPrefs) { saved = append(saved, p) }
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyComma) // '<' 字幕提前 0.5 秒
	if c.SubtitleOffset() != 500 || c.prefs.SubtitleOffsetMs != 500 || c.osd.Peek() != "字幕延迟 -0.5 秒" {
		t.Fatalf("after <: offset=%d prefs=%d osd=%q", c.SubtitleOffset(), c.prefs.SubtitleOffsetMs, c.osd.Peek())
	}
	tt.Key(ui.Shift, ui.KeyPeriod) // '>' 字幕延后 0.5 秒
	if c.SubtitleOffset() != 0 || c.osd.Peek() != "字幕延迟已重置" {
		t.Fatalf("after >: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}
	for range 25 {
		tt.Key(ui.Shift, ui.KeyPeriod)
	}
	if c.SubtitleOffset() != -domain.MaxSubtitleOffsetMs || c.osd.Peek() != "字幕延迟 +10.0 秒" {
		t.Fatalf("forward clamp: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}
	for range 40 {
		tt.Key(ui.Shift, ui.KeyComma)
	}
	if c.SubtitleOffset() != domain.MaxSubtitleOffsetMs || c.osd.Peek() != "字幕延迟 -10.0 秒" {
		t.Fatalf("back clamp: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}

	c.Dispose()
	if len(saved) != 1 || saved[0].SubtitleOffsetMs != domain.MaxSubtitleOffsetMs {
		t.Errorf("Dispose did not persist offset: %+v", saved)
	}
}

// 字幕文本随偏移即时变化：提前时命中更早/更晚的条目，延后时进入空白区，
// 且调整偏移后立即重算当前位置（即使文本未变也强制刷新）。
func TestSubtitleTextFollowsOffset(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	sub := filepath.Join(filepath.Dir(c.Path), "demo.srt")
	writeTestSubtitle(t, sub,
		"1\n00:00:02,000 --> 00:00:03,000\n第一句\n\n"+
			"2\n00:00:04,000 --> 00:00:05,000\n第二句\n")
	c.LoadSubtitle(sub)
	c.Player.Seek(2 * time.Second)
	c.syncSubtitle()
	if got := c.subtitleText.Peek(); got != "第一句" {
		t.Fatalf("at 2s offset 0: %q, want 第一句", got)
	}

	// 延后 0.5 秒：查询 1.5s，进入空白。
	c.subtitleOffsetDelta(-500 * time.Millisecond)
	if got := c.subtitleText.Peek(); got != "" {
		t.Errorf("delay +0.5s: %q, want empty", got)
	}
	// 提前 0.5 秒两次：偏移回到 +0.5s，查询 2.5s，仍是第一句（文本未变也应刷新）。
	c.subtitleOffsetDelta(500 * time.Millisecond)
	c.subtitleOffsetDelta(500 * time.Millisecond)
	if got := c.subtitleText.Peek(); got != "第一句" {
		t.Errorf("offset +0.5s: %q, want 第一句", got)
	}
	// 再提前 2 秒：查询 4.5s，命中第二句。
	c.subtitleOffsetDelta(2 * time.Second)
	if got := c.subtitleText.Peek(); got != "第二句" {
		t.Errorf("offset +2.5s: %q, want 第二句", got)
	}
	// 偏移为负且当前位置更靠前时，查询时间夹到 0 而不是负数。
	c.Player.Seek(1 * time.Second)
	c.subtitleOffsetDelta(-10 * time.Second)
	if got := c.subtitleText.Peek(); got != "" {
		t.Errorf("clamped query time: %q, want empty", got)
	}
}

// N 键循环切换同目录字幕，OSD 显示文件名，循环到末尾回到第一个；
// 未注入候选列表时回落到 domain.FindSubtitles。
func TestCycleSubtitleAndOSD(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	dir := filepath.Dir(c.Path)
	a := filepath.Join(dir, "demo.zh.srt")
	b := filepath.Join(dir, "demo.en.srt")
	writeTestSubtitle(t, a, "1\n00:00:00,000 --> 00:00:02,000\n中文\n")
	writeTestSubtitle(t, b, "1\n00:00:00,000 --> 00:00:02,000\nEnglish\n")
	c.SetSubtitleCandidates([]string{a, b})
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	tt.Key(0, ui.KeyN)
	if c.subtitlePath != a || c.subtitleText.Peek() != "中文" || c.osd.Peek() != "已切换字幕：demo.zh.srt" {
		t.Fatalf("first N: path=%q text=%q osd=%q", c.subtitlePath, c.subtitleText.Peek(), c.osd.Peek())
	}
	tt.Key(0, ui.KeyN)
	if c.subtitlePath != b || c.subtitleText.Peek() != "English" || c.osd.Peek() != "已切换字幕：demo.en.srt" {
		t.Fatalf("second N: path=%q text=%q osd=%q", c.subtitlePath, c.subtitleText.Peek(), c.osd.Peek())
	}
	tt.Key(0, ui.KeyN)
	if c.subtitlePath != a || c.osd.Peek() != "已切换字幕：demo.zh.srt" {
		t.Fatalf("wrap N: path=%q osd=%q", c.subtitlePath, c.osd.Peek())
	}

	// 未注入候选表时按视频路径自动发现同目录字幕。
	c2 := newSubtitleOffsetTestController(t)
	c2.Path = c.Path
	c2.cycleSubtitle()
	if c2.subtitlePath != b {
		t.Errorf("fallback FindSubtitles: %q, want %q", c2.subtitlePath, b)
	}
	// 无匹配字幕时给出可见提示。
	c3 := newSubtitleOffsetTestController(t)
	c3.cycleSubtitle()
	if !strings.Contains(c3.osd.Peek(), "没有匹配字幕") {
		t.Errorf("empty candidates OSD = %q", c3.osd.Peek())
	}
}

// 右键菜单与 ⋯ 菜单包含新字幕项，点击可触发偏移、切换与重置；中键点击重置延迟。
func TestSubtitleOffsetAndCycleMenuActions(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	dir := filepath.Dir(c.Path)
	a := filepath.Join(dir, "demo.zh.srt")
	b := filepath.Join(dir, "demo.en.srt")
	writeTestSubtitle(t, a, "1\n00:00:00,000 --> 00:00:02,000\n中文\n")
	writeTestSubtitle(t, b, "1\n00:00:00,000 --> 00:00:02,000\nEnglish\n")
	c.SetSubtitleCandidates([]string{a, b})
	// 溢出菜单条目较多，窗口足够高才能让所有条目都落在可点击区域内。
	tt := ui.NewTester(c.View(), 960, 1000)
	tt.Frame()

	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("字幕延后 0.5 秒"); err != nil {
		t.Fatalf("choose offset forward: %v", err)
	}
	if c.SubtitleOffset() != -500 || c.osd.Peek() != "字幕延迟 +0.5 秒" {
		t.Fatalf("menu offset forward: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	items := tt.Menu()
	if !contains(items, "切换同目录字幕") || !contains(items, "字幕提前 0.5 秒") ||
		!contains(items, "字幕延后 0.5 秒") || !contains(items, "重置字幕延迟（延迟 +0.5 秒）") {
		t.Errorf("context menu missing subtitle items: %v", items)
	}
	if err := tt.ChooseMenuItem("切换同目录字幕"); err != nil {
		t.Fatalf("choose cycle subtitle: %v", err)
	}
	if c.subtitlePath != a || c.osd.Peek() != "已切换字幕：demo.zh.srt" {
		t.Fatalf("menu cycle subtitle: path=%q osd=%q", c.subtitlePath, c.osd.Peek())
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("重置字幕延迟（延迟 +0.5 秒）"); err != nil {
		t.Fatalf("choose reset offset: %v", err)
	}
	if c.SubtitleOffset() != 0 || c.osd.Peek() != "字幕延迟已重置" {
		t.Fatalf("menu reset offset: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}

	// ⋯ 溢出菜单同样接入新字幕项。
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click more: %v", err)
	}
	if !tt.HasText("切换同目录字幕") || !tt.HasText("字幕提前 0.5 秒") ||
		!tt.HasText("字幕延后 0.5 秒") || !tt.HasText("重置字幕延迟") {
		t.Errorf("overflow menu missing subtitle items: %v", tt.Texts())
	}
	if err := tt.Click("字幕提前 0.5 秒"); err != nil {
		t.Fatalf("click overflow offset back: %v", err)
	}
	if c.SubtitleOffset() != 500 {
		t.Errorf("overflow offset back: %d", c.SubtitleOffset())
	}

	// 画布中键重置字幕延迟。
	tt.PressButton(ui.Point{X: 300, Y: 250}, 2, 1)
	tt.ReleaseButton(ui.Point{X: 300, Y: 250}, 2)
	if c.SubtitleOffset() != 0 || c.osd.Peek() != "字幕延迟已重置" {
		t.Errorf("middle click reset: offset=%d osd=%q", c.SubtitleOffset(), c.osd.Peek())
	}
}

// 未加载字幕时按 N 不触发文件对话框，给出可见提示；runMenu 复用同一分发。
func TestCycleSubtitleWithoutCandidates(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	c.dispatch("cycle-subtitle")
	if !strings.Contains(c.osd.Peek(), "没有匹配字幕") {
		t.Errorf("OSD = %q", c.osd.Peek())
	}
	c.runMenu(domain.MenuOffsetBack)
	if c.SubtitleOffset() != domain.SubtitleOffsetStepMs {
		t.Errorf("runMenu(MenuOffsetBack) = %d", c.SubtitleOffset())
	}
	c.runMenu(domain.MenuOffsetReset)
	if c.SubtitleOffset() != 0 {
		t.Errorf("runMenu(MenuOffsetReset) = %d", c.SubtitleOffset())
	}
}
