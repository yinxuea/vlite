package domain

import (
	"strconv"
	"testing"
	"time"
)

// 性能基准：关键帧索引与内存预算纯逻辑（不 import MyGo，可在任意平台按需运行）。
// go test ./internal/tools/video/domain -run '^$' -bench . -benchmem

var (
	benchIntSink   int64
	benchStepSink  time.Duration
	benchFloatSink float64
)

// BenchmarkKeyframeIndex 对比不同关键帧数量下的二分查找成本：
// 拖动/悬停时每次查最近占位帧都会走一次。
func BenchmarkKeyframeIndex(b *testing.B) {
	for _, n := range []int{16, 256, 4096} {
		b.Run("frames="+strconv.Itoa(n), func(b *testing.B) {
			ats := make([]time.Duration, n)
			for i := range ats {
				ats[i] = time.Duration(i) * 2 * time.Second
			}
			// 查询点分散在全片，且带亚秒偏移，避免退化成边界命中。
			const queries = 64
			targets := make([]time.Duration, queries)
			for i := range targets {
				targets[i] = ats[(i*97)%n] + time.Duration(i%7)*100*time.Millisecond
			}
			b.ReportAllocs()
			var acc int
			for i := 0; i < b.N; i++ {
				for _, at := range targets {
					acc += KeyframeIndex(ats, at)
				}
			}
			benchIntSink = int64(acc)
		})
	}
}

// BenchmarkNV12Bytes 测紧凑 NV12 帧字节数的计算成本（320×180 / 480×270 / 720p / 1080p）。
func BenchmarkNV12Bytes(b *testing.B) {
	sizes := [][2]int{{320, 180}, {480, 270}, {1280, 720}, {1920, 1080}}
	b.ReportAllocs()
	var acc int64
	for i := 0; i < b.N; i++ {
		for _, s := range sizes {
			acc += int64(NV12Bytes(s[0], s[1]))
		}
	}
	benchIntSink = acc
}

// BenchmarkKeyframeBudgetFrames 测按 24 MiB 预算换算可缓存帧数的成本；
// SetBytes 以预算字节数给出吞吐视角。
func BenchmarkKeyframeBudgetFrames(b *testing.B) {
	thumb := NV12Bytes(KeyframeMaxW, KeyframeMaxH)
	scrub := NV12Bytes(ScrubMaxW, ScrubMaxH)
	b.ReportAllocs()
	b.SetBytes(int64(KeyframeBudget))
	var acc int
	for i := 0; i < b.N; i++ {
		acc += KeyframeBudgetFrames(KeyframeBudget, thumb) +
			KeyframeBudgetFrames(KeyframeBudget, scrub)
	}
	benchIntSink = int64(acc)
}

// BenchmarkKeyframeStep 测全片均匀抽样间隔的换算成本。
func BenchmarkKeyframeStep(b *testing.B) {
	maxFrames := min(KeyframeBudgetFrames(KeyframeBudget, NV12Bytes(KeyframeMaxW, KeyframeMaxH)), KeyframeLimit)
	b.ReportAllocs()
	var acc time.Duration
	for i := 0; i < b.N; i++ {
		acc += KeyframeStep(2*time.Hour, maxFrames) + KeyframeStep(10*time.Minute, 16)
	}
	benchStepSink = acc
}

// BenchmarkSnapSecond 测上拉 HUD 的整秒吸附成本（含负数与 .5 边界）。
func BenchmarkSnapSecond(b *testing.B) {
	const n = 64
	inputs := make([]float64, n)
	for i := range inputs {
		inputs[i] = float64(i)*0.75 + 0.13 - 3
	}
	b.ReportAllocs()
	var acc float64
	for i := 0; i < b.N; i++ {
		for _, v := range inputs {
			acc += SnapSecond(v)
		}
	}
	benchFloatSink = acc
}
