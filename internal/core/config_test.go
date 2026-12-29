package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigByteLevelSerialization(t *testing.T) {
	// 冻结的 Rust serde_json pretty 输出（struct 字段声明顺序，BTreeMap 键字典序，不转义 <>&）。
	// 这是字节级往返的黄金目标：Go 输出必须逐字节相同。
	want := `{
  "recent_files": [],
  "recent_limit": 20,
  "check_associations": true,
  "aggressive_default": true,
  "check_updates": true,
  "close_to_tray": true,
  "associations_claimed": false,
  "window_pos": null,
  "last_page": "dashboard",
  "shortcut_overrides": {},
  "assoc_backup": {},
  "theme": "dark",
  "tool_data": {}
}`
	c := DefaultConfig()
	got, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(got) != want {
		t.Errorf("默认配置字节不一致:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestToleratesMissingFields(t *testing.T) {
	c, err := Parse(`{"theme": "light"}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if c.Theme != ThemeLight {
		t.Errorf("theme = %q, want light", c.Theme)
	}
	if c.RecentLimit != 20 {
		t.Errorf("recent_limit = %d, want 20", c.RecentLimit)
	}
	if c.AssociationsClaimed {
		t.Error("associations_claimed should be false")
	}
	if len(c.ShortcutOverrides) != 0 {
		t.Errorf("shortcut_overrides should be empty, got %v", c.ShortcutOverrides)
	}
	if len(c.ToolData) != 0 {
		t.Errorf("tool_data should be empty, got %v", c.ToolData)
	}
}

func TestAddRecent(t *testing.T) {
	c := DefaultConfig()
	c.RecentLimit = 3
	for _, p := range []string{"C:/a.png", "C:/b.png", "C:/c.png", "C:/d.png"} {
		c.AddRecent(p)
	}
	// Windows 上 filepath.IsAbs("C:/a.png") 为 true；测试在 Windows 跑。
	want1 := []string{"C:/d.png", "C:/c.png", "C:/b.png"}
	if !reflect.DeepEqual(c.RecentFiles, want1) {
		t.Errorf("after 4 adds: got %v, want %v", c.RecentFiles, want1)
	}
	c.AddRecent("C:/c.png")
	want2 := []string{"C:/c.png", "C:/d.png", "C:/b.png"}
	if !reflect.DeepEqual(c.RecentFiles, want2) {
		t.Errorf("after dupe: got %v, want %v", c.RecentFiles, want2)
	}
}

func TestCorruptedRecentsDropped(t *testing.T) {
	c := DefaultConfig()
	c.RecentFiles = []string{"C:/ok.png", "C:/bad\uFFFDname.png"}
	c.dropCorruptedRecents()
	want := []string{"C:/ok.png"}
	if !reflect.DeepEqual(c.RecentFiles, want) {
		t.Errorf("got %v, want %v", c.RecentFiles, want)
	}
}

func TestShortcutOverridesScoped(t *testing.T) {
	c := DefaultConfig()
	c.SetOverride("host", "next", "ctrl+right")
	c.SetOverride("images", "next", "j")
	c.SetOverride("images", "prev", "k")

	if v, ok := c.OverrideFor("host", "next"); !ok || v != "ctrl+right" {
		t.Errorf("host.next = %q,%v", v, ok)
	}
	if v, ok := c.OverrideFor("images", "next"); !ok || v != "j" {
		t.Errorf("images.next = %q,%v", v, ok)
	}
	if _, ok := c.OverrideFor("images", "missing"); ok {
		t.Error("images.missing should be absent")
	}
	if !c.HasScopeOverrides("images") || !c.HasScopeOverrides("host") {
		t.Error("both scopes should have overrides")
	}
	if n := c.ClearScopeOverrides("images"); n != 2 {
		t.Errorf("clear images removed %d, want 2", n)
	}
	if c.HasScopeOverrides("images") {
		t.Error("images should be cleared")
	}
	if v, _ := c.OverrideFor("host", "next"); v != "ctrl+right" {
		t.Errorf("host.next after clear images = %q", v)
	}
	if !c.ClearOverride("host", "next") {
		t.Error("clear host.next should return true")
	}
	if c.ClearOverride("host", "next") {
		t.Error("second clear should return false")
	}
}

func TestClearScopeDoesNotMatchLongerPrefix(t *testing.T) {
	c := DefaultConfig()
	c.SetOverride("host", "help", "f1")
	c.SetOverride("hostile", "help", "f2")
	if n := c.ClearScopeOverrides("host"); n != 1 {
		t.Errorf("removed %d, want 1", n)
	}
	if v, _ := c.OverrideFor("hostile", "help"); v != "f2" {
		t.Errorf("hostile.help = %q, want f2", v)
	}
}

func TestMalformedOverridesDropped(t *testing.T) {
	text := `{"shortcut_overrides":{
		"images.next":"j",
		"images.prev":"Ctrl+K",
		"images.first":"ctrl + home",
		"images.last":"",
		"noscopeseperator":"q",
		".empty-scope":"q"
	}}`
	c, err := Parse(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(c.ShortcutOverrides) != 1 {
		t.Errorf("survivors = %v, want 1", c.ShortcutOverrides)
	}
	if v, ok := c.OverrideFor("images", "next"); !ok || v != "j" {
		t.Errorf("images.next = %q,%v", v, ok)
	}
}

func TestLegacyCaptureAndTake(t *testing.T) {
	text := `{"recent_limit":9,"image_fit":false,"viewer_strip":false,"video_loop":true}`
	c, err := Parse(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if c.RecentLimit != 9 {
		t.Errorf("recent_limit = %d, want 9", c.RecentLimit)
	}
	for _, k := range []string{"image_fit", "viewer_strip", "video_loop"} {
		if _, ok := c.TakeLegacy(k); !ok {
			t.Errorf("legacy %q should be captured", k)
		}
		if _, ok := c.TakeLegacy(k); ok {
			t.Errorf("legacy %q should be gone after take", k)
		}
	}
}

func TestRoundtripKeepsEveryField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	c := DefaultConfig()
	c.RecentFiles = []string{"C:/a.png", "C:/中文.png"}
	c.RecentLimit = 7
	c.CheckAssociations = false
	c.AggressiveDefault = false
	c.CheckUpdates = false
	c.CloseToTray = false
	c.AssociationsClaimed = true
	pos := [2]float64{12.5, -3.25}
	c.WindowPos = &pos
	c.LastPage = "images"
	c.ShortcutOverrides = map[string]string{"images.next": "j", "host.help": "f1"}
	c.AssocBackup = map[string]string{".png": "PhotoViewer"}
	c.Theme = ThemeLight
	c.ToolData = map[string]json.RawMessage{
		"images": json.RawMessage(`{"size":[1200.0,800.0],"strip":false,"strip_height":120.0}`),
	}

	if err := c.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file missing: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(matches) != 0 {
		t.Errorf("temp files left behind: %v", matches)
	}

	loaded := LoadFrom(path)
	// Rust 的 assert_eq!(Config::load_from(&path), original) 比较的是解析后的
	// Value 树（serde_json::Value 语义相等），不是 RawMessage 的原始字节。
	// 因此这里比较两边经过同一序列化器的规范输出，而不是 reflect.DeepEqual
	// RawMessage 的空白字节——那会把"缩进不同但语义相同"误判为失败。
	a, err := json.MarshalIndent(loaded, "", "  ")
	if err != nil {
		t.Fatalf("marshal loaded: %v", err)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		t.Fatalf("marshal orig: %v", err)
	}
	if string(a) != string(b) {
		t.Errorf("roundtrip mismatch:\nloaded=%s\norig=%s", a, b)
	}
}

func TestSaveToRejectsOversizedConfig(t *testing.T) {
	c := DefaultConfig()
	c.ToolData = map[string]json.RawMessage{
		"huge": json.RawMessage(`"` + strings.Repeat("x", MaxConfigBytes) + `"`),
	}
	if err := c.SaveTo(filepath.Join(t.TempDir(), "config.json")); err == nil {
		t.Fatal("config exceeding MaxConfigBytes should be rejected")
	}
}
