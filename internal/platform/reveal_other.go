//go:build !windows

package platform

import "errors"

// OpenInExplorer 在非 Windows 上只是占位（本项目只面向 Windows）；
// 保留实现让 viewer 包在其它平台也能编译测试。
func OpenInExplorer(path string) error {
	return errors.New("reveal: only supported on Windows")
}
