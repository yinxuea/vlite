//go:build !windows

package platform

import "errors"

// OpenFolder 在非 Windows 上只是占位。
func OpenFolder(dir string) error { return errors.New("open folder: only supported on Windows") }

// OpenWithDefault 在非 Windows 上只是占位。
func OpenWithDefault(path string) error { return errors.New("open: only supported on Windows") }

// OpenWithDialog 在非 Windows 上只是占位。
func OpenWithDialog(path string) error { return errors.New("open with: only supported on Windows") }

// PrintFile 在非 Windows 上只是占位。
func PrintFile(path string) error { return errors.New("print: only supported on Windows") }

// ShowProperties 在非 Windows 上只是占位。
func ShowProperties(path string) error { return errors.New("properties: only supported on Windows") }
