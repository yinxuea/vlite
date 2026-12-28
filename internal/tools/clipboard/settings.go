// 剪贴板工具自己的设置行：工具切片自描述，底座通用渲染。
package clipboard

import (
	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

// Settings 返回剪贴板工具当前的设置行；每次进入工具页重新求值。
func Settings(cfg core.ConfigWithLegacy) []tools.SettingDef {
	p := store.LoadPrefs(cfg)
	update := func(cfg *core.ConfigWithLegacy, fn func(*domain.Prefs)) {
		_ = store.UpdatePrefs(cfg, fn)
	}
	return []tools.SettingDef{
		{
			Key: "auto_capture", Label: "自动记录剪贴板变化",
			Desc: "开启后复制任何文本、链接、文件或图片都会自动加入历史；关闭窗口后仍在后台持续记录（托盘可查看与暂停）。",
			Kind: "toggle", Bool: p.AutoCapture,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				update(cfg, func(p *domain.Prefs) { p.AutoCapture = v })
			},
		},
		{
			Key: "auto_start", Label: "开机自动启动（后台常驻）",
			Desc: "开机后静默驻留系统托盘并持续记录剪贴板，不弹窗；按 Alt+V 随时呼出快选小窗。",
			Kind: "toggle", Bool: platform.AutoStartEnabled(),
			OnBool: func(_ *core.ConfigWithLegacy, v bool) {
				_ = platform.SetAutoStart(v)
			},
		},
		{
			Key: "capture_images", Label: "保存图片内容",
			Desc: "图片以 PNG 文件缓存到 VLite 数据目录，可随时复制回剪贴板。",
			Kind: "toggle", Bool: p.CaptureImages,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				update(cfg, func(p *domain.Prefs) { p.CaptureImages = v })
			},
		},
		{
			Key: "always_on_top", Label: "窗口始终置顶",
			Desc: "开启后剪贴板窗口浮在其它窗口之上，方便边工作边粘贴（Ctrl+T 可随时切换）。",
			Kind: "toggle", Bool: p.AlwaysOnTop,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				update(cfg, func(p *domain.Prefs) { p.AlwaysOnTop = v })
			},
		},
		{
			Key: "ignore_sensitive", Label: "忽略疑似密码与密钥",
			Desc: "包含「密码 / token / secret / 私钥」等明显标记的内容不写入历史。",
			Kind: "toggle", Bool: p.IgnoreSensitive,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				update(cfg, func(p *domain.Prefs) { p.IgnoreSensitive = v })
			},
		},
		{
			Key: "max_items", Label: "历史条数上限",
			Desc: "固定条目不会被新记录挤出；范围 10–500 条。",
			Kind: "number", Number: float64(p.MaxItems),
			Min: domain.MaxItemsMin, Max: domain.MaxItemsMax, Step: 10,
			OnNumber: func(cfg *core.ConfigWithLegacy, v float64) {
				update(cfg, func(p *domain.Prefs) { p.MaxItems = int(v) })
			},
		},
		{
			Key: "max_text_chars", Label: "单条文本最大字符数",
			Desc: "超出部分会被截断，防止超大文本占满历史；范围 500–200000。",
			Kind: "number", Number: float64(p.MaxTextChars),
			Min: domain.MaxTextCharsMin, Max: domain.MaxTextMax, Step: 500,
			OnNumber: func(cfg *core.ConfigWithLegacy, v float64) {
				update(cfg, func(p *domain.Prefs) { p.MaxTextChars = int(v) })
			},
		},
		{
			Key: "clear_history", Label: "清空剪贴板历史",
			Desc: "清空全部历史（含固定条目），不会修改系统当前剪贴板内容。",
			Kind: "action", ActionLabel: "清空历史",
			OnAction: func(cfg *core.ConfigWithLegacy) {
				_ = store.ClearHistory(cfg)
				// 设置页拿不到数据目录；残留 PNG 文件在下次剪贴板窗口启动时清理。
			},
		},
		{
			Key: "quick_pick_hotkey", Label: "快选小窗热键",
			Desc: "按热键随时呼出置顶快选小窗，单击条目即复制并关闭；Win+V 由 Windows 占用，故默认 Alt+V。",
			Kind: "action", ActionLabel: domain.HotkeyLabel(p.QuickPickHotkey),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				update(cfg, func(p *domain.Prefs) {
					p.QuickPickHotkey = domain.NextQuickPickHotkey(p.QuickPickHotkey)
				})
			},
		},
		{
			Key: "quick_pick_auto_paste", Label: "快选后自动粘贴到原窗口",
			Desc: "实验性：选中后尽力恢复呼出前的前台窗口并发送 Ctrl+V；可能被 Windows 前台锁拒绝，关闭时只复制回剪贴板。",
			Kind: "toggle", Bool: p.QuickPickAutoPaste,
			OnBool: func(cfg *core.ConfigWithLegacy, v bool) {
				update(cfg, func(p *domain.Prefs) { p.QuickPickAutoPaste = v })
			},
		},
		{
			Key: "privacy_note", Label: "隐私说明",
			Desc: "剪贴板历史只保存在本地 VLite 数据目录（data/ 与 clipboard-images/），不上传网络；密码管理器标记为机密的条目不会由系统通知给监听程序。",
			Kind: "note",
		},
	}
}
