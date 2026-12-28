package window

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestClampInt(t *testing.T) {
	if got := ClampInt(15, 0, 10); got != 10 {
		t.Errorf("high = %d", got)
	}
	if got := ClampInt(-5, 0, 10); got != 0 {
		t.Errorf("low = %d", got)
	}
	if got := ClampInt(5, 10, 0); got != 10 {
		t.Errorf("inverted range = %d", got)
	}
}

func TestCascadeOffset(t *testing.T) {
	if got := CascadeOffset(0); got != 0 {
		t.Errorf("first = %d", got)
	}
	if got := CascadeOffset(3); got != 3*CascadeStep {
		t.Errorf("third = %d", got)
	}
	if got := CascadeOffset(CascadeWrap); got != 0 {
		t.Errorf("wrap = %d", got)
	}
}

func TestWorkAreaFor(t *testing.T) {
	primary := mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080}
	secondary := mygo.Rectangle{X: 1920, Y: 0, Width: 1280, Height: 720}
	displays := []mygo.Display{
		{Primary: true, WorkArea: primary},
		{WorkArea: secondary},
	}
	if got := WorkAreaFor(2000, 100, 400, 300, displays, primary); got != secondary {
		t.Errorf("secondary overlap = %+v", got)
	}
	if got := WorkAreaFor(-5000, -5000, 400, 300, displays, primary); got != primary {
		t.Errorf("disconnected screen = %+v", got)
	}
}
