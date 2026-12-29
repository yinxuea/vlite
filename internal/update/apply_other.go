//go:build !windows

package update

import "errors"

var errWindowsOnly = errors.New("自动更新仅支持 Windows")

// LaunchApply 在非 Windows 平台不可用。
func LaunchApply(staged, target string, waitPID int) error { return errWindowsOnly }

// RunApplyHelper 在非 Windows 平台不可用。
func RunApplyHelper(req HelperRequest) error { return errWindowsOnly }

// CleanupArtifacts 在非 Windows 平台无事可做。
func CleanupArtifacts(dataDir, exePath string) {}

// ShowError 在非 Windows 平台不做任何事。
func ShowError(title, text string) {}
