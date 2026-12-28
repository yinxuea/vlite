//go:build windows

package platform

import (
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

type winFileTime struct {
	Low, High uint32
}

var (
	systemTimesOnce sync.Once
	systemTimesProc uintptr
	idleSampleMu    sync.Mutex
	lastIdle        uint64
	lastTotal       uint64
	lastSampleAt    time.Time
)

// CPUIdleRatio 用 kernel32.GetSystemTimes 估算最近 100ms 的 CPU 空闲比例（0..1）。
// Windows 的 kernel 时间包含 idle，故总时间 = kernel + user；首次调用或失败时返回 1（按空闲处理）。
func CPUIdleRatio() float64 {
	systemTimesOnce.Do(func() {
		p := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemTimes")
		if addr := p.Addr(); addr != 0 {
			systemTimesProc = addr
		}
	})
	if systemTimesProc == 0 {
		return 1
	}
	var idleFT, kernelFT, userFT winFileTime
	ret, _, _ := purego.SyscallN(systemTimesProc,
		uintptr(unsafe.Pointer(&idleFT)),
		uintptr(unsafe.Pointer(&kernelFT)),
		uintptr(unsafe.Pointer(&userFT)),
	)
	if ret == 0 {
		return 1
	}
	toU64 := func(ft winFileTime) uint64 { return uint64(ft.High)<<32 | uint64(ft.Low) }
	idle := toU64(idleFT)
	total := toU64(kernelFT) + toU64(userFT)

	idleSampleMu.Lock()
	defer idleSampleMu.Unlock()
	now := time.Now()
	if lastSampleAt.IsZero() || now.Sub(lastSampleAt) < 100*time.Millisecond || total <= lastTotal {
		if lastSampleAt.IsZero() {
			lastIdle, lastTotal, lastSampleAt = idle, total, now
		}
		return 1
	}
	dIdle, dTotal := idle-lastIdle, total-lastTotal
	lastIdle, lastTotal, lastSampleAt = idle, total, now
	if dTotal == 0 {
		return 1
	}
	ratio := float64(dIdle) / float64(dTotal)
	if ratio < 0 {
		return 0
	}
	if ratio > 1 {
		return 1
	}
	return ratio
}
