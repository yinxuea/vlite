//go:build !windows

package hotreload

import "os"

// requestChildShutdown 在非 Windows 平台发 SIGINT，让应用走正常退出路径。
func requestChildShutdown(proc *os.Process) bool {
	return proc != nil && proc.Signal(os.Interrupt) == nil
}
