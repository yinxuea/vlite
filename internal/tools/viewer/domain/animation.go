// Package viewer 的动图纯逻辑：格式判断与帧延迟钳制，对应 Rust viewer/animation.rs。
package domain

import (
	"encoding/binary"
	"image/gif"
	"os"
	"time"
)

// MinFrameDelay 是动图帧的最小播放间隔：低于此值（含 0 延迟 GIF）按 100ms，
// 避免 0 延迟帧让线程无间隔狂转。对齐 Rust animation.rs 的浏览器惯例。
const MinFrameDelay = 100 * time.Millisecond

// MaxFrameDelay 是单帧延迟上限：异常文件写几百秒也不该把播放卡死（对齐 Rust MAX_DELAY）。
const MaxFrameDelay = 10 * time.Second

// FrameDelay 把帧延迟钳制到合法范围：0 或 <20ms 按 100ms，超过 10 秒按 10 秒。
func FrameDelay(d time.Duration) time.Duration {
	if d < 20*time.Millisecond {
		return MinFrameDelay
	}
	if d > MaxFrameDelay {
		return MaxFrameDelay
	}
	return d
}

// AnimatedFormat 返回动图格式：GIF 一律算动图候选（帧数在解码时确定），
// WebP 仅带 ANIM 标志的才播；其它格式返回空。
func AnimatedFormat(path string) Format {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 64)
	n, _ := f.Read(head)
	switch SniffFormat(head[:n]) {
	case FormatGIF:
		return FormatGIF
	case FormatWebP:
		if hasWebPAnim(head[:n]) {
			return FormatWebP
		}
	}
	return ""
}

// hasWebPAnim 检查 RIFF WebP 是否含 ANIM chunk（扩展 WebP 动画标志）。
func hasWebPAnim(head []byte) bool {
	if len(head) < 16 || string(head[:4]) != "RIFF" || string(head[8:12]) != "WEBP" {
		return false
	}
	// 跳过 RIFF 头（12 字节），遍历顶层 chunk 的前几个（动画标志在文件头附近）。
	for i := 12; i+8 <= len(head); {
		typ := string(head[i : i+4])
		if typ == "ANIM" || typ == "ANMF" {
			return true
		}
		size := int(binary.LittleEndian.Uint32(head[i+4 : i+8]))
		if size < 0 || size > len(head) {
			return false
		}
		i += 8 + size + (size & 1) // chunk 按偶数字节对齐
	}
	return false
}

// GIFDelay 从 gif.GIF 读取帧延迟（百分之一秒 → time.Duration）。
func GIFDelay(g *gif.GIF, index int) time.Duration {
	if index < 0 || index >= len(g.Delay) {
		return MinFrameDelay
	}
	return FrameDelay(time.Duration(g.Delay[index]) * 10 * time.Millisecond)
}
