// 窗口状态键回归：同一文件（不同写法）必须得到同一个键，不同文件不同键。
package tools

import (
	"path/filepath"
	"testing"
)

func TestFileStateKey(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "Photo.PNG")
	k1 := FileStateKey("images", p)
	k2 := FileStateKey("images", filepath.ToSlash(p))
	if k1 != k2 {
		t.Errorf("同一路径不同分隔符应同键: %q vs %q", k1, k2)
	}
	// 盘符/文件名大小写不敏感（Windows 语义）
	if got := FileStateKey("images", filepath.Join(dir, "photo.png")); got != k1 {
		t.Errorf("大小写不同应同键: %q vs %q", got, k1)
	}
	// 不同文件、不同工具必须不同键
	if FileStateKey("images", filepath.Join(dir, "other.png")) == k1 {
		t.Error("不同文件不应同键")
	}
	if FileStateKey("video", p) == k1 {
		t.Error("不同工具不应同键")
	}
}
