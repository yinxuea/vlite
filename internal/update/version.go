// Package update 实现 VLite 的在线更新：从 GitHub 公开仓库读取最新 Release，
// 选择 Windows x64 资产，下载并校验 SHA-256，解压暂存，再由更新助手进程替换当前 exe。
// 本包不依赖 MyGo，与界面无关，便于单测。
package update

import (
	"fmt"
	"strconv"
	"strings"
)

// Version 是 SemVer 2.0.0 的解析结果（忽略 build metadata）。
type Version struct {
	Major, Minor, Patch int
	Pre                 []string
}

// ParseVersion 解析形如 "v0.2.0" / "0.2.0-beta.1" 的版本号。
// 只接受三段式 MAJOR.MINOR.PATCH（可带 v 前缀、-prerelease、+build）。
func ParseVersion(s string) (Version, error) {
	raw := strings.TrimSpace(s)
	v := raw
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		v = v[1:]
	}
	if v == "" {
		return Version{}, fmt.Errorf("空的版本号")
	}
	if i := strings.IndexByte(v, '+'); i >= 0 {
		if i == len(v)-1 {
			return Version{}, fmt.Errorf("版本号 %q 的构建元数据为空", raw)
		}
		v = v[:i]
	}
	var pre []string
	if i := strings.IndexByte(v, '-'); i >= 0 {
		p := v[i+1:]
		v = v[:i]
		if p == "" {
			return Version{}, fmt.Errorf("版本号 %q 的预发布标识为空", raw)
		}
		pre = strings.Split(p, ".")
		for _, id := range pre {
			if id == "" {
				return Version{}, fmt.Errorf("版本号 %q 的预发布标识为空", raw)
			}
			if allDigits(id) && len(id) > 1 && id[0] == '0' {
				return Version{}, fmt.Errorf("版本号 %q 的预发布数字标识 %q 带前导零", raw, id)
			}
		}
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("版本号 %q 不是 MAJOR.MINOR.PATCH 格式", raw)
	}
	var nums [3]int
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return Version{}, fmt.Errorf("版本号 %q 的数字段 %q 非法", raw, p)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Version{}, fmt.Errorf("版本号 %q 的数字段 %q 非法", raw, p)
		}
		nums[i] = n
	}
	return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Pre: pre}, nil
}

// IsPrerelease 报告是否为预发布版本。
func (v Version) IsPrerelease() bool { return len(v.Pre) > 0 }

// Compare 按 SemVer 2.0.0 优先级比较两个版本：a<b 返回 -1，相等返回 0，a>b 返回 1。
// 预发布版本低于同版本的正式版；build metadata 已在解析时忽略。
func (a Version) Compare(b Version) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmpInt(a.Patch, b.Patch); c != 0 {
		return c
	}
	switch {
	case len(a.Pre) == 0 && len(b.Pre) == 0:
		return 0
	case len(a.Pre) == 0:
		return 1
	case len(b.Pre) == 0:
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		x, y := a.Pre[i], b.Pre[i]
		if x == y {
			continue
		}
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		switch {
		case xerr == nil && yerr == nil:
			if c := cmpInt(xn, yn); c != 0 {
				return c
			}
		case xerr == nil:
			return -1 // 数字标识符低于字母标识符
		case yerr == nil:
			return 1
		default:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(a.Pre), len(b.Pre))
}

// IsNewer 报告 latest 是否比 current 新。两者都必须是合法版本号。
func IsNewer(latest, current string) (bool, error) {
	lv, err := ParseVersion(latest)
	if err != nil {
		return false, fmt.Errorf("远端版本号无效: %w", err)
	}
	cv, err := ParseVersion(current)
	if err != nil {
		return false, fmt.Errorf("当前版本号无效: %w", err)
	}
	return lv.Compare(cv) > 0, nil
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
