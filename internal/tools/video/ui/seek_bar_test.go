package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

func TestSeekRatio(t *testing.T) {
	cases := []struct {
		name       string
		atX, width float64
		want       float64
	}{
		{"起点", 0, 200, 0},
		{"中点", 100, 200, 0.5},
		{"末尾", 200, 200, 1},
		{"负数越界", -20, 200, 0},
		{"超出末尾", 250, 200, 1},
		{"零宽", 50, 0, 0},
		{"负宽", 50, -10, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := domain.SeekRatio(tc.atX, tc.width); got != tc.want {
				t.Fatalf("SeekRatio(%v, %v) = %v, want %v", tc.atX, tc.width, got, tc.want)
			}
		})
	}
}

// newSeekTestController 只构造纯逻辑所需的信号，不创建真实 ui.VideoPlayer。
func newSeekTestController() *Controller {
	return &Controller{
		posLbl:     ui.NewSignal("0:00 / 0:00"),
		seekFill:   ui.NewSignal(0.0),
		seekKnob:   ui.NewSignal(0.0),
		hoverRatio: ui.NewSignal(0.0),
		hoverLabel: ui.NewSignal(""),
		hoverThumb: ui.NewSignal[ui.ImageSource](nil),
		scrubFrame: ui.NewSignal[ui.ImageSource](nil),
		hudOn:      ui.NewSignal(false),
		hudSec:     ui.NewSignal("00:00:00"),
		hudRatio:   ui.NewSignal(0.0),
		hudTicks:   ui.NewSignalFunc[[]int](nil, nil),
		hudCurrent: ui.NewSignal(-1),
	}
}

func TestSeekPreviewAndCommit(t *testing.T) {
	c := newSeekTestController()
	const dur = 120.0
	var seeks []time.Duration
	commit := func(at time.Duration) { seeks = append(seeks, at) }

	// 拖动到 25%：只预览，不提交 Seek。
	got := c.seekPreviewAt(0.25, dur, nil)
	if got != 30*time.Second || !c.seeking {
		t.Fatalf("preview target = %v, seeking = %v, want 30s / true", got, c.seeking)
	}
	if len(seeks) != 0 {
		t.Fatalf("preview must not call Seek, got %v", seeks)
	}
	if label := c.posLbl.Peek(); label != "0:30 / 2:00" {
		t.Fatalf("preview label = %q, want %q", label, "0:30 / 2:00")
	}
	if c.seekFill.Peek() != 0.25 || c.seekKnob.Peek() != 0.25 {
		t.Fatalf("progress signals = %v / %v, want 0.25", c.seekFill.Peek(), c.seekKnob.Peek())
	}

	// 继续拖到 75%：预览随之更新，仍不提交。
	got = c.seekPreviewAt(0.75, dur, nil)
	if got != 90*time.Second || c.posLbl.Peek() != "1:30 / 2:00" {
		t.Fatalf("second preview = %v / %q", got, c.posLbl.Peek())
	}
	if len(seeks) != 0 {
		t.Fatalf("preview must not call Seek, got %v", seeks)
	}

	// 松手提交：Seek 到预览目标，退出 seeking。
	got = c.seekPreviewAt(0.75, dur, commit)
	if got != 90*time.Second || c.seeking {
		t.Fatalf("commit target = %v, seeking = %v, want 90s / false", got, c.seeking)
	}
	if len(seeks) != 1 || seeks[0] != 90*time.Second {
		t.Fatalf("committed seeks = %v, want [1m30s]", seeks)
	}
}

func TestSeekPreviewClamp(t *testing.T) {
	c := newSeekTestController()
	var seeks []time.Duration
	commit := func(at time.Duration) { seeks = append(seeks, at) }

	if got := c.seekPreviewAt(-0.5, 100, commit); got != 0 || seeks[0] != 0 {
		t.Fatalf("negative ratio = %v, seeks = %v, want 0", got, seeks)
	}
	if got := c.seekPreviewAt(2, 100, commit); got != 100*time.Second || seeks[1] != 100*time.Second {
		t.Fatalf("overshoot ratio = %v, seeks = %v, want 100s", got, seeks)
	}
	if got := c.seekPreviewAt(0.5, 0, commit); got != 0 || seeks[2] != 0 {
		t.Fatalf("zero duration = %v, seeks = %v, want 0", got, seeks)
	}
}

func TestUpdatePositionDoesNotOverwriteSeekPreview(t *testing.T) {
	c := newSeekTestController()
	c.seekPreviewAt(0.4, 100, nil)
	if !c.seeking || c.posLbl.Peek() != "0:40 / 1:40" {
		t.Fatalf("unexpected preview state: seeking=%v label=%q", c.seeking, c.posLbl.Peek())
	}
	c.updatePosition() // Player 为 nil，且 seeking 为真，预览不应被覆盖。
	if c.posLbl.Peek() != "0:40 / 1:40" || c.seekFill.Peek() != 0.4 {
		t.Fatalf("updatePosition clobbered preview: %q / %v", c.posLbl.Peek(), c.seekFill.Peek())
	}

	// cancelSeekPointer 清除 seeking 后，updatePosition 可正常工作。
	c.cancelSeekPointer()
	if c.seeking {
		t.Fatal("cancelSeekPointer did not clear seeking")
	}
}
