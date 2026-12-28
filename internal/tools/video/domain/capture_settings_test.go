package domain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 保存位置与格式的夹取、循环切换、文案与扩展名。
func TestCaptureSettingsEnums(t *testing.T) {
	for _, tc := range []struct {
		in   int
		want int
	}{
		{-3, CaptureDirVideo},
		{CaptureDirVideo, CaptureDirVideo},
		{CaptureDirPictures, CaptureDirPictures},
		{99, CaptureDirPictures},
	} {
		if got := ClampCaptureDir(tc.in); got != tc.want {
			t.Errorf("ClampCaptureDir(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if got := NextCaptureDir(CaptureDirVideo); got != CaptureDirPictures {
		t.Errorf("NextCaptureDir(0) = %d", got)
	}
	if got := NextCaptureDir(CaptureDirPictures); got != CaptureDirVideo {
		t.Errorf("NextCaptureDir(1) = %d", got)
	}
	if got := NextCaptureDir(-1); got != CaptureDirPictures {
		t.Errorf("NextCaptureDir(-1) = %d", got)
	}
	if !strings.Contains(CaptureDirLabel(CaptureDirVideo), "视频目录") ||
		!strings.Contains(CaptureDirLabel(CaptureDirPictures), "图片文件夹") {
		t.Errorf("dir labels = %q / %q", CaptureDirLabel(0), CaptureDirLabel(1))
	}
	if CaptureDirDesc(0) == CaptureDirDesc(1) {
		t.Error("dir descs should differ")
	}

	for _, tc := range []struct {
		in   int
		want int
	}{
		{-3, CaptureFormatPNG},
		{CaptureFormatPNG, CaptureFormatPNG},
		{CaptureFormatJPEG, CaptureFormatJPEG},
		{99, CaptureFormatJPEG},
	} {
		if got := ClampCaptureFormat(tc.in); got != tc.want {
			t.Errorf("ClampCaptureFormat(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if got := NextCaptureFormat(CaptureFormatPNG); got != CaptureFormatJPEG {
		t.Errorf("NextCaptureFormat(0) = %d", got)
	}
	if got := NextCaptureFormat(CaptureFormatJPEG); got != CaptureFormatPNG {
		t.Errorf("NextCaptureFormat(1) = %d", got)
	}
	if got := NextCaptureFormat(42); got != CaptureFormatPNG {
		t.Errorf("NextCaptureFormat(42) = %d", got)
	}
	if CaptureFormatLabel(0) != "保存格式：PNG" || CaptureFormatLabel(1) != "保存格式：JPEG" {
		t.Errorf("format labels = %q / %q", CaptureFormatLabel(0), CaptureFormatLabel(1))
	}
	if CaptureFormatExt(0) != ".png" || CaptureFormatExt(1) != ".jpg" || CaptureFormatExt(99) != ".jpg" {
		t.Error("unexpected format extension")
	}
	if !strings.Contains(CaptureFormatDesc(0), "PNG") || !strings.Contains(CaptureFormatDesc(1), "JPEG") {
		t.Error("format descs should mention current format")
	}
}

// dir=0 用视频所在目录；dir=1 用用户主目录下的 Pictures/VLite；
// 取不到用户目录时回退视频目录。
func TestCaptureTargetDir(t *testing.T) {
	video := filepath.Join(string(filepath.Separator), "media", "demo.mp4")
	videoDir := filepath.Dir(video)
	if got := CaptureTargetDir(video, CaptureDirVideo); got != videoDir {
		t.Errorf("dir=0: got %s, want %s", got, videoDir)
	}
	if got := CaptureTargetDir(video, -1); got != videoDir {
		t.Errorf("dir=-1: got %s, want %s", got, videoDir)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("当前环境无用户主目录")
	}
	pictures := filepath.Join(home, "Pictures", "VLite")
	if got := CaptureTargetDir(video, CaptureDirPictures); got != pictures {
		t.Errorf("dir=1: got %s, want %s", got, pictures)
	}
	if got := CaptureTargetDir(video, 99); got != pictures {
		t.Errorf("dir=99: got %s, want %s", got, pictures)
	}

	// 清空各平台的用户目录环境变量，验证回退到视频目录。
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	t.Setenv("HOME", "")
	if got := CaptureTargetDir(video, CaptureDirPictures); got != videoDir {
		t.Errorf("dir=1 fallback: got %s, want %s", got, videoDir)
	}
}

// FrameFileName 的 PNG 命名与 FrameName 完全一致；JPEG 用 .jpg 且重名追加 -2/-3。
func TestFrameFileName(t *testing.T) {
	dir := filepath.Join(string(filepath.Separator), "shots")
	existing := map[string]bool{}
	exists := func(p string) bool { return existing[p] }

	for _, at := range []float64{0, 12.5, 3661.9, -1} {
		want := FrameName(dir, "demo", at, exists)
		got := FrameFileName(dir, "demo", at, CaptureFormatPNG, exists)
		if got != want {
			t.Errorf("PNG name at %.1f = %s, want %s", at, got, want)
		}
	}

	first := FrameFileName(dir, "demo", 12.5, CaptureFormatJPEG, exists)
	if filepath.Base(first) != "demo_00-00-12.jpg" {
		t.Fatalf("first = %s", first)
	}
	existing[first] = true
	second := FrameFileName(dir, "demo", 12.5, CaptureFormatJPEG, exists)
	if filepath.Base(second) != "demo_00-00-12-2.jpg" {
		t.Fatalf("second = %s", second)
	}
	existing[second] = true
	third := FrameFileName(dir, "demo", 12.5, CaptureFormatJPEG, exists)
	if filepath.Base(third) != "demo_00-00-12-3.jpg" {
		t.Fatalf("third = %s", third)
	}
	if got := FrameFileName(dir, "demo", 12.5, CaptureFormatJPEG, nil); got != first {
		t.Errorf("nil exists = %s, want %s", got, first)
	}
	// 越界格式夹到 JPEG（上界）。
	if got := FrameFileName(dir, "demo", 12.5, 99, nil); got != filepath.Join(dir, "demo_00-00-12.jpg") {
		t.Errorf("format=99 = %s", got)
	}
}

// 右键/溢出菜单的截图项文案必须跟随保存格式，避免设为 JPEG 后仍显示 PNG。
func TestCaptureMenuLabelFollowsFormat(t *testing.T) {
	if got := MenuLabel(MenuCapture, false, false, false, false, false); got != "截图（PNG）" {
		t.Errorf("default = %q", got)
	}
	if got := MenuLabel(MenuCapture, false, false, false, false, false,
		CaptureFormat(CaptureFormatJPEG)); got != "截图（JPEG）" {
		t.Errorf("JPEG = %q", got)
	}
	if got := MenuLabel(MenuCapture, false, false, false, false, false,
		CaptureFormat(CaptureFormatPNG)); got != "截图（PNG）" {
		t.Errorf("PNG = %q", got)
	}
	// 字幕偏移毫秒数（int）不应影响截图格式文案。
	if got := MenuLabel(MenuCapture, false, false, false, false, false,
		500, CaptureFormat(CaptureFormatJPEG)); got != "截图（JPEG）" {
		t.Errorf("with offset = %q", got)
	}
}
