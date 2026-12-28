// Package tools 的窗口状态键生成：按工具 + 文件路径生成稳定 StateKey，
// 让同一个文件重开时回到上次关闭时所在的屏幕与位置（MyGo StateKey 用像素坐标
// 记录屏幕归属，多屏不同 DPI 下也能正确恢复）。
// 纯逻辑，不依赖 MyGo 或任何具体工具切片。
package tools

import (
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
)

// FileStateKey 返回某工具打开某文件时的窗口状态键。
// 路径统一大小写（Windows 不区分大小写）并取绝对路径，避免同一文件因写法不同
// （相对路径 / 盘符大小写）产生多个键。
func FileStateKey(toolID, path string) string {
	abs := path
	if v, err := filepath.Abs(path); err == nil {
		abs = v
	}
	abs = strings.ToLower(filepath.ToSlash(abs))
	h := fnv.New64a()
	_, _ = h.Write([]byte(abs))
	return fmt.Sprintf("vlite-%s-%016x", toolID, h.Sum64())
}
