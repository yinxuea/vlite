// Package shell 是 VLite Go 版的底座主窗口：侧边导航 + 仪表盘 / 最近 /
// 集成 / 设置 / 工具页。这里放可无窗口单测的状态与纯逻辑，视图在 view.go。
package shell

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

// Page 是主窗口页面 id。
type Page string

const (
	PageDashboard   Page = "dashboard"
	PageRecent      Page = "recent"
	PageToolImages  Page = "images"
	PageToolVideo   Page = "video"
	PageSettings    Page = "settings"
	PageIntegration Page = "integration"
)

// ToolPage 把工具 id 映射成导航页 id；新工具注册后自动获得一个工具页。
func ToolPage(toolID string) Page { return Page("tool:" + toolID) }

// ToolPageID 解析工具页 id，非工具页返回 ok=false。
func ToolPageID(p Page) (string, bool) {
	if strings.HasPrefix(string(p), "tool:") {
		return strings.TrimPrefix(string(p), "tool:"), true
	}
	return "", false
}

// HostSection 标识设置页定位到的分区，供 F1 打开快捷键设置时直达主界面分区。
type HostSection string

const (
	HostSectionGeneral HostSection = "general"
	HostSectionHost    HostSection = "host"
)

// State 是底座窗口的可测试状态。
type State struct {
	Page       Page
	Config     core.ConfigWithLegacy
	Extensions map[string]string // ext → 当前默认 ProgID（由平台查询填入）
}

// NavGroup 是侧边栏的一个分组。
type NavGroup struct {
	Title string
	Pages []Page
}

// NavGroups 对应 Rust dashboard.rs::nav_groups 的三组：工作台 / 工具 / 系统。
// 工具组由注册表生成：加一个 Tool 就多一个入口，不必改这里；禁用工具也列出，
// 让旧快捷方式指向的工具仍有可见提示。
// 每个工具的「快捷键 / 文件关联」都在工具页自己的页签里，系统组只留设置。
func NavGroups(reg *tools.Registry) []NavGroup {
	tools := []Page{}
	for _, t := range reg.All() {
		tools = append(tools, ToolPage(t.ID))
	}
	return []NavGroup{
		{"工作台", []Page{PageDashboard, PageRecent}},
		{"工具", tools},
		{"系统", []Page{PageSettings}},
	}
}

// ToolTab 是工具页内的页签：入口 / 快捷键 / 文件关联 / 设置（都在工具内部，不在系统里）。
type ToolTab string

const (
	ToolTabEntry       ToolTab = "entry"
	ToolTabShortcuts   ToolTab = "shortcuts"
	ToolTabIntegration ToolTab = "integration"
	ToolTabSettings    ToolTab = "settings"
)

// PageLabel 是页面在导航/标题里的显示名。工具页的名字从注册表读。
func PageLabel(p Page, reg *tools.Registry) string {
	switch p {
	case PageDashboard:
		return "工作台"
	case PageRecent:
		return "最近文件"
	case PageSettings:
		return "设置"
	case PageIntegration:
		return "文件关联"
	}
	if id, ok := ToolPageID(p); ok {
		if t, found := reg.ByID(id); found {
			return t.Name
		}
		return id
	}
	return string(p)
}

// PageIndex 用于稳定排序/测试。
func PageIndex(p Page) int {
	order := []Page{PageDashboard, PageRecent, PageSettings, PageIntegration}
	for i, x := range order {
		if x == p {
			return i
		}
	}
	if _, ok := ToolPageID(p); ok {
		return len(order)
	}
	return len(order) + 1
}

// Enabled 表示工具页对应的工具是否在当前构建启用。
func Enabled(p Page, reg *tools.Registry) bool {
	id, ok := ToolPageID(p)
	if !ok {
		return false
	}
	if t, found := reg.ByID(id); found {
		return t.Enabled
	}
	return false
}

// ToolForPage 返回工具页对应的 Tool 描述，非工具页返回 ok=false。
func ToolForPage(p Page, reg *tools.Registry) (tools.Tool, bool) {
	id, ok := ToolPageID(p)
	if !ok {
		return tools.Tool{}, false
	}
	return reg.ByID(id)
}

// ClaimStats 返回 (已接管数, 可接管总数)。claimable 由注册表提供（不带点扩展名），
// 比对配置里记录的 ProgID：任意已启用工具声明的 ProgID 都算接管。
func ClaimStats(extensions map[string]string, reg *tools.Registry) (int, int) {
	claimable := reg.ClaimableExtensions()
	progs := map[string]bool{}
	for _, t := range reg.Enabled() {
		progs[t.ProgID] = true
	}
	taken := 0
	for _, ext := range claimable {
		if prog, ok := extensions["."+ext]; ok && progs[prog] {
			taken++
		}
	}
	return taken, len(claimable)
}

// RecentSorted 返回按修改/访问顺序展示的最近文件（保持配置里的顺序，去重）。
// Rust 用 recent_files 数组顺序，这里只做去重与截断对齐 RecentLimit。
func RecentSorted(cfg core.ConfigWithLegacy) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(cfg.RecentFiles))
	for _, f := range cfg.RecentFiles {
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	limit := cfg.RecentLimit
	if limit <= 0 {
		limit = 20
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// AddRecent 把 path 放到最近文件首位，返回更新后的 Config（不改入参）。
func AddRecent(cfg core.ConfigWithLegacy, path string) core.ConfigWithLegacy {
	list := []string{path}
	for _, f := range cfg.RecentFiles {
		if f != path {
			list = append(list, f)
		}
	}
	limit := cfg.RecentLimit
	if limit <= 0 {
		limit = 20
	}
	if len(list) > limit {
		list = list[:limit]
	}
	cfg.RecentFiles = list
	return cfg
}

// SortedExts 按字典序返回扩展名列表（集成页稳定显示用）。
func SortedExts(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SetTheme 返回切换主题后的配置（不改入参）。
func SetTheme(cfg core.ConfigWithLegacy, theme core.ThemeKind) core.ConfigWithLegacy {
	if theme != core.ThemeLight && theme != core.ThemeDark {
		return cfg
	}
	cfg.Theme = theme
	return cfg
}

// SetToggle 设置宿主开关（check_associations / aggressive_default / check_updates / close_to_tray）。
func SetToggle(cfg core.ConfigWithLegacy, key string, on bool) core.ConfigWithLegacy {
	switch key {
	case "check_associations":
		cfg.CheckAssociations = on
	case "aggressive_default":
		cfg.AggressiveDefault = on
	case "check_updates":
		cfg.CheckUpdates = on
	case "close_to_tray":
		cfg.CloseToTray = on
	}
	return cfg
}

// ToggleValue 读取宿主启动开关当前值。
func ToggleValue(cfg core.ConfigWithLegacy, key string) bool {
	switch key {
	case "check_associations":
		return cfg.CheckAssociations
	case "aggressive_default":
		return cfg.AggressiveDefault
	case "check_updates":
		return cfg.CheckUpdates
	case "close_to_tray":
		return cfg.CloseToTray
	}
	return false
}

// ResetKey 是设置页"重置"项要清除的键。
type ResetKey string

const (
	ResetRecents      ResetKey = "recents"
	ResetShortcuts    ResetKey = "shortcuts"
	ResetToolData     ResetKey = "tool_data"
	ResetAssociations ResetKey = "associations"
)

// Reset 返回执行某个重置项后的配置（不改入参）。
func Reset(cfg core.ConfigWithLegacy, key ResetKey) core.ConfigWithLegacy {
	switch key {
	case ResetRecents:
		cfg.RecentFiles = []string{}
	case ResetShortcuts:
		cfg.ShortcutOverrides = map[string]string{}
	case ResetToolData:
		cfg.ToolData = map[string]json.RawMessage{}
	case ResetAssociations:
		cfg.AssociationsClaimed = false
		cfg.AssocBackup = map[string]string{}
	}
	return cfg
}

// RestorePage 把配置里的 last_page 还原成合法 Page；未知值回仪表盘。
// 工具页必须是注册表里真实存在的工具，避免配置残留指向已移除的工具。
func RestorePage(cfg core.ConfigWithLegacy, reg *tools.Registry) Page {
	p := Page(cfg.LastPage)
	switch p {
	case PageDashboard, PageRecent, PageSettings:
		return p
	case PageIntegration:
		// 旧配置的独立文件关联页已并入工具页签，回退到第一个启用工具的工具页。
		if enabled := reg.Enabled(); len(enabled) > 0 {
			return ToolPage(enabled[0].ID)
		}
		return PageDashboard
	}
	if t, ok := ToolForPage(p, reg); ok && t.Enabled {
		return p
	}
	return PageDashboard
}
