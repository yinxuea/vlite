// Package core 是 VLite 的纯领域层：自然排序与配置读写，零 UI、零 Win32。
// 本文件对应 Rust 的 crates/vlite-core/src/natural.rs，行为由 golden_natural.json 冻结。
package core

import (
	"sort"
	"strings"
	"unicode"
)

// segment 是一段数字或文本。数字段按数值比较，文本段按小写字典序比较。
type segment struct {
	num   uint64
	text  string
	isNum bool
}

// splitSegments 把字符串切成数字段/文本段，等价于 Rust 的 segments()。
// Rust 用 ch.is_ascii_digit()：只认 ASCII 0-9，非 ASCII 数字（如全角）算文本。
func splitSegments(s string) []segment {
	var out []segment
	var buf []rune
	inDigits := false

	flush := func() {
		if len(buf) == 0 {
			return
		}
		str := string(buf)
		if inDigits {
			n, err := parseU64Sat(str)
			if err != nil {
				n = ^uint64(0) // 超长数字段当极大值，避免溢出排序错乱
			}
			out = append(out, segment{num: n, isNum: true})
		} else {
			out = append(out, segment{text: strings.ToLower(str)})
		}
		buf = buf[:0]
	}

	for _, ch := range s {
		isDigit := ch >= '0' && ch <= '9'
		if isDigit != inDigits && len(buf) > 0 {
			flush()
		}
		inDigits = isDigit
		buf = append(buf, ch)
	}
	flush()
	return out
}

// parseU64Sat 解析非负整数，等价于 Rust str::parse::<u64>()。
func parseU64Sat(s string) (uint64, error) {
	var n uint64
	for _, ch := range s {
		d := uint64(ch - '0')
		if n > (^uint64(0)-d)/10 {
			return 0, errOverflow
		}
		n = n*10 + d
	}
	return n, nil
}

type overflowErr struct{}

func (overflowErr) Error() string { return "u64 overflow" }

var errOverflow overflowErr

// NaturalCmp 自然序比较：2.png 排在 10.png 前。返回 -1/0/1。
// 与 Rust natural_cmp 一致：数字段按数值，其余按小写字典序，数字段排在文本段之前。
func NaturalCmp(a, b string) int {
	sa, sb := splitSegments(a), splitSegments(b)
	n := len(sa)
	if len(sb) < n {
		n = len(sb)
	}
	for i := 0; i < n; i++ {
		x, y := sa[i], sb[i]
		var ord int
		switch {
		case x.isNum && y.isNum:
			ord = cmpUint(x.num, y.num)
		case !x.isNum && !y.isNum:
			ord = strings.Compare(x.text, y.text)
		case x.isNum && !y.isNum:
			ord = -1 // 数字段排在文本段之前，与资源管理器一致
		default:
			ord = 1
		}
		if ord != 0 {
			return ord
		}
	}
	// 前缀相同：短的在前（a < a2）
	return cmpInt(len(sa), len(sb))
}

// CompareNames 按"主名 + 扩展名"两段比较，等价于 Rust compare_names。
// 直接把整串丢进自然序会出错：a.png 的文本段是 a.png，a2b2.png 的是 a，
// 于是 a.png 反而排后面。先比主名再比扩展名才符合直觉。
func CompareNames(a, b string) int {
	stemA, extA := splitExt(a)
	stemB, extB := splitExt(b)
	if c := NaturalCmp(stemA, stemB); c != 0 {
		return c
	}
	return strings.Compare(strings.ToLower(extA), strings.ToLower(extB))
}

func splitExt(name string) (stem, ext string) {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i], name[i:]
	}
	return name, ""
}

// DisplayPath 展示用完整路径：统一成反斜杠，等价于 Rust display_path。
func DisplayPath(path string) string {
	return strings.ReplaceAll(path, "/", "\\")
}

// FileName 取路径最后一段文件名，等价于 Rust file_name。
func FileName(path string) string {
	// Windows 分隔符与正斜杠都可能是输入（命令行参数两种都来）。
	path = strings.ReplaceAll(path, "\\", "/")
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}
	// Rust 对非 UTF-8 用替换字符；Go string 天然是 UTF-8，输入已是合法串。
	return path
}

// SortNames 按 CompareNames 稳定排序，返回新切片。
func SortNames(names []string) []string {
	out := append([]string(nil), names...)
	sort.SliceStable(out, func(i, j int) bool {
		return CompareNames(out[i], out[j]) < 0
	})
	return out
}

// SortNatural 按 NaturalCmp 稳定排序，返回新切片。
func SortNatural(names []string) []string {
	out := append([]string(nil), names...)
	sort.SliceStable(out, func(i, j int) bool {
		return NaturalCmp(out[i], out[j]) < 0
	})
	return out
}

func cmpUint(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// 引用 unicode 以避免未使用：Rust strings.ToLower 与 Go strings.ToLower 都按 Unicode 简单映射，
// 这里保留检查点，供差分测试暴露大小写折叠差异（如土耳其 i、ß）。
var _ = unicode.ToLower
