package shell

import (
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

func TestNavGroupsAndLabels(t *testing.T) {
	reg := tools.BuiltinRegistry()
	g := NavGroups(reg)
	if len(g) != 3 || g[0].Title != "工作台" || g[2].Title != "系统" {
		t.Errorf("groups = %+v", g)
	}
	// 工具组来自注册表：images + video 两个条目，新增工具会自动出现。
	if len(g[1].Pages) != 2 || PageLabel(g[1].Pages[0], reg) != "图片查看器" {
		t.Errorf("tool group = %+v", g[1].Pages)
	}
	// 系统组只留设置：快捷键与文件关联都在工具页自己的页签里，不在系统里。
	if len(g[2].Pages) != 1 || g[2].Pages[0] != PageSettings {
		t.Errorf("system group = %+v, want only settings", g[2].Pages)
	}
	if ToolPage("images") != Page("tool:images") {
		t.Error("ToolPage mapping wrong")
	}
	if id, ok := ToolPageID(Page("tool:video")); !ok || id != "video" {
		t.Errorf("ToolPageID = %q,%v", id, ok)
	}
	if !Enabled(Page("tool:images"), reg) || Enabled(Page("tool:video"), reg) {
		t.Error("enabled flags should come from registry")
	}
	if RestorePage(core.ConfigWithLegacy{}, reg) != PageDashboard {
		t.Error("empty last_page should restore dashboard")
	}
	// 配置指向已禁用工具时回退仪表盘。
	cfg := core.DefaultConfig()
	cfg.LastPage = string(ToolPage("video"))
	if RestorePage(cfg, reg) != PageDashboard {
		t.Error("disabled tool page should restore dashboard")
	}
}

func TestRecentAddAndTruncate(t *testing.T) {
	cfg := core.DefaultConfig()
	cfg.RecentLimit = 3
	cfg.RecentFiles = []string{"a", "b", "c"}
	got := AddRecent(cfg, "d")
	want := []string{"d", "a", "b"}
	if len(got.RecentFiles) != 3 || got.RecentFiles[0] != "d" || got.RecentFiles[2] != "b" {
		t.Errorf("recent = %v, want %v", got.RecentFiles, want)
	}
	// 入参未被改。
	if cfg.RecentFiles[0] != "a" {
		t.Error("AddRecent mutated input")
	}

	// 去重：再加已存在的 a，提到首位且长度不变。
	got2 := AddRecent(got, "a")
	if got2.RecentFiles[0] != "a" || len(got2.RecentFiles) != 3 {
		t.Errorf("dedup = %v", got2.RecentFiles)
	}
}

func TestClaimStats(t *testing.T) {
	reg := tools.BuiltinRegistry()
	exts := map[string]string{
		".png": "VLite.Image", ".jpg": "Other", ".gif": "VLite.Image",
	}
	taken, total := ClaimStats(exts, reg)
	if want := len(reg.ClaimableExtensions()); taken != 2 || total != want {
		t.Errorf("claim = %d/%d, want 2/%d", taken, total, want)
	}
}

func TestThemeToggleAndReset(t *testing.T) {
	cfg := core.DefaultConfig()
	if cfg.Theme != core.ThemeDark {
		t.Fatalf("default theme = %s", cfg.Theme)
	}
	cfg = SetTheme(cfg, core.ThemeLight)
	if cfg.Theme != core.ThemeLight {
		t.Error("theme not changed")
	}
	cfg = SetTheme(cfg, "bogus")
	if cfg.Theme != core.ThemeLight {
		t.Error("invalid theme should be ignored")
	}

	cfg.CheckAssociations = false
	cfg = SetToggle(cfg, "check_associations", true)
	if !ToggleValue(cfg, "check_associations") {
		t.Error("toggle not set")
	}
	cfg.CheckUpdates = false
	cfg = SetToggle(cfg, "check_updates", true)
	if !ToggleValue(cfg, "check_updates") {
		t.Error("check_updates toggle not set")
	}
	cfg.CloseToTray = false
	cfg = SetToggle(cfg, "close_to_tray", true)
	if !ToggleValue(cfg, "close_to_tray") {
		t.Error("close_to_tray toggle not set")
	}

	cfg.ShortcutOverrides = map[string]string{"images.next": "j"}
	cfg = Reset(cfg, ResetShortcuts)
	if len(cfg.ShortcutOverrides) != 0 {
		t.Error("shortcuts not reset")
	}
}
