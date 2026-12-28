// 外挂字幕的显示样式预设（纯逻辑，UI 按预设选择字体颜色/底板/位置）。
package domain

import "strings"

const SubtitleStyleMax = 2

// 字幕色彩预设（"" 表示跟随样式预设或 ASS 文件自带的颜色）。
const (
	SubtitleColorAuto   = ""
	SubtitleColorWhite  = "#FFFFFF"
	SubtitleColorYellow = "#FFE678"
	SubtitleColorCyan   = "#7CE8FF"
	SubtitleColorPink   = "#FF9EC4"
)

var subtitleColorCycle = []string{
	SubtitleColorAuto, SubtitleColorWhite, SubtitleColorYellow, SubtitleColorCyan, SubtitleColorPink,
}

var subtitleColorNames = map[string]string{
	SubtitleColorAuto:   "跟随样式",
	SubtitleColorWhite:  "纯白",
	SubtitleColorYellow: "影院黄",
	SubtitleColorCyan:   "青蓝",
	SubtitleColorPink:   "柔粉",
}

// NextSubtitleColor 循环切换字幕颜色预设；非预设值回到默认。
func NextSubtitleColor(cur string) string {
	for i, v := range subtitleColorCycle {
		if strings.EqualFold(v, cur) {
			return subtitleColorCycle[(i+1)%len(subtitleColorCycle)]
		}
	}
	return subtitleColorCycle[0]
}

// SubtitleColorLabel 返回字幕颜色的展示名。
func SubtitleColorLabel(cur string) string {
	if name, ok := subtitleColorNames[strings.ToUpper(cur)]; ok {
		return name
	}
	return "自定义"
}

// SubtitleColorDesc 返回设置行说明。
func SubtitleColorDesc(cur string) string {
	if cur == SubtitleColorAuto {
		return "当前：跟随样式预设与 ASS 文件颜色。点击切换到纯白。"
	}
	return "当前：" + SubtitleColorLabel(cur) + "（覆盖字幕预设与 ASS 颜色）。点击切换下一色。"
}

// 字幕位置：底部 / 顶部 / 高对比上移。
const (
	SubtitlePosBottom = 0
	SubtitlePosTop    = 1
	SubtitlePosRaised = 2
)

func ClampSubtitlePosition(v int) int {
	if v < SubtitlePosBottom || v > SubtitlePosRaised {
		return SubtitlePosBottom
	}
	return v
}

func NextSubtitlePosition(v int) int {
	return (ClampSubtitlePosition(v) + 1) % (SubtitlePosRaised + 1)
}

func SubtitlePositionLabel(v int) string {
	switch ClampSubtitlePosition(v) {
	case SubtitlePosTop:
		return "顶部"
	case SubtitlePosRaised:
		return "上移避让"
	default:
		return "底部"
	}
}

func SubtitlePositionDesc(v int) string {
	switch ClampSubtitlePosition(v) {
	case SubtitlePosTop:
		return "当前：字幕贴在画面顶部，适合底部有台标的片源。点击切换到上移避让。"
	case SubtitlePosRaised:
		return "当前：字幕上移避开传输控件。点击切换到底部。"
	default:
		return "当前：字幕在画面底部。点击切换到顶部。"
	}
}

// 字幕字号档位：1=小，2=中，3=大（与 VideoPrefs.SubtitleSize 一致）。
func NextSubtitleSize(size int) int {
	if size < 1 || size > 3 {
		return 2
	}
	return size%3 + 1
}

func SubtitleSizeLabel(size int) string {
	switch size {
	case 1:
		return "小"
	case 3:
		return "大"
	default:
		return "中"
	}
}

// 字幕描边强度：0=无，1=细（1px），2=粗（2px）。
const SubtitleOutlineMax = 2

func ClampSubtitleOutline(v int) int {
	if v < 0 || v > SubtitleOutlineMax {
		return 1
	}
	return v
}

func NextSubtitleOutline(v int) int {
	return (ClampSubtitleOutline(v) + 1) % (SubtitleOutlineMax + 1)
}

func SubtitleOutlineLabel(v int) string {
	switch ClampSubtitleOutline(v) {
	case 0:
		return "无"
	case 2:
		return "粗"
	default:
		return "细"
	}
}

func SubtitleOutlineDesc(v int) string {
	switch ClampSubtitleOutline(v) {
	case 0:
		return "当前：不加文字描边，仅用底板。点击切换到细描边。"
	case 2:
		return "当前：2px 文字描边，适合亮背景。点击切换到无。"
	default:
		return "当前：1px 文字描边。点击切换到粗描边。"
	}
}

// ClampSubtitleStyle 把越界样式夹回 0..2。
func ClampSubtitleStyle(style int) int {
	if style < 0 {
		return 0
	}
	if style > SubtitleStyleMax {
		return SubtitleStyleMax
	}
	return style
}

// NextSubtitleStyle 循环切换字幕样式。
func NextSubtitleStyle(style int) int {
	return (ClampSubtitleStyle(style) + 1) % (SubtitleStyleMax + 1)
}

// SubtitleStyleLabel 返回设置按钮上显示的当前样式名。
func SubtitleStyleLabel(style int) string {
	switch ClampSubtitleStyle(style) {
	case 1:
		return "影院黄字"
	case 2:
		return "高对比"
	default:
		return "经典白字"
	}
}

// SubtitleStyleDesc 返回设置行说明。
func SubtitleStyleDesc(style int) string {
	switch ClampSubtitleStyle(style) {
	case 1:
		return "当前：暖黄字 + 深色底板，适合暗色电影画面。点击切换到高对比。"
	case 2:
		return "当前：亮白字 + 实黑底板且上移，避免遮挡传输控件。点击切换到经典白字。"
	default:
		return "当前：白字 + 半透明黑底，底部居中。点击切换到影院黄字。"
	}
}
