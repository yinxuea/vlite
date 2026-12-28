// 视频播放模式的纯逻辑：常量、切换、文案与播完动作分派，
// 供偏好持久化、设置页与控制器共用；不依赖 MyGo 或 Win32。
package domain

// 播放模式枚举，与 VideoPrefs.PlayMode（JSON play_mode）一致。
const (
	PlayModeSequential = 0 // 同目录连播：播完切到同目录下一个，末尾绕回第一个
	PlayModeRepeatOne  = 1 // 单文件循环：播完从头重播当前视频
	PlayModeStop       = 2 // 播完停止：不切文件、不重播，唤出控件并提示一次
	playModeMax        = PlayModeStop
)

// 播放结束后的动作枚举，由 OnEndedAction 返回给控制器分派。
const (
	EndedActionNone     = iota // 停下并提示
	EndedActionNextFile        // 切同目录下一个
	EndedActionReplay          // Seek(0) 重播当前文件
)

// ClampPlayMode 把越界模式夹回 0..2。
func ClampPlayMode(mode int) int {
	if mode < PlayModeSequential {
		return PlayModeSequential
	}
	if mode > playModeMax {
		return playModeMax
	}
	return mode
}

// NextPlayMode 按「同目录连播 → 单文件循环 → 播完停止 → 同目录连播」循环切换。
func NextPlayMode(mode int) int {
	return (ClampPlayMode(mode) + 1) % (playModeMax + 1)
}

// PlayModeLabel 返回按钮与 OSD 展示的中文模式名。
func PlayModeLabel(mode int) string {
	switch ClampPlayMode(mode) {
	case PlayModeRepeatOne:
		return "单文件循环"
	case PlayModeStop:
		return "播完停止"
	default:
		return "同目录连播"
	}
}

// PlayModeDesc 返回设置行的模式说明。
func PlayModeDesc(mode int) string {
	switch ClampPlayMode(mode) {
	case PlayModeRepeatOne:
		return "当前：单文件循环，播完从头重播当前视频。点击切换到播完停止。"
	case PlayModeStop:
		return "当前：播完停止，不切文件也不重播。点击切换到同目录连播。"
	default:
		return "当前：同目录连播，播完切到同目录下一个。点击切换到单文件循环。"
	}
}

// OnEndedAction 返回指定模式在播放结束时应执行的动作。
func OnEndedAction(mode int) int {
	switch ClampPlayMode(mode) {
	case PlayModeSequential:
		return EndedActionNextFile
	case PlayModeRepeatOne:
		return EndedActionReplay
	default:
		return EndedActionNone
	}
}

// PlayModeFromLegacy 由旧 loop_play 推断播放模式：
// false→播完停止，true→同目录连播。
func PlayModeFromLegacy(loopPlay bool) int {
	if loopPlay {
		return PlayModeSequential
	}
	return PlayModeStop
}

// PlayModeLoopPlay 返回与模式等价的旧 loop_play 值，保证 Rust 配置读得懂。
func PlayModeLoopPlay(mode int) bool {
	return ClampPlayMode(mode) == PlayModeSequential
}
