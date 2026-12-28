// Package host 的工具注册表：工具元数据的单一权威。
// 底座导航、CLI 路由、文件关联、文件选择框都读这里，加新工具只登记一条 Tool。
package tools

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/yinxuea/vlite-go/internal/core"
)

// Opener 是工具打开文件时的开窗动作，由各工具切片实现、宿主按 toolID 分发。
type Opener func(path string)

// ShortcutDef 是一条工具自描述的快捷键（与 Rust vlite-tool-api::ShortcutDef 对齐）。
// 工具在 descriptor 里声明，底座据此渲染工具页的「快捷键」页签，不认识具体工具。
type ShortcutDef struct {
	Action string // 动作 id，唯一
	Keys   string // 用 | 分隔的等价键，如 "left|up|pageup"
	Label  string // 显示名
}

// PrettyKeys 把键位串转成展示文本：left|up|pageup → ← / ↑ / PgUp。
func PrettyKeys(s string) string {
	names := map[string]string{
		"left": "←", "up": "↑", "right": "→", "down": "↓",
		"pageup": "PgUp", "pagedown": "PgDn", "escape": "Esc",
		"space": "Space", "ctrl": "Ctrl", "alt": "Alt", "shift": "Shift",
	}
	var parts []string
	for _, chord := range strings.Split(s, "|") {
		chord = strings.TrimSpace(chord)
		if chord == "" {
			continue
		}
		segs := strings.Split(chord, "+")
		for i, seg := range segs {
			low := strings.ToLower(strings.TrimSpace(seg))
			if pretty, ok := names[low]; ok {
				segs[i] = pretty
			} else if len(low) == 1 {
				segs[i] = strings.ToUpper(low)
			} else if strings.HasPrefix(low, "f") && len(low) <= 3 {
				segs[i] = strings.ToUpper(low)
			} else {
				segs[i] = seg
			}
		}
		parts = append(parts, strings.Join(segs, "+"))
	}
	return strings.Join(parts, " / ")
}

// SettingDef 是一条工具自描述的设置项（与 Rust vlite-tool-api::ToolSetting 对齐）。
// 工具在自己的切片里声明，底座按工具 id 渲染到工具页的「设置」页签，
// 不认识任何具体工具；读写回调直接操作传入的 Config，工具私有数据仍在 ToolData 下。
type SettingDef struct {
	Key   string // 稳定标识，页内唯一
	Label string // 设置行标题
	Desc  string // 说明文本
	Kind  string // "toggle" / "number" / "action" / "note"（纯说明行，无控件）
	Bool  bool   // Kind=="toggle" 时的当前值
	// Number 是 Kind=="number" 时的当前值；Min/Max 为范围，Step 为步进（<=0 时按 1 处理）。
	Number, Min, Max, Step float64
	ActionLabel            string // Kind=="action" 时按钮文字
	// ResetWindowGeometry 为 true 时，底座在 OnAction 之后清掉该工具的窗口几何记忆
	// （几何存储归底座所有，工具切片不 import 底座）。
	ResetWindowGeometry bool
	// OnBool / OnNumber / OnAction 由工具切片提供：底座只负责调用并落盘。
	OnBool   func(cfg *core.ConfigWithLegacy, v bool)
	OnNumber func(cfg *core.ConfigWithLegacy, v float64)
	OnAction func(cfg *core.ConfigWithLegacy)
}

// Tool 是一个工具的静态描述。Extensions 带前导点（".png"），与 mygo.json、
// SetOpenFileExtensions 的写法一致。
type Tool struct {
	ID         string
	Name       string        // 底座导航与禁用提示里的显示名
	ProgID     string        // 文件关联 ProgID
	Aliases    []string      // CLI 别名：--view / view / images
	Extensions []string      // 带点扩展名
	Enabled    bool          // 当前构建是否实现
	Summary    string        // 底座卡片的一句话说明
	Shortcuts  []ShortcutDef // 工具自描述的快捷键（工具页「快捷键」页签读它）
	// Settings 按当前 Config 生成设置行：工具页的「设置」页签读它。
	// 用函数而不是静态切片，保证每次进入页面拿到的是最新值。
	Settings func(cfg core.ConfigWithLegacy) []SettingDef
}

// CanOpen 判断工具能否打开该路径（只看扩展名，不做 IO）。
func (t Tool) CanOpen(path string) bool {
	if !t.Enabled {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range t.Extensions {
		if strings.ToLower(e) == ext {
			return true
		}
	}
	return false
}

// Registry 是有序的工具集合，顺序即底座侧栏与工具卡片的展示顺序。
type Registry struct {
	tools []Tool
}

// NewRegistry 用给定工具建注册表（复制切片，避免外部改动）。
func NewRegistry(tools ...Tool) *Registry {
	return &Registry{tools: append([]Tool(nil), tools...)}
}

// BuiltinRegistry 返回无切片装配时的兜底工具表（包级 ParseOpenArgs 便捷函数用）。
// 真实装配由 cmd/vlite-go/tools.go 用各工具的 Descriptor 覆盖；这里 video 保留
// 禁用占位，避免 fallback 路径声称能打开一个没有 opener 的类型。
func BuiltinRegistry() *Registry {
	return NewRegistry(ImageDescriptor(), VideoPlaceholder())
}

// ImageDescriptor 是图片查看器的内置条目。host 不依赖 viewer（避免环），
// 因此这里保存一份与 viewer.ImageExts 对齐的元数据；宿主装配时用
// viewer.Descriptor 覆盖它，一致性由 mygo.json 守卫测试保证。
func ImageDescriptor() Tool {
	return Tool{
		ID: "images", Name: "图片查看器", ProgID: "VLite.Image",
		Aliases: []string{"--view", "view", "images"},
		Extensions: []string{
			".png", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff", ".ico", ".webp", ".avif",
		},
		Enabled:   true,
		Summary:   "", // 不显示功能列表式副标题
		Shortcuts: imageShortcuts(),
	}
}

// imageShortcuts 是图片查看器快捷键的镜像表（tools 包不能 import viewer）。
// 一致性由 cmd/vlite-go/tools_test.go 的漂移守卫检查。
func imageShortcuts() []ShortcutDef {
	return []ShortcutDef{
		{"prev", "left|up|pageup", "上一张"},
		{"next", "right|down|pagedown", "下一张"},
		{"first", "home", "第一张"},
		{"last", "end", "最后一张"},
		{"toggle-fit", "f", "适应窗口 ↔ 原始大小"},
		{"fit-window", "0", "适应窗口"},
		{"actual-size", "1", "原始大小（1:1）"},
		{"fit-width", "2", "适应宽度"},
		{"zoom-in", "=|+", "放大"},
		{"zoom-out", "-", "缩小"},
		{"slideshow", "space", "幻灯片播放 / 停止"},
		{"info", "i", "图片信息（尺寸 / EXIF / GPS）"},
		{"histogram", "g", "显示 / 隐藏直方图"},
		{"strip", "t", "缩略图条显示 / 隐藏"},
		{"pathbar", "p", "地址显示 / 隐藏"},
		{"fullscreen", "f11", "全屏"},
		{"copy-image", "ctrl+c", "复制图片到剪贴板"},
		{"pick", "alt", "取色开关（点一下切换）"},
		{"copy-color", "c", "复制当前取到的颜色（取色时）"},
		{"help", "?|h", "快捷键帮助"},
		{"close", "ctrl+w", "关闭窗口"},
		{"escape", "escape", "逐层退出（菜单 → 信息 → 帮助 → 全屏）"},
	}
}

// VideoPlaceholder 返回视频工具的禁用占位条目，仅供 BuiltinRegistry 兜底使用，
// 避免 fallback 路径声称能打开一个没有 opener 的类型。正式装配由 cmd/vlite-go/tools.go
// 用 video.Descriptor() 覆盖。
func VideoPlaceholder() Tool {
	return Tool{
		ID: "video", Name: "视频播放器", ProgID: "VLite.Video",
		Aliases:    []string{"--play", "play", "video"},
		Extensions: []string{".mp4", ".mkv"},
		Enabled:    false,
		Summary:    "", // 未迁移原因在入口页单独提示，不堆砌功能列表
	}
}

// All 按注册顺序返回全部工具（含禁用项）。返回副本。
func (r *Registry) All() []Tool { return append([]Tool(nil), r.tools...) }

// Enabled 只返回当前构建可用的工具。
func (r *Registry) Enabled() []Tool {
	out := []Tool{}
	for _, t := range r.tools {
		if t.Enabled {
			out = append(out, t)
		}
	}
	return out
}

// ByID 按工具 id 查找（大小写不敏感）。
func (r *Registry) ByID(id string) (Tool, bool) {
	for _, t := range r.tools {
		if strings.EqualFold(t.ID, id) {
			return t, true
		}
	}
	return Tool{}, false
}

// ByCommand 按 ProgID 或 CLI 别名查找，对应 Rust tool_registry::find_by_command。
func (r *Registry) ByCommand(cmd string) (Tool, bool) {
	lower := strings.ToLower(strings.TrimSpace(cmd))
	for _, t := range r.tools {
		if strings.EqualFold(t.ProgID, cmd) {
			return t, true
		}
		for _, a := range t.Aliases {
			if strings.EqualFold(a, lower) {
				return t, true
			}
		}
	}
	return Tool{}, false
}

// ByExtension 找能打开该路径的已启用工具；禁用工具的扩展名不参与推断。
func (r *Registry) ByExtension(path string) (Tool, bool) {
	for _, t := range r.tools {
		if t.CanOpen(path) {
			return t, true
		}
	}
	return Tool{}, false
}

// CanOpen 是否有任一已启用工具能打开该路径。
func (r *Registry) CanOpen(path string) bool {
	_, ok := r.ByExtension(path)
	return ok
}

// ClaimableExtensions 返回已启用工具能接管的扩展名（不带点、去重、字典序）。
// 底座「已接管类型」与一致性测试都读它。
func (r *Registry) ClaimableExtensions() []string {
	seen := map[string]bool{}
	for _, t := range r.tools {
		if !t.Enabled {
			continue
		}
		for _, e := range t.Extensions {
			seen[strings.TrimPrefix(strings.ToLower(e), ".")] = true
		}
	}
	out := make([]string, 0, len(seen))
	for e := range seen {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// OpenFileExtensions 返回带点的扩展名，供 SetOpenFileExtensions 与文件选择框使用。
func (r *Registry) OpenFileExtensions() []string {
	bare := r.ClaimableExtensions()
	out := make([]string, len(bare))
	for i, e := range bare {
		out[i] = "." + e
	}
	return out
}

// KnownToolName 把 ProgID / 别名 / id 翻成显示名，供禁用提示与诊断使用。
func (r *Registry) KnownToolName(cmd string) (string, bool) {
	if t, ok := r.ByCommand(cmd); ok {
		return t.Name, true
	}
	if t, ok := r.ByID(cmd); ok {
		return t.Name, true
	}
	return "", false
}
