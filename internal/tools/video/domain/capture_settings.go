// Package domain 的截图保存位置与格式纯逻辑：枚举、文案、切换、目标目录与命名，
// 供偏好持久化、设置页与截图落盘共用；不依赖 MyGo 或 Win32。
package domain

import (
	"fmt"
	"os"
	"path/filepath"
)

// 截图保存位置枚举，与 VideoPrefs.CaptureDir（JSON capture_dir）一致。
const (
	CaptureDirVideo    = 0 // 视频所在目录（默认，保持既有行为）
	CaptureDirPictures = 1 // 系统图片文件夹下的 Pictures/VLite
	captureDirMax      = CaptureDirPictures
)

// 截图格式枚举，与 VideoPrefs.CaptureFormat（JSON capture_format）一致。
const (
	CaptureFormatPNG  = 0 // PNG（默认）
	CaptureFormatJPEG = 1 // JPEG（质量 92，扩展名 .jpg）
	captureFormatMax  = CaptureFormatJPEG
)

// CaptureJPEGQuality 是 JPEG 截图编码质量；复制剪贴板固定 PNG，不受此设置影响。
const CaptureJPEGQuality = 92

// ClampCaptureDir 把越界保存位置夹回 0..1。
func ClampCaptureDir(dir int) int {
	if dir < CaptureDirVideo {
		return CaptureDirVideo
	}
	if dir > captureDirMax {
		return captureDirMax
	}
	return dir
}

// NextCaptureDir 循环切换截图保存位置。
func NextCaptureDir(dir int) int {
	return (ClampCaptureDir(dir) + 1) % (captureDirMax + 1)
}

// CaptureDirLabel 返回设置按钮上显示的当前保存位置。
func CaptureDirLabel(dir int) string {
	switch ClampCaptureDir(dir) {
	case CaptureDirPictures:
		return "保存位置：图片文件夹"
	default:
		return "保存位置：视频目录"
	}
}

// CaptureDirDesc 返回设置行的保存位置说明。
func CaptureDirDesc(dir int) string {
	switch ClampCaptureDir(dir) {
	case CaptureDirPictures:
		return "当前：保存到系统图片文件夹的 Pictures/VLite（目录不存在时自动创建）。点击切换到视频目录。"
	default:
		return "当前：保存到视频所在目录。点击切换到系统图片文件夹的 Pictures/VLite。"
	}
}

// ClampCaptureFormat 把越界截图格式夹回 0..1。
func ClampCaptureFormat(format int) int {
	if format < CaptureFormatPNG {
		return CaptureFormatPNG
	}
	if format > captureFormatMax {
		return captureFormatMax
	}
	return format
}

// NextCaptureFormat 循环切换截图格式。
func NextCaptureFormat(format int) int {
	return (ClampCaptureFormat(format) + 1) % (captureFormatMax + 1)
}

// CaptureFormatLabel 返回设置按钮上显示的当前截图格式。
func CaptureFormatLabel(format int) string {
	switch ClampCaptureFormat(format) {
	case CaptureFormatJPEG:
		return "保存格式：JPEG"
	default:
		return "保存格式：PNG"
	}
}

// CaptureFormatDesc 返回设置行的截图格式说明。
func CaptureFormatDesc(format int) string {
	switch ClampCaptureFormat(format) {
	case CaptureFormatJPEG:
		return "当前：保存为 JPEG（质量 92，.jpg）。Ctrl+C 复制画面仍固定 PNG。"
	default:
		return "当前：保存为无损 PNG（.png）。点击切换到 JPEG（质量 92）。"
	}
}

// CaptureFormatExt 返回格式对应的扩展名（含点）。
func CaptureFormatExt(format int) string {
	if ClampCaptureFormat(format) == CaptureFormatJPEG {
		return ".jpg"
	}
	return ".png"
}

// CaptureTargetDir 返回截图保存目录：dir=1 时用 os.UserHomeDir() 下的
// Pictures/VLite；取不到用户目录时回退视频所在目录。
func CaptureTargetDir(videoPath string, dir int) string {
	videoDir := filepath.Dir(videoPath)
	if ClampCaptureDir(dir) == CaptureDirVideo {
		return videoDir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return videoDir
	}
	return filepath.Join(home, "Pictures", "VLite")
}

// FrameFileName 按 FrameName 的命名规则生成 `<视频名>_<hh-mm-ss>.<ext>`，
// 同名时追加 -2、-3；format 决定扩展名（PNG 为 .png，JPEG 为 .jpg）。
// 只做纯路径计算，不写盘。
func FrameFileName(dir, stem string, at float64, format int, exists func(string) bool) string {
	ext := CaptureFormatExt(format)
	base := fmt.Sprintf("%s_%s", stem, Stamp(at))
	candidate := filepath.Join(dir, base+ext)
	for n := 2; exists != nil && exists(candidate); n++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, n, ext))
	}
	return candidate
}
