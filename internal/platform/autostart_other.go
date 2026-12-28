//go:build !windows

package platform

// SetAutoStart 在非 Windows 平台不支持。
func SetAutoStart(bool) error { return nil }

// AutoStartEnabled 在非 Windows 平台恒为 false。
func AutoStartEnabled() bool { return false }
