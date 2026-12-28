// Package domain 的倍速档位：档位表、夹紧与前后翻档，对应 Rust player/speed.rs。
// MyGo 的 ui.VideoPlayer.SetRate 按 HTML5 playbackRate 语义保持音高
// （底层走 Media Foundation 的 SetPlaybackRate，实际音质取决于系统解码器）。
package domain

import "math"

// Rates 是全部倍速档（0.25× 逐句看，3× 快速扫片，1× 在索引 3）。
var Rates = []float64{0.25, 0.5, 0.75, 1.0, 1.25, 1.5, 2.0, 3.0}

const oneIndex = 3

// Speed 是倍速档位索引，避免浮点比较与"1.4999999 找不到高亮"。
type Speed int

// SpeedOne 是默认 1×。
const SpeedOne = Speed(oneIndex)

// SpeedFromValue 把任意数值归到最近档位；非有限值、越界值都安全。
func SpeedFromValue(v float64) Speed {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return SpeedOne
	}
	best, bestErr := 0, math.Inf(1)
	for i, rate := range Rates {
		if d := math.Abs(rate - v); d < bestErr {
			best, bestErr = i, d
		}
	}
	return Speed(best)
}

// Value 返回倍速数值。
func (s Speed) Value() float64 {
	i := int(s)
	if i < 0 || i >= len(Rates) {
		return Rates[oneIndex]
	}
	return Rates[i]
}

// Label 返回档位展示文本，如 "1×" / "1.25×"。
func (s Speed) Label() string {
	v := s.Value()
	if v == math.Trunc(v) {
		return formatRate(int(v)) + "×"
	}
	return formatFloat(v) + "×"
}

// Step 前后翻一档，到端点停住（不回绕）。
func (s Speed) Step(up bool) Speed {
	i := int(s)
	if i < 0 || i >= len(Rates) {
		i = oneIndex
	}
	if up {
		if i+1 < len(Rates) {
			i++
		}
	} else if i > 0 {
		i--
	}
	return Speed(i)
}

func formatRate(v int) string {
	if v == 0 {
		return "0"
	}
	out := make([]byte, 0, 12)
	if v < 0 {
		out = append(out, '-')
		v = -v
	}
	var digits [12]byte
	n := len(digits)
	for v > 0 {
		n--
		digits[n] = byte('0' + v%10)
		v /= 10
	}
	return string(out) + string(digits[n:])
}

func formatFloat(v float64) string {
	// 档位都是两位小数以内，用整数拼出稳定文本，避免 fmt 依赖。
	scaled := int(math.Round(v * 100))
	whole := scaled / 100
	frac := scaled % 100
	if frac == 0 {
		return formatRate(whole)
	}
	if frac%10 == 0 {
		return formatRate(whole) + "." + string(byte('0'+frac/10))
	}
	return formatRate(whole) + "." + string(byte('0'+frac/10)) + string(byte('0'+frac%10))
}
