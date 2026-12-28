// Package domain 的截图命名与时间格式化：对应 Rust player/capture.rs 的命名规则。
package domain

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// 截图命名模板枚举，与 VideoPrefs.CaptureNameTemplate（JSON capture_name_template）一致。
const (
	CaptureNameDefault = 0 // <视频名>_<hh-mm-ss>.<ext>
	CaptureNameDate    = 1 // <yyyy-mm-dd>_<视频名>_<hh-mm-ss>.<ext>
	CaptureNameSeq     = 2 // <视频名>_shot-<001>.<ext>
	captureNameMax     = CaptureNameSeq
	maxCaptureSeq      = 9999
)

// ClampCaptureNameTemplate 把越界模板夹回 0..2。
func ClampCaptureNameTemplate(t int) int {
	if t < CaptureNameDefault {
		return CaptureNameDefault
	}
	if t > captureNameMax {
		return captureNameMax
	}
	return t
}

// NextCaptureNameTemplate 循环切换截图命名模板。
func NextCaptureNameTemplate(t int) int {
	return (ClampCaptureNameTemplate(t) + 1) % (captureNameMax + 1)
}

// CaptureNameLabel 返回设置按钮上的当前模板名。
func CaptureNameLabel(t int) string {
	switch ClampCaptureNameTemplate(t) {
	case CaptureNameDate:
		return "日期前缀"
	case CaptureNameSeq:
		return "序号递增"
	default:
		return "时间后缀"
	}
}

// CaptureNameDesc 返回设置行说明。
func CaptureNameDesc(t int) string {
	switch ClampCaptureNameTemplate(t) {
	case CaptureNameDate:
		return "当前：<日期>_<视频名>_<hh-mm-ss>。点击切换到序号递增。"
	case CaptureNameSeq:
		return "当前：<视频名>_shot-<001>，自动跳过已存在文件。点击切换到时间后缀。"
	default:
		return "当前：<视频名>_<hh-mm-ss>，重名追加 -2/-3。点击切换到日期前缀。"
	}
}

// FrameFileNameTemplate 按命名模板、格式与目录已有文件生成不冲突的截图路径。
// 只做纯路径计算，不写盘；exists 为 nil 时不做冲突检查。
func FrameFileNameTemplate(dir, stem string, at float64, template, format int, exists func(string) bool) string {
	tpl := ClampCaptureNameTemplate(template)
	ext := CaptureFormatExt(format)
	var base string
	switch tpl {
	case CaptureNameDate:
		base = fmt.Sprintf("%s_%s_%s", time.Now().Format("2006-01-02"), stem, Stamp(at))
	case CaptureNameSeq:
		for n := 1; n <= maxCaptureSeq; n++ {
			candidate := filepath.Join(dir, fmt.Sprintf("%s_shot-%03d%s", stem, n, ext))
			if exists == nil || !exists(candidate) {
				return candidate
			}
		}
		base = fmt.Sprintf("%s_shot-%s", stem, Stamp(at))
	default:
		base = fmt.Sprintf("%s_%s", stem, Stamp(at))
	}
	candidate := filepath.Join(dir, base+ext)
	for n := 2; exists != nil && exists(candidate); n++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, n, ext))
	}
	return candidate
}

// FrameName 生成截图文件名 `<视频名>_<hh-mm-ss>.png`（同名时追加 -2、-3）。
// 只做纯路径计算，不写盘；调用方负责编码 PNG 与落盘。
func FrameName(dir, stem string, at float64, exists func(string) bool) string {
	base := fmt.Sprintf("%s_%s", stem, Stamp(at))
	candidate := filepath.Join(dir, base+".png")
	for n := 2; exists != nil && exists(candidate); n++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s-%d.png", base, n))
	}
	return candidate
}

// Stamp 把媒体时间（秒）转成文件名安全的 hh-mm-ss。
func Stamp(seconds float64) string {
	total := uint64(0)
	if seconds > 0 && seconds == seconds { // 排除 NaN、负值与 +Inf 溢出
		if seconds < 1e12 {
			total = uint64(seconds)
		}
	}
	return fmt.Sprintf("%02d-%02d-%02d", total/3600, total/60%60, total%60)
}

// Clock 把时长格式化为 mm:ss（超过一小时为 h:mm:ss）。
func Clock(seconds float64) string {
	total := int(seconds)
	if total < 0 {
		total = 0
	}
	h, m, s := total/3600, total/60%60, total%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// Stem 返回文件名去掉扩展名后的部分，供截图命名用。
func Stem(path string) string {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); ext != "" {
		return strings.TrimSuffix(base, ext)
	}
	return base
}
