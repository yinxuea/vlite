//go:build !windows

package platform

import "errors"

// ForegroundWindow 非 Windows 平台不支持。
func ForegroundWindow() uintptr { return 0 }

// CursorPos 非 Windows 平台返回原点。
func CursorPos() (int, int) { return 0, 0 }

// PasteIntoForeground 非 Windows 平台不支持。
func PasteIntoForeground(uintptr) error { return errors.New("only supported on Windows") }
