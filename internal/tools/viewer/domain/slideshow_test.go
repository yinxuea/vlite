package domain

import "testing"

func TestSlideToggleAndIntervalClamp(t *testing.T) {
	s := NewSlideState()
	if s.Playing || s.Interval != 3 {
		t.Fatalf("default = %+v", s)
	}
	if !s.Toggle() || !s.Playing {
		t.Error("toggle should start")
	}
	s.SetInterval(100)
	if s.Interval != 60 {
		t.Errorf("clamp high = %d", s.Interval)
	}
	s.SetInterval(0)
	if s.Interval != 1 {
		t.Errorf("clamp low = %d", s.Interval)
	}
	if !s.Stop() || s.Playing {
		t.Error("stop should stop")
	}
	if s.Stop() {
		t.Error("second stop should be no-op")
	}
}

func TestSlideTickAdvancesAtInterval(t *testing.T) {
	s := NewSlideState()
	s.SetInterval(3)
	s.Toggle()
	if s.Tick() || s.Tick() {
		t.Error("should not advance before interval")
	}
	if !s.Tick() {
		t.Error("should advance at 3rd tick")
	}
	if s.Tick() {
		t.Error("counter should reset")
	}
	if s.Tick() {
		t.Error("stopped state check")
	}
	s.Stop()
	if s.Tick() {
		t.Error("stopped slideshow must not advance")
	}
}

func TestSlideNextIndex(t *testing.T) {
	s := NewSlideState()
	for _, c := range []struct{ cur, n, want int }{
		{0, 3, 1}, {2, 3, 0}, {0, 1, 0},
	} {
		if got := s.NextIndex(c.cur, c.n); got != c.want {
			t.Errorf("NextIndex(%d,%d) = %d, want %d", c.cur, c.n, got, c.want)
		}
	}
	s.ToggleShuffle()
	if !s.Shuffle {
		t.Error("shuffle toggled")
	}
	if got := s.NextIndex(1, 4); got < 0 || got >= 4 || got == 1 {
		t.Errorf("shuffle next out of range or repeated: %d", got)
	}
}
