//go:build windows

package platform

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValue = "VLite"
)

// SetAutoStart 把 VLite 加入或移出当前用户的开机启动项。
// 绿色版用 exe 绝对路径加 --autostart，开机后只挂托盘与后台剪贴板监听、不弹窗。
func SetAutoStart(enabled bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enabled {
		if err := k.DeleteValue(autoStartValue); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	return k.SetStringValue(autoStartValue, `"`+exe+`" --autostart`)
}

// AutoStartEnabled 查询当前用户的 VLite 开机启动项是否已启用。
func AutoStartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(autoStartValue)
	return err == nil && strings.Contains(v, "--autostart")
}
