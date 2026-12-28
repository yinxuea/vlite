package domain

import "testing"

// 三种模式的切换顺序、中文标签与播完动作一一对应。
func TestPlayModeCycleAndEndedAction(t *testing.T) {
	wantLabels := []string{"同目录连播", "单文件循环", "播完停止"}
	wantActions := []int{EndedActionNextFile, EndedActionReplay, EndedActionNone}
	for mode := PlayModeSequential; mode <= PlayModeStop; mode++ {
		if got := PlayModeLabel(mode); got != wantLabels[mode] {
			t.Errorf("label(%d) = %q, want %q", mode, got, wantLabels[mode])
		}
		if got := OnEndedAction(mode); got != wantActions[mode] {
			t.Errorf("ended(%d) = %d, want %d", mode, got, wantActions[mode])
		}
		if got := NextPlayMode(mode); got != (mode+1)%(PlayModeStop+1) {
			t.Errorf("next(%d) = %d, want %d", mode, got, (mode+1)%(PlayModeStop+1))
		}
		if got := PlayModeDesc(mode); got == "" {
			t.Errorf("desc(%d) empty", mode)
		}
	}
	if got := NextPlayMode(PlayModeStop); got != PlayModeSequential {
		t.Errorf("next(stop) = %d, want sequential", got)
	}
}

// 越界模式夹到 0..2，切换与标签、动作对越界输入同样稳定。
func TestPlayModeClamp(t *testing.T) {
	for _, in := range []int{-10, -1, 0, 1, 2, 3, 99} {
		got := ClampPlayMode(in)
		if got < PlayModeSequential || got > PlayModeStop {
			t.Errorf("clamp(%d) = %d out of range", in, got)
		}
		if in < PlayModeSequential && got != PlayModeSequential {
			t.Errorf("clamp(%d) = %d, want 0", in, got)
		}
		if in > PlayModeStop && got != PlayModeStop {
			t.Errorf("clamp(%d) = %d, want 2", in, got)
		}
		if n := NextPlayMode(in); n < 0 || n > PlayModeStop {
			t.Errorf("next(%d) = %d out of range", in, n)
		}
		if a := OnEndedAction(in); a < EndedActionNone || a > EndedActionReplay {
			t.Errorf("ended(%d) = %d out of range", in, a)
		}
	}
}

// 旧 loop_play 布尔值与三种模式的映射。
func TestPlayModeLegacyMapping(t *testing.T) {
	if got := PlayModeFromLegacy(true); got != PlayModeSequential {
		t.Errorf("legacy loop_play=true → %d, want 0", got)
	}
	if got := PlayModeFromLegacy(false); got != PlayModeStop {
		t.Errorf("legacy loop_play=false → %d, want 2", got)
	}
	for mode := PlayModeSequential; mode <= PlayModeStop; mode++ {
		if got := PlayModeLoopPlay(mode); got != (mode == PlayModeSequential) {
			t.Errorf("loop_play(%d) = %v", mode, got)
		}
	}
}
