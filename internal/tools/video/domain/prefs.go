// Package domain 的播放器私有偏好：存在 Config.tool_data["video"] 下，
// 对应 Rust tool-video/src/prefs.rs；不占宿主 Config 顶层字段。
package domain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
)

// ToolID 是视频工具在 Config.tool_data 里的 key，与工具 id 一致。
const ToolID = "video"

const (
	minRecordSeconds = 10.0
	finishRatio      = 0.95
	progressTTLSecs  = 30 * 24 * 3600
	progressMax      = 200

	// SubtitleOffsetStepMs 是字幕延迟微调的步长（0.5 秒）；
	// MaxSubtitleOffsetMs 是允许的最大提前/延后量（±10 秒）。
	SubtitleOffsetStepMs = 500
	MaxSubtitleOffsetMs  = 10000
)

// VideoProgress 是一个文件的续播进度（字段名与 Rust VideoProgress 对齐）。
type VideoProgress struct {
	Seconds   float64 `json:"seconds"`
	Duration  float64 `json:"duration"`
	UpdatedAt uint64  `json:"updated_at"`
}

// VideoPrefs 是播放器自己的持久化状态（字段名与 Rust VideoPrefs 对齐）。
type VideoPrefs struct {
	Pos                 []float64                `json:"pos,omitempty"`
	Size                []float64                `json:"size,omitempty"`
	Volume              float64                  `json:"volume"`
	Rate                float64                  `json:"rate"`
	LoopPlay            bool                     `json:"loop_play"` // 与 PlayMode 等价的旧字段，供 Rust 配置读取
	PlayMode            int                      `json:"play_mode"`
	PlaylistSort        int                      `json:"playlist_sort"`
	PlaylistWidth       int                      `json:"playlist_width,omitempty"` // 播放列表侧栏宽度（DIP）
	PlaylistOpen        *bool                    `json:"playlist_open,omitempty"`  // 播放列表展开偏好；nil 表示按同目录视频数自动决定
	Fullscreen          bool                     `json:"fullscreen"`
	AutoSubtitle        bool                     `json:"auto_subtitle"`
	SubtitleSize        int                      `json:"subtitle_size"`
	SubtitleOffsetMs    int                      `json:"subtitle_offset_ms"` // 字幕查询时间偏移，正=提前，负=延后
	SubtitleStyle       int                      `json:"subtitle_style"`
	SubtitleColor       string                   `json:"subtitle_color,omitempty"`    // ""=跟随样式，或 "#RRGGBB" 覆盖
	SubtitlePosition    int                      `json:"subtitle_position,omitempty"` // 底部/顶部/上移避让
	SubtitleOutline     int                      `json:"subtitle_outline,omitempty"`  // 0=无 1=细 2=粗
	BurnSubtitle        bool                     `json:"burn_subtitle"`               // 截图是否叠加当前字幕
	CaptureDir          int                      `json:"capture_dir"`
	CaptureFormat       int                      `json:"capture_format"`
	CaptureNameTemplate int                      `json:"capture_name_template"`
	PlaylistOrder       map[string][]string      `json:"playlist_order,omitempty"`
	Progress            map[string]VideoProgress `json:"progress"`
	Bookmarks           map[string][]Bookmark    `json:"bookmarks,omitempty"`
}

// DefaultPrefs 返回与 Rust VideoPrefs::default 一致的默认值，
// 并补上 Go 版外挂字幕的默认偏好。
func DefaultPrefs() VideoPrefs {
	return VideoPrefs{
		Volume:              1.0,
		Rate:                1.0,
		PlayMode:            PlayModeSequential,
		PlaylistSort:        PlaylistSortName,
		PlaylistWidth:       PlaylistWidthDefault,
		AutoSubtitle:        true,
		SubtitleSize:        2,
		SubtitleOffsetMs:    0,
		SubtitleStyle:       0,
		SubtitleColor:       SubtitleColorAuto,
		SubtitlePosition:    SubtitlePosBottom,
		SubtitleOutline:     1,
		BurnSubtitle:        true,
		CaptureDir:          CaptureDirVideo,
		CaptureFormat:       CaptureFormatPNG,
		CaptureNameTemplate: CaptureNameDefault,
		PlaylistOrder:       map[string][]string{},
		Progress:            map[string]VideoProgress{},
		Bookmarks:           map[string][]Bookmark{},
	}
}

// BookmarksFor 返回某视频已保存的时间书签（路径大小写不敏感）。
func (p VideoPrefs) BookmarksFor(path string) []Bookmark {
	if path == "" || len(p.Bookmarks) == 0 {
		return nil
	}
	return SanitizeBookmarks(p.Bookmarks[ProgressKey(path)], 0, MaxBookmarksPerFile)
}

// SetBookmarks 写入某视频的书签（按路径归一化并限制文件数），空列表删除该条记录。
func (p *VideoPrefs) SetBookmarks(path string, list []Bookmark) {
	if path == "" {
		return
	}
	if p.Bookmarks == nil {
		p.Bookmarks = map[string][]Bookmark{}
	}
	key := ProgressKey(path)
	clean := SanitizeBookmarks(list, 0, MaxBookmarksPerFile)
	if len(clean) == 0 {
		delete(p.Bookmarks, key)
		return
	}
	p.Bookmarks[key] = clean
	if len(p.Bookmarks) > MaxBookmarkFiles {
		keys := make([]string, 0, len(p.Bookmarks))
		for k := range p.Bookmarks {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys[:len(keys)-MaxBookmarkFiles] {
			delete(p.Bookmarks, k)
		}
	}
}

// OrderFor 返回某目录的自定义播放列表顺序（路径大小写不敏感）。
func (p VideoPrefs) OrderFor(dir string) []string {
	if dir == "" || len(p.PlaylistOrder) == 0 {
		return nil
	}
	return append([]string(nil), p.PlaylistOrder[ProgressKey(dir)]...)
}

// SetOrder 写入某目录的自定义播放列表顺序；空列表删除该条记录。
func (p *VideoPrefs) SetOrder(dir string, order []string) {
	if dir == "" {
		return
	}
	if p.PlaylistOrder == nil {
		p.PlaylistOrder = map[string][]string{}
	}
	key := ProgressKey(dir)
	if len(order) == 0 {
		delete(p.PlaylistOrder, key)
		return
	}
	p.PlaylistOrder[key] = append([]string(nil), order...)
	if len(p.PlaylistOrder) > 50 {
		keys := make([]string, 0, len(p.PlaylistOrder))
		for k := range p.PlaylistOrder {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys[:len(keys)-50] {
			delete(p.PlaylistOrder, k)
		}
	}
}

// ClampSubtitleOffsetMs 把字幕查询偏移夹进 ±10 秒。
func ClampSubtitleOffsetMs(ms int) int {
	return max(-MaxSubtitleOffsetMs, min(MaxSubtitleOffsetMs, ms))
}

// FormatSubtitleOffset 把毫秒偏移格式化为带符号的秒数文案（如 +0.5 秒 / -1.0 秒）。
func FormatSubtitleOffset(ms int) string {
	sec := float64(ms) / 1000.0
	if sec > 0 {
		return fmt.Sprintf("+%.1f 秒", sec)
	}
	if sec < 0 {
		return fmt.Sprintf("-%.1f 秒", -sec)
	}
	return "0 秒"
}

// Sanitize 把越界音量、倍速、播放模式、播放列表排序、字幕偏移、截图位置与格式夹回合法范围，
// 同步旧 loop_play 字段，并清理过期/超额进度。静音是窗口内状态，不持久化。
func (p *VideoPrefs) Sanitize() {
	if p.Volume != p.Volume || p.Volume < 0 { // NaN 或负数
		p.Volume = 1.0
	} else if p.Volume > 1 {
		p.Volume = 1.0
	}
	p.Rate = SpeedFromValue(p.Rate).Value()
	p.PlayMode = ClampPlayMode(p.PlayMode)
	p.LoopPlay = PlayModeLoopPlay(p.PlayMode)
	p.PlaylistSort = ClampPlaylistSort(p.PlaylistSort)
	p.PlaylistWidth = ClampPlaylistWidth(p.PlaylistWidth)
	if p.SubtitleSize < 1 || p.SubtitleSize > 3 {
		p.SubtitleSize = 2
	}
	p.SubtitleOffsetMs = ClampSubtitleOffsetMs(p.SubtitleOffsetMs)
	p.SubtitleStyle = ClampSubtitleStyle(p.SubtitleStyle)
	if p.SubtitleColor != SubtitleColorAuto && len(p.SubtitleColor) != 7 {
		p.SubtitleColor = SubtitleColorAuto
	} else if p.SubtitleColor != SubtitleColorAuto {
		if _, err := strconv.ParseUint(strings.TrimPrefix(p.SubtitleColor, "#"), 16, 32); err != nil {
			p.SubtitleColor = SubtitleColorAuto
		}
	}
	p.SubtitlePosition = ClampSubtitlePosition(p.SubtitlePosition)
	p.SubtitleOutline = ClampSubtitleOutline(p.SubtitleOutline)
	p.CaptureDir = ClampCaptureDir(p.CaptureDir)
	p.CaptureFormat = ClampCaptureFormat(p.CaptureFormat)
	p.CaptureNameTemplate = ClampCaptureNameTemplate(p.CaptureNameTemplate)
	cleanOrder := make(map[string][]string, len(p.PlaylistOrder))
	for k, v := range p.PlaylistOrder {
		if key := ProgressKey(k); len(v) > 0 {
			if _, exists := cleanOrder[key]; !exists {
				cleanOrder[key] = append([]string(nil), v...)
			}
		}
	}
	if len(cleanOrder) > 50 {
		keys := make([]string, 0, len(cleanOrder))
		for k := range cleanOrder {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys[:len(keys)-50] {
			delete(cleanOrder, k)
		}
	}
	p.PlaylistOrder = cleanOrder
	if p.Progress == nil {
		p.Progress = map[string]VideoProgress{}
	}
	if p.Bookmarks == nil {
		p.Bookmarks = map[string][]Bookmark{}
	} else {
		clean := make(map[string][]Bookmark, len(p.Bookmarks))
		for k, list := range p.Bookmarks {
			key := ProgressKey(k)
			if entries := SanitizeBookmarks(list, 0, MaxBookmarksPerFile); len(entries) > 0 {
				if _, exists := clean[key]; !exists {
					clean[key] = entries
				}
			}
		}
		if len(clean) > MaxBookmarkFiles {
			keys := make([]string, 0, len(clean))
			for k := range clean {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys[:len(keys)-MaxBookmarkFiles] {
				delete(clean, k)
			}
		}
		p.Bookmarks = clean
	}
	p.Prune(uint64(time.Now().Unix()))
}

// Resume 返回值得续播的位置：不过短、没看完、没过期。
func (p VideoPrefs) Resume(path string, now uint64) (float64, bool) {
	e, ok := p.Progress[ProgressKey(path)]
	if !ok {
		return 0, false
	}
	fresh := now >= e.UpdatedAt && now-e.UpdatedAt <= progressTTLSecs || e.UpdatedAt > now
	ratio := 0.0
	if e.Duration > 0 {
		ratio = e.Seconds / e.Duration
	}
	if fresh && e.Seconds >= minRecordSeconds && ratio < finishRatio {
		return e.Seconds, true
	}
	return 0, false
}

// Record 记录进度；不值得记或已看完时删除旧记录。
func (p *VideoPrefs) Record(path string, seconds, duration float64, now uint64) {
	if seconds != seconds || seconds <= 0 || duration < 0 {
		return
	}
	ratio := 0.0
	if duration > 0 {
		ratio = seconds / duration
	}
	key := ProgressKey(path)
	if seconds < minRecordSeconds || ratio >= finishRatio {
		delete(p.Progress, key)
		return
	}
	if p.Progress == nil {
		p.Progress = map[string]VideoProgress{}
	}
	p.Progress[key] = VideoProgress{Seconds: seconds, Duration: duration, UpdatedAt: now}
	p.Prune(now)
}

// Prune 按 TTL 与 200 条上限清理（淘汰最久没更新的）。
func (p *VideoPrefs) Prune(now uint64) {
	for k, e := range p.Progress {
		stale := now >= e.UpdatedAt && now-e.UpdatedAt > progressTTLSecs
		if stale {
			delete(p.Progress, k)
		}
	}
	for len(p.Progress) > progressMax {
		var oldest string
		var oldestAt uint64
		first := true
		for k, e := range p.Progress {
			if first || e.UpdatedAt < oldestAt {
				oldest, oldestAt, first = k, e.UpdatedAt, false
			}
		}
		delete(p.Progress, oldest)
	}
}

// ProgressKey 规范化续播记录的 key：Windows 路径大小写不敏感，统一小写。
func ProgressKey(path string) string {
	return strings.ToLower(path)
}

// storedPrefsFields 读取 tool_data["video"] 中是否显式写了 play_mode / loop_play，
// 供旧配置兼容与 legacy 字段迁移判断优先级。
func storedPrefsFields(cfg core.ConfigWithLegacy) (playMode *int, loopPlay *bool) {
	raw, ok := cfg.ToolData[ToolID]
	if !ok || len(raw) == 0 {
		return nil, nil
	}
	var stored struct {
		PlayMode *int  `json:"play_mode"`
		LoopPlay *bool `json:"loop_play"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, nil
	}
	return stored.PlayMode, stored.LoopPlay
}

// GetPrefs 读取视频偏好（缺省/损坏时回落默认值并做边界校正）。
func GetPrefs(cfg core.ConfigWithLegacy) VideoPrefs {
	p := DefaultPrefs()
	if raw, ok := cfg.ToolData[ToolID]; ok && len(raw) > 0 {
		var stored struct {
			VideoPrefs
			AutoSubtitle     *bool   `json:"auto_subtitle"`
			BurnSubtitle     *bool   `json:"burn_subtitle"`
			PlayMode         *int    `json:"play_mode"`
			LoopPlay         *bool   `json:"loop_play"`
			SubtitleColor    *string `json:"subtitle_color"`
			SubtitlePosition *int    `json:"subtitle_position"`
			SubtitleOutline  *int    `json:"subtitle_outline"`
		}
		if err := json.Unmarshal(raw, &stored); err == nil {
			// 用默认值打底，再覆盖已解析字段：缺失字段保持默认。
			p.Volume = stored.Volume
			p.Rate = stored.Rate
			p.Fullscreen = stored.Fullscreen
			p.Pos = stored.Pos
			p.Size = stored.Size
			p.SubtitleSize = stored.SubtitleSize
			p.SubtitleOffsetMs = stored.SubtitleOffsetMs
			p.SubtitleStyle = stored.SubtitleStyle
			if stored.SubtitleColor != nil {
				p.SubtitleColor = *stored.SubtitleColor
			}
			if stored.SubtitlePosition != nil {
				p.SubtitlePosition = *stored.SubtitlePosition
			}
			if stored.SubtitleOutline != nil {
				p.SubtitleOutline = *stored.SubtitleOutline
			}
			p.PlaylistSort = stored.PlaylistSort
			if stored.PlaylistWidth > 0 {
				p.PlaylistWidth = stored.PlaylistWidth
			}
			if stored.PlaylistOpen != nil {
				v := *stored.PlaylistOpen
				p.PlaylistOpen = &v
			}
			p.CaptureDir = stored.CaptureDir
			p.CaptureFormat = stored.CaptureFormat
			p.CaptureNameTemplate = stored.CaptureNameTemplate
			if stored.PlayMode != nil {
				p.PlayMode = *stored.PlayMode
			} else if stored.LoopPlay != nil {
				// 旧配置只有 loop_play：false→播完停止，true→同目录连播。
				p.PlayMode = PlayModeFromLegacy(*stored.LoopPlay)
			}
			if stored.AutoSubtitle != nil {
				p.AutoSubtitle = *stored.AutoSubtitle
			}
			if stored.BurnSubtitle != nil {
				p.BurnSubtitle = *stored.BurnSubtitle
			}
			if stored.Progress != nil {
				p.Progress = stored.Progress
			}
			if stored.Bookmarks != nil {
				p.Bookmarks = stored.Bookmarks
			}
			if stored.PlaylistOrder != nil {
				p.PlaylistOrder = stored.PlaylistOrder
			}
		}
	}
	p.Sanitize()
	return p
}

// UpdatePrefs 读-改-写视频偏好（修改后的配置写回 cfg.ToolData）。
func UpdatePrefs(cfg *core.ConfigWithLegacy, change func(*VideoPrefs)) {
	p := GetPrefs(*cfg)
	change(&p)
	p.Sanitize()
	raw, err := json.Marshal(p)
	if err != nil {
		return
	}
	if cfg.ToolData == nil {
		cfg.ToolData = map[string]json.RawMessage{}
	}
	cfg.ToolData[ToolID] = raw
}

// MigratePrefs 把旧版平铺在 Config.Legacy 的 video_* 字段一次性迁进 tool_data["video"]。
func MigratePrefs(cfg *core.ConfigWithLegacy) bool {
	p := GetPrefs(*cfg)
	storedMode, storedLoop := storedPrefsFields(*cfg)
	_, hasLegacyLoop := cfg.Legacy["video_loop"]
	changed := false
	take := func(key string, dst any) {
		raw, ok := cfg.Legacy[key]
		if !ok {
			return
		}
		changed = true
		_ = json.Unmarshal(raw, dst)
		delete(cfg.Legacy, key)
	}
	take("video_pos", &p.Pos)
	take("video_size", &p.Size)
	take("video_volume", &p.Volume)
	take("video_rate", &p.Rate)
	take("video_loop", &p.LoopPlay)
	take("video_fullscreen", &p.Fullscreen)
	take("video_progress", &p.Progress)
	// 仅当 tool_data 里没有更晚的 play_mode / loop_play 时，才用迁进来的
	// video_loop 反推播放模式；否则以 tool_data 为准。
	if hasLegacyLoop && storedMode == nil && storedLoop == nil {
		p.PlayMode = PlayModeFromLegacy(p.LoopPlay)
	}
	if changed {
		p.Sanitize()
		raw, err := json.Marshal(p)
		if err == nil {
			if cfg.ToolData == nil {
				cfg.ToolData = map[string]json.RawMessage{}
			}
			cfg.ToolData[ToolID] = raw
		}
	}
	return changed
}

// SizeValue 返回记忆的窗口尺寸（宽, 高），没有记录返回 ok=false。
func (p VideoPrefs) SizeValue() (w, h float64, ok bool) {
	if len(p.Size) < 2 || p.Size[0] <= 0 || p.Size[1] <= 0 {
		return 0, 0, false
	}
	return p.Size[0], p.Size[1], true
}

// PosValue 返回记忆的窗口位置（x, y），没有记录返回 ok=false。
func (p VideoPrefs) PosValue() (x, y float64, ok bool) {
	if len(p.Pos) < 2 {
		return 0, 0, false
	}
	return p.Pos[0], p.Pos[1], true
}
