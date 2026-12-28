// 视频时间书签（标记点）的纯逻辑：按文件持久化、吸附去重、上下跳转与进度条刻度。
// 不依赖 MyGo，便于单测与偏好往返校验。
package domain

import (
	"math"
	"sort"
)

const (
	// BookmarkSnapSeconds 是判定"当前位置已有书签"的吸附容差（秒）。
	BookmarkSnapSeconds = 1.0
	// MaxBookmarksPerFile 是单个视频允许保存的书签上限。
	MaxBookmarksPerFile = 50
	// MaxBookmarkFiles 是保留书签的视频文件数上限。
	MaxBookmarkFiles = 200
)

// Bookmark 是一个视频内的时间标记；Label 为空时界面用 Clock 显示时间码。
type Bookmark struct {
	Seconds float64 `json:"seconds"`
	Label   string  `json:"label,omitempty"`
}

// Clock 返回书签时间码（与播放时间码格式一致）。
func (b Bookmark) Clock() string { return Clock(b.Seconds) }

// SanitizeBookmarks 丢弃 NaN/负数/超出时长的条目，按时间升序去重并夹到 limit 条。
func SanitizeBookmarks(list []Bookmark, duration float64, limit int) []Bookmark {
	if limit <= 0 {
		return nil
	}
	out := make([]Bookmark, 0, len(list))
	for _, b := range list {
		if math.IsNaN(b.Seconds) || math.IsInf(b.Seconds, 0) || b.Seconds < 0 {
			continue
		}
		if duration > 0 && b.Seconds > duration {
			continue
		}
		b.Seconds = math.Round(b.Seconds*100) / 100
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seconds < out[j].Seconds })
	dedup := out[:0]
	for _, b := range out {
		if len(dedup) > 0 && b.Seconds-dedup[len(dedup)-1].Seconds < BookmarkSnapSeconds/10 {
			continue
		}
		dedup = append(dedup, b)
	}
	if len(dedup) > limit {
		dedup = dedup[len(dedup)-limit:]
	}
	return dedup
}

// BookmarkIndexNear 返回 at 附近 ±snap 秒内的书签下标，没有则 -1。
func BookmarkIndexNear(list []Bookmark, at, snap float64) int {
	if snap <= 0 {
		snap = BookmarkSnapSeconds
	}
	best, bestDist := -1, snap+1e-9
	for i, b := range list {
		if d := math.Abs(b.Seconds - at); d <= bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

// ToggleBookmark 在当前位置 ±snap 秒内切换书签：命中则移除，否则新增。
// 返回新列表与是否变为"已添加"。
func ToggleBookmark(list []Bookmark, at, duration float64) ([]Bookmark, bool) {
	if math.IsNaN(at) || math.IsInf(at, 0) || at < 0 {
		return list, false
	}
	at = math.Round(at*100) / 100
	if i := BookmarkIndexNear(list, at, BookmarkSnapSeconds); i >= 0 {
		out := make([]Bookmark, 0, len(list)-1)
		out = append(out, list[:i]...)
		out = append(out, list[i+1:]...)
		return out, false
	}
	out := append(append([]Bookmark(nil), list...), Bookmark{Seconds: at})
	return SanitizeBookmarks(out, duration, MaxBookmarksPerFile), true
}

// NextBookmark 从 at 出发按 dir（+1 向后 / -1 向前）找下一个书签，到末尾回绕。
// 与当前位置 ±snap 内的书签视为"当前书签"，会被跳过。
func NextBookmark(list []Bookmark, at float64, dir int, snap float64) (Bookmark, bool) {
	if len(list) == 0 || dir == 0 {
		return Bookmark{}, false
	}
	if snap <= 0 {
		snap = BookmarkSnapSeconds
	}
	cur := BookmarkIndexNear(list, at, snap)
	if dir > 0 {
		for i := cur + 1; i < len(list); i++ {
			if list[i].Seconds > at+snap {
				return list[i], true
			}
		}
		return list[0], true
	}
	start := cur
	if start < 0 {
		start = len(list)
	}
	for i := start - 1; i >= 0; i-- {
		if list[i].Seconds < at-snap {
			return list[i], true
		}
	}
	return list[len(list)-1], true
}

// BookmarkRatios 把书签时间码映射为进度条 [0,1] 比例；时长未知时返回空。
func BookmarkRatios(list []Bookmark, duration float64) []float64 {
	if duration <= 0 || len(list) == 0 {
		return nil
	}
	out := make([]float64, 0, len(list))
	for _, b := range list {
		if b.Seconds < 0 || b.Seconds > duration {
			continue
		}
		out = append(out, SeekRatio(b.Seconds, duration))
	}
	return out
}
