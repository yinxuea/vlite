package domain

import (
	"testing"
	"time"
)

func TestKeyframeBudget(t *testing.T) {
	if got := NV12Bytes(320, 180); got != 320*180+160*90*2 {
		t.Errorf("NV12Bytes(320,180) = %d", got)
	}
	if got := NV12Bytes(0, 180); got != 0 {
		t.Errorf("NV12Bytes(0,180) = %d, want 0", got)
	}
	frame := NV12Bytes(KeyframeMaxW, KeyframeMaxH)
	frames := KeyframeBudgetFrames(KeyframeBudget, frame)
	if frames < 200 || frames > KeyframeLimit {
		t.Errorf("budget frames = %d, want within [200, %d]", frames, KeyframeLimit)
	}
	if got := KeyframeBudgetFrames(frame/2, frame); got != 1 {
		t.Errorf("budget smaller than one frame = %d, want 1", got)
	}
	if got := KeyframeBudgetFrames(0, frame); got != 0 {
		t.Errorf("zero budget = %d, want 0", got)
	}
}

func TestKeyframeStep(t *testing.T) {
	if got := KeyframeStep(0, 100); got != 0 {
		t.Errorf("zero duration step = %v, want 0", got)
	}
	if got := KeyframeStep(time.Hour, 1); got != 0 {
		t.Errorf("single frame step = %v, want 0", got)
	}
	if got := KeyframeStep(100*time.Second, 101); got != time.Second {
		t.Errorf("step = %v, want 1s", got)
	}
}
