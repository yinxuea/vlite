//go:build !windows

package platform

// CPUIdleRatio 在非 Windows 平台不做探测，按 CPU 空闲处理。
func CPUIdleRatio() float64 { return 1 }
