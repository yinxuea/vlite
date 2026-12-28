// Package domain 的关键帧索引与缓存预算纯逻辑：不 import MyGo。
package domain

import "time"

// KeyframeIndex 返回 ats 中不大于 at 的最近关键帧下标；没有则返回 -1。
// ats 须按时间升序，由后台预缓存按解码顺序写入。
func KeyframeIndex(ats []time.Duration, at time.Duration) int {
	lo, hi := 0, len(ats)
	for lo < hi {
		mid := (lo + hi) / 2
		if ats[mid] <= at {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

// NV12Bytes 返回 w×h 紧凑 NV12 帧的字节数（Y 平面 + 交错 UV 平面）。
func NV12Bytes(w, h int) int {
	if w <= 0 || h <= 0 {
		return 0
	}
	cw, ch := (w+1)/2, (h+1)/2
	return w*h + 2*cw*ch
}

// KeyframeBudgetFrames 按内存预算与单帧字节数算可缓存帧数上限（至少 1）。
func KeyframeBudgetFrames(budget, frameBytes int) int {
	if budget <= 0 || frameBytes <= 0 {
		return 0
	}
	n := budget / frameBytes
	if n < 1 {
		return 1
	}
	return n
}

// KeyframeStep 返回在整段时长内均匀缓存 maxFrames 帧的最小时间间隔：
// 长视频按此间隔抽样，避免只缓存开头若干帧、后半段没有占位。dur<=0 或 maxFrames<=1 返回 0。
func KeyframeStep(dur time.Duration, maxFrames int) time.Duration {
	if dur <= 0 || maxFrames <= 1 {
		return 0
	}
	return dur / time.Duration(maxFrames-1)
}
