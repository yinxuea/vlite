package domain

import (
	"testing"
	"time"
)

func TestPreviewQueueCoalesceAndPriority(t *testing.T) {
	var q PreviewQueue
	if _, ok := q.Take(); ok {
		t.Fatal("empty queue should not yield request")
	}
	q.Push(PreviewRequest{Kind: PreviewHover, At: 1 * time.Second, Gen: 1})
	q.Push(PreviewRequest{Kind: PreviewHover, At: 2 * time.Second, Gen: 2})
	q.Push(PreviewRequest{Kind: PreviewScrub, At: 3 * time.Second, Gen: 3})
	if q.Len() != 2 {
		t.Fatalf("len = %d, want 2", q.Len())
	}
	got, ok := q.Take()
	if !ok || got.Kind != PreviewScrub || got.At != 3*time.Second || got.Gen != 3 {
		t.Fatalf("scrub should win: %+v %v", got, ok)
	}
	got, ok = q.Take()
	if !ok || got.Kind != PreviewHover || got.At != 2*time.Second || got.Gen != 2 {
		t.Fatalf("latest hover should remain: %+v %v", got, ok)
	}
	if _, ok := q.Take(); ok {
		t.Fatal("queue should be empty")
	}
	q.Push(PreviewRequest{Kind: PreviewScrub, Gen: 9})
	q.Clear()
	if q.Len() != 0 {
		t.Error("Clear should drop all requests")
	}
}

func TestKeyframeIndex(t *testing.T) {
	ats := []time.Duration{0, 2 * time.Second, 5 * time.Second, 9 * time.Second}
	cases := []struct {
		at   time.Duration
		want int
	}{
		{0, 0},
		{time.Second, 0},
		{2 * time.Second, 1},
		{4 * time.Second, 1},
		{5 * time.Second, 2},
		{20 * time.Second, 3},
	}
	for _, tc := range cases {
		if got := KeyframeIndex(ats, tc.at); got != tc.want {
			t.Errorf("KeyframeIndex(%v) = %d, want %d", tc.at, got, tc.want)
		}
	}
	if got := KeyframeIndex(nil, time.Second); got != -1 {
		t.Errorf("empty keyframe index = %d, want -1", got)
	}
}

func TestPreviewDelayRealTimeFirst(t *testing.T) {
	// CPU 有余量（配置够用）：无论上次解码多慢都零等待，实时优先。
	for _, cost := range []time.Duration{0, 5 * time.Millisecond, 80 * time.Millisecond, 500 * time.Millisecond} {
		for _, kind := range []PreviewKind{PreviewScrub, PreviewHover} {
			if d := PreviewDelay(cost, 0.9, kind); d != 0 {
				t.Errorf("idle delay (cost=%v kind=%d) = %v, want 0", cost, kind, d)
			}
		}
	}
	// 临界空闲比例 15% 仍零等待。
	if d := PreviewDelay(40*time.Millisecond, 0.15, PreviewScrub); d != 0 {
		t.Errorf("threshold delay = %v, want 0", d)
	}
	// 只有 CPU 真正饱和时才轻微退避，上限 60ms。
	if d := PreviewDelay(30*time.Millisecond, 0.05, PreviewScrub); d != 30*time.Millisecond {
		t.Errorf("saturated scrub delay = %v, want 30ms", d)
	}
	if d := PreviewDelay(500*time.Millisecond, 0.05, PreviewScrub); d != 60*time.Millisecond {
		t.Errorf("saturated slow scrub delay = %v, want 60ms cap", d)
	}
	if d := PreviewDelay(10*time.Millisecond, 0.05, PreviewHover); d != 20*time.Millisecond {
		t.Errorf("saturated hover delay = %v, want 20ms", d)
	}
}
