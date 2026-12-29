// 图片查看器自己的设置行：由工具切片自描述，底座只按通用契约渲染，
// 不认识图片查看器。读写都走 domain.ViewerPrefs（存在 tool_data["images"]），
// 配置落盘由底座统一完成。
package viewer

import (
	"fmt"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// Settings 返回图片查看器当前的设置行。用函数而不是静态切片，
// 保证每次进入工具页的「设置」页签都能读到最新配置值。
func Settings(cfg core.ConfigWithLegacy) []tools.SettingDef {
	p := domain.GetPrefs(cfg)

	boolSetter := func(change func(*domain.ViewerPrefs, bool)) func(*core.ConfigWithLegacy, bool) {
		return func(cfg *core.ConfigWithLegacy, v bool) {
			domain.UpdatePrefs(cfg, func(p *domain.ViewerPrefs) { change(p, v) })
		}
	}
	numberSetter := func(change func(*domain.ViewerPrefs, float64)) func(*core.ConfigWithLegacy, float64) {
		return func(cfg *core.ConfigWithLegacy, v float64) {
			domain.UpdatePrefs(cfg, func(p *domain.ViewerPrefs) { change(p, v) })
		}
	}

	return []tools.SettingDef{
		{
			Key: "single_window", Label: "只在一个窗口内打开",
			Desc: "开启后每次打开图片会复用已有的查看器窗口并替换当前图片；关闭则每次新开窗口。",
			Kind: "toggle", Bool: p.SingleWindow,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.SingleWindow = v }),
		},
		{
			Key: "fit", Label: "默认适应窗口大小",
			Desc: "新打开的图先按窗口显示，而不是 1:1。",
			Kind: "toggle", Bool: p.Fit,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.Fit = v }),
		},
		{
			Key: "strip", Label: "显示缩略图条",
			Desc: "关掉后画布立刻变高。",
			Kind: "toggle", Bool: p.Strip,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.Strip = v }),
		},
		{
			Key: "strip_height", Label: "缩略图条高度",
			Desc: "拖动缩略图条上边缘也会写回同一项。",
			Kind: "number", Number: p.StripHeight,
			Min: domain.StripHeightMin, Max: domain.StripHeightMax, Step: 8,
			OnNumber: numberSetter(func(p *domain.ViewerPrefs, v float64) { p.StripHeight = v }),
		},
		{
			Key: "pathbar", Label: "显示完整地址",
			Desc: "在底栏左侧，点击可复制路径。",
			Kind: "toggle", Bool: p.Pathbar,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.Pathbar = v }),
		},
		{
			Key: "wrap_nav", Label: "翻页循环",
			Desc: "关掉后翻到最后一张停住；幻灯片始终循环。",
			Kind: "toggle", Bool: p.WrapNav,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.WrapNav = v }),
		},
		{
			Key: "ctrl_wheel_zoom", Label: "Ctrl + 滚轮缩放",
			Desc: "关掉后滚轮直接缩放、Ctrl + 滚轮翻页。",
			Kind: "toggle", Bool: p.CtrlWheelZoom,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.CtrlWheelZoom = v }),
		},
		{
			Key: "slide_interval", Label: "幻灯片间隔",
			Desc: fmt.Sprintf("当前：%d 秒。右键菜单「播放间隔」也可切换。", p.SlideInterval),
			Kind: "action", ActionLabel: fmt.Sprintf("%d 秒", p.SlideInterval),
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.ViewerPrefs) {
					p.SlideInterval = domain.NextSlideInterval(p.SlideInterval)
				})
			},
		},
		{
			Key: "slide_shuffle", Label: "幻灯片随机顺序",
			Desc: "播放幻灯片时随机翻页，不按文件顺序。",
			Kind: "toggle", Bool: p.SlideShuffle,
			OnBool: boolSetter(func(p *domain.ViewerPrefs, v bool) { p.SlideShuffle = v }),
		},
		{
			Key: "viewer_size_reset", Label: "窗口尺寸",
			Desc: "清掉记住的窗口位置与尺寸，下次开窗重新按默认摆放。",
			Kind: "action", ActionLabel: "重置",
			ResetWindowGeometry: true,
			OnAction: func(cfg *core.ConfigWithLegacy) {
				domain.UpdatePrefs(cfg, func(p *domain.ViewerPrefs) { p.Size = nil; p.Pos = nil })
			},
		},
	}
}
