// Package domain 的同目录视频列表：按文件名或修改时间排序、取相邻文件，
// 对应 Rust player/playlist.rs；排序模式由 VideoPrefs.PlaylistSort 持久化。
package domain

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 播放列表排序枚举，与 VideoPrefs.PlaylistSort（JSON playlist_sort）一致。
const (
	PlaylistSortName   = 0 // 文件名小写升序（默认，保持既有行为）
	PlaylistSortNewest = 1 // 修改时间倒序（最新优先）
	PlaylistSortOldest = 2 // 修改时间正序（最早优先）
	playlistSortMax    = PlaylistSortOldest
)

// ClampPlaylistSort 把越界排序模式夹回 0..2。
func ClampPlaylistSort(mode int) int {
	if mode < PlaylistSortName {
		return PlaylistSortName
	}
	if mode > playlistSortMax {
		return playlistSortMax
	}
	return mode
}

// NextPlaylistSort 按「文件名 → 最新优先 → 最早优先 → 文件名」循环切换。
func NextPlaylistSort(mode int) int {
	return (ClampPlaylistSort(mode) + 1) % (playlistSortMax + 1)
}

// 播放列表侧栏宽度（DIP）：默认比早期的 200px 更宽松，可拖动右边缘自定义，
// 夹在 [PlaylistWidthMin, PlaylistWidthMax] 内避免过窄看不清文件名或挤占画面。
const (
	PlaylistWidthMin     = 180
	PlaylistWidthDefault = 240
	PlaylistWidthMax     = 420
)

// ClampPlaylistWidth 把侧栏宽度夹到允许范围。
func ClampPlaylistWidth(v int) int {
	if v < PlaylistWidthMin {
		return PlaylistWidthMin
	}
	if v > PlaylistWidthMax {
		return PlaylistWidthMax
	}
	return v
}

// PlaylistSortLabel 返回设置按钮上显示的当前排序模式名。
func PlaylistSortLabel(mode int) string {
	switch ClampPlaylistSort(mode) {
	case PlaylistSortNewest:
		return "最新修改"
	case PlaylistSortOldest:
		return "最早修改"
	default:
		return "按文件名"
	}
}

// PlaylistSortDesc 返回设置行的排序模式说明。
func PlaylistSortDesc(mode int) string {
	switch ClampPlaylistSort(mode) {
	case PlaylistSortNewest:
		return "当前：同目录视频按修改时间从新到旧排列。点击切换到最早优先。"
	case PlaylistSortOldest:
		return "当前：同目录视频按修改时间从旧到新排列。点击切换到按文件名。"
	default:
		return "当前：同目录视频按文件名（不区分大小写）排列。点击切换到最新优先。"
	}
}

// VideoExtensions 是本工具负责的扩展名（带点），descriptor 与拖放校验共用。
// 覆盖 Windows Media Foundation 常见视频容器；本机缺解码器时由 openerror 分类提示。
var VideoExtensions = []string{
	".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".m4v",
	".mpg", ".mpeg", ".3gp", ".ts", ".webm", ".vob",
}

// IsVideo 判断拖入的文件是不是本工具能播的视频（大小写不敏感）。
func IsVideo(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range VideoExtensions {
		if ext == e {
			return true
		}
	}
	return false
}

// sortKey 用小写文件名排序，与 Windows 资源管理器的顺序一致。
func sortKey(path string) string {
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) || name == "" {
		return strings.ToLower(path)
	}
	return strings.ToLower(name)
}

// Siblings 返回目录里所有视频文件，按文件名（小写）排序。读不到目录时返回空表。
func Siblings(dir string) []string {
	return SiblingsSorted(dir, PlaylistSortName)
}

// SiblingsSorted 按 sortMode 返回同目录视频文件；读不到目录时返回空表。
// 修改时间相同（含 os.Stat 失败记为 0）时统一用文件名小写序稳定兜底。
func SiblingsSorted(dir string, sortMode int) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		path  string
		key   string
		mtime int64
	}
	var out []item
	for _, e := range entries {
		if e.IsDir() || !IsVideo(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		var mtime int64
		if info, err := os.Stat(path); err == nil {
			mtime = info.ModTime().UnixNano()
		}
		out = append(out, item{path: path, key: sortKey(path), mtime: mtime})
	}
	mode := ClampPlaylistSort(sortMode)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		// 文件名优先模式，或时间排序但 mtime 相同：按文件名小写序兜底。
		if mode == PlaylistSortName || a.mtime == b.mtime {
			if a.key != b.key {
				return a.key < b.key
			}
			return strings.ToLower(a.path) < strings.ToLower(b.path)
		}
		if mode == PlaylistSortNewest {
			return a.mtime > b.mtime
		}
		return a.mtime < b.mtime
	})
	paths := make([]string, len(out))
	for i, it := range out {
		paths[i] = it.path
	}
	return paths
}

// SiblingsCustom 按自定义顺序返回同目录视频：先按 order 中仍存在的文件排列，
// 新出现的视频按当前排序模式追加到末尾；重复与大小写差异自动去重。
func SiblingsCustom(dir string, order []string, sortMode int) []string {
	existing := SiblingsSorted(dir, sortMode)
	byLower := make(map[string]string, len(existing))
	for _, p := range existing {
		byLower[strings.ToLower(p)] = p
	}
	out := make([]string, 0, len(existing))
	seen := make(map[string]bool, len(existing))
	for _, p := range order {
		if full, ok := byLower[strings.ToLower(p)]; ok && !seen[strings.ToLower(full)] {
			out = append(out, full)
			seen[strings.ToLower(full)] = true
		}
	}
	for _, p := range existing {
		if !seen[strings.ToLower(p)] {
			out = append(out, p)
			seen[strings.ToLower(p)] = true
		}
	}
	return out
}

// Neighbor 返回当前文件的上/下一个（step = +1 / -1）。
// wrap 为真时到头回卷（连播用），为假时到头返回 ""（手动翻页用）。
func Neighbor(list []string, current string, step int, wrap bool) string {
	if len(list) == 0 || step == 0 {
		return ""
	}
	key := strings.ToLower(current)
	index := -1
	for i, p := range list {
		if strings.ToLower(p) == key {
			index = i
			break
		}
	}
	if index < 0 {
		return ""
	}
	target := index + step
	if target < 0 || target >= len(list) {
		if !wrap {
			return ""
		}
		target = ((target % len(list)) + len(list)) % len(list)
	}
	return list[target]
}
