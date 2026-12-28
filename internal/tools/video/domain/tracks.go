// Package domain 的音轨/字幕轨道展示名（纯逻辑，不依赖 COM 或 MyGo）。
package domain

import (
	"path/filepath"
	"strconv"
	"strings"
)

var audioLanguageNames = map[string]string{
	"chi": "中文", "zho": "中文", "cmn": "中文", "zh": "中文",
	"eng": "英语", "en": "英语",
	"jpn": "日语", "ja": "日语",
	"kor": "韩语", "ko": "韩语",
	"fra": "法语", "fre": "法语", "fr": "法语",
	"deu": "德语", "ger": "德语", "de": "德语",
	"spa": "西班牙语", "es": "西班牙语",
	"rus": "俄语", "ru": "俄语",
	"und": "未知语言",
}

// AudioTrackLabel 生成音轨菜单项文案：优先流名称，其次语言，最后序号。
func AudioTrackLabel(name, lang string, index int) string {
	label := strings.TrimSpace(name)
	langText := LanguageLabel(lang)
	if label != "" && langText != "" && !strings.Contains(label, langText) {
		label += "（" + langText + "）"
	}
	if label == "" {
		label = langText
	}
	if label == "" {
		label = "默认音轨"
	}
	return label + " · " + strconv.Itoa(index+1)
}

// LanguageLabel 把 ISO 639-2/1 语言码转成中文展示名；已是中文或空时原样返回。
func LanguageLabel(lang string) string {
	s := strings.TrimSpace(lang)
	if s == "" {
		return ""
	}
	low := strings.ToLower(strings.SplitN(s, "-", 2)[0])
	if name, ok := audioLanguageNames[low]; ok {
		return name
	}
	return s
}

// SubtitleTrackLabel 生成外挂字幕菜单项文案：去掉扩展名，保留语言后缀。
func SubtitleTrackLabel(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// EmbeddedSubtitleTrackLabel 生成内嵌字幕轨文案，明确标注由系统渲染。
func EmbeddedSubtitleTrackLabel(name, lang string, index int) string {
	suffix := " · " + strconv.Itoa(index+1)
	base := strings.TrimSuffix(AudioTrackLabel(name, lang, index), suffix)
	return "内嵌 " + base + "（系统渲染）" + suffix
}
