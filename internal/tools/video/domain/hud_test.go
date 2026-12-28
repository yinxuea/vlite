package domain

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestSnapSecond(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{-1, 0}, {0, 0}, {0.49, 0}, {0.5, 1}, {1.49, 1}, {1.5, 2}, {155.2, 155},
	}
	for _, tc := range cases {
		if got := SnapSecond(tc.in); got != tc.want {
			t.Errorf("SnapSecond(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestHudClock(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{-5, "00:00:00"}, {0, "00:00:00"}, {59.6, "00:01:00"},
		{155.4, "00:02:35"}, {3661, "01:01:01"},
	}
	for _, tc := range cases {
		if got := HudClock(tc.in); got != tc.want {
			t.Errorf("HudClock(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHudTickSeconds(t *testing.T) {
	if got := HudTickSeconds(0, 10, 5); got != nil {
		t.Errorf("zero duration = %v, want nil", got)
	}
	if got := HudTickSeconds(30, 0, 5); !reflect.DeepEqual(got, []int{0, 1, 2, 3, 4, 5}) {
		t.Errorf("near start = %v", got)
	}
	if got := HudTickSeconds(30, 29, 5); !reflect.DeepEqual(got, []int{24, 25, 26, 27, 28, 29, 30}) {
		t.Errorf("near end = %v", got)
	}
	if got := HudTickSeconds(100.9, 50, 2); !reflect.DeepEqual(got, []int{48, 49, 50, 51, 52}) {
		t.Errorf("middle = %v", got)
	}
	if got := HudTickLabel(155); got != "2:35" {
		t.Errorf("HudTickLabel(155) = %q, want 2:35", got)
	}
	if got := HudMargin(0); got != 0.5 {
		t.Errorf("HudMargin(0) = %v, want 0.5", got)
	}
	if got := HudMargin(320); got != 0.5 {
		t.Errorf("HudMargin(320) = %v, want 0.5", got)
	}
	if got := HudMargin(1000); got >= 0.2 || got <= 0.1 {
		t.Errorf("HudMargin(1000) = %v", got)
	}
}

func TestSecondStepperFastAndSlow(t *testing.T) {
	now := time.Unix(100, 0)
	s := NewSecondStepper(3, 60)

	// 慢滑只差 1 秒：立即到位，不引入节拍延迟。
	s.SetTarget(4)
	if s.Current() != 4 || s.Target() != 4 {
		t.Fatalf("slow slide = %d/%d, want 4/4", s.Current(), s.Target())
	}

	// 快滑从 4s 直接到 25s：目标立即更新，但游标必须逐秒推进。
	s.SetTarget(25)
	if s.Current() != 4 || s.Target() != 25 {
		t.Fatalf("fast slide = %d/%d, want 4/25", s.Current(), s.Target())
	}
	if sec, changed, done := s.Tick(now, HudStepInterval); sec != 5 || !changed || done {
		t.Fatalf("first tick = %d/%v/%v, want 5/true/false", sec, changed, done)
	}
	// 不足 25ms 的 tick 不推进（节流）。
	if sec, changed, done := s.Tick(now.Add(10*time.Millisecond), HudStepInterval); sec != 5 || changed || done {
		t.Fatalf("throttled tick = %d/%v/%v, want 5/false/false", sec, changed, done)
	}
	now = now.Add(HudStepInterval)
	if sec, changed, done := s.Tick(now, HudStepInterval); sec != 6 || !changed || done {
		t.Fatalf("second tick = %d/%v/%v, want 6/true/false", sec, changed, done)
	}
	// 目标可随时反向，逐秒倒退。
	s.SetTarget(3)
	if s.Current() != 6 || s.Target() != 3 {
		t.Fatalf("reverse target = %d/%d, want 6/3", s.Current(), s.Target())
	}
	now = now.Add(HudStepInterval)
	if sec, changed, done := s.Tick(now, HudStepInterval); sec != 5 || !changed || done {
		t.Fatalf("reverse tick = %d/%v/%v, want 5/true/false", sec, changed, done)
	}
}

func TestSecondStepperConvergesAndClamps(t *testing.T) {
	now := time.Unix(200, 0)
	s := NewSecondStepper(-5, 10)
	if s.Current() != 0 || s.Target() != 0 {
		t.Fatalf("negative init = %d/%d, want 0/0", s.Current(), s.Target())
	}
	s.SetTarget(999)
	if s.Target() != 10 {
		t.Fatalf("target not clamped to 10: %d", s.Target())
	}
	steps := 0
	for {
		now = now.Add(HudStepInterval)
		_, changed, done := s.Tick(now, HudStepInterval)
		if changed {
			steps++
		}
		if done {
			break
		}
		if steps > 20 {
			t.Fatal("stepper did not converge")
		}
	}
	if s.Current() != 10 || steps != 10 {
		t.Errorf("converged = %d in %d steps, want 10 in 10", s.Current(), steps)
	}
	if _, changed, done := s.Tick(now, HudStepInterval); changed || !done {
		t.Error("done state should stay unchanged")
	}
}

func TestHudStepIntervalFor(t *testing.T) {
	cases := []struct {
		distance int
		want     time.Duration
	}{
		{math.MinInt, 25 * time.Millisecond},
		{-100, 25 * time.Millisecond},
		{-11, 25 * time.Millisecond},
		{-10, 25 * time.Millisecond},
		{-4, 25 * time.Millisecond},
		{-3, 25 * time.Millisecond},
		{-1, 25 * time.Millisecond},
		{0, 25 * time.Millisecond},
		{1, 25 * time.Millisecond},
		{2, 25 * time.Millisecond},
		{3, 25 * time.Millisecond},
		{4, 15 * time.Millisecond},
		{5, 15 * time.Millisecond},
		{10, 15 * time.Millisecond},
		{11, 8 * time.Millisecond},
		{12, 8 * time.Millisecond},
		{100, 8 * time.Millisecond},
		{math.MaxInt, 8 * time.Millisecond},
	}
	for _, tc := range cases {
		if got := HudStepIntervalFor(tc.distance); got != tc.want {
			t.Errorf("HudStepIntervalFor(%d) = %v, want %v", tc.distance, got, tc.want)
		}
	}
}

func TestSecondStepperAdaptiveInterval(t *testing.T) {
	// 远距离滑动选 8ms 节拍，节流随之放宽，但每次 Tick 仍只推进 1 秒。
	now := time.Unix(300, 0)
	s := NewSecondStepper(0, 60)
	s.SetTarget(20)
	interval := HudStepIntervalFor(s.Target() - s.Current())
	if interval != 8*time.Millisecond {
		t.Fatalf("adaptive interval = %v, want 8ms", interval)
	}
	if sec, changed, done := s.Tick(now, interval); sec != 1 || !changed || done {
		t.Fatalf("first adaptive tick = %d/%v/%v, want 1/true/false", sec, changed, done)
	}
	if sec, changed, done := s.Tick(now.Add(7*time.Millisecond), interval); sec != 1 || changed || done {
		t.Fatalf("throttled adaptive tick = %d/%v/%v, want 1/false/false", sec, changed, done)
	}
	if sec, changed, done := s.Tick(now.Add(8*time.Millisecond), interval); sec != 2 || !changed || done {
		t.Fatalf("second adaptive tick = %d/%v/%v, want 2/true/false", sec, changed, done)
	}
	if s.Target() != 20 {
		t.Errorf("target changed during chase: %d, want 20", s.Target())
	}
}
