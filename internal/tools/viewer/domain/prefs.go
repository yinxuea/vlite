// Package viewer 的持久化偏好：存在 Config.tool_data["images"] 下，
// 对应 Rust tool-viewer/src/prefs.rs；不占宿主 Config 顶层字段。
package domain

import (
	"encoding/json"

	"github.com/yinxuea/vlite-go/internal/core"
)

// ToolID 是查看器在 Config.tool_data 里的 key，与工具 id 一致。
const ToolID = "images"

const (
	StripHeightDefault = 84.0
	StripHeightMin     = 56.0
	StripHeightMax     = 160.0
)

// ViewerPrefs 是查看器自己的持久化状态（字段名与 Rust ViewerPrefs 对齐）。
type ViewerPrefs struct {
	Fit           bool      `json:"fit"`
	Pos           []float64 `json:"pos,omitempty"`
	Size          []float64 `json:"size,omitempty"`
	Strip         bool      `json:"strip"`
	StripHeight   float64   `json:"strip_height"`
	Pathbar       bool      `json:"pathbar"`
	WrapNav       bool      `json:"wrap_nav"`
	CtrlWheelZoom bool      `json:"ctrl_wheel_zoom"`
	WheelPrompted bool      `json:"wheel_prompted"`
	SlideInterval int       `json:"slide_interval,omitempty"` // 幻灯片间隔（秒），2/3/5
	SlideShuffle  bool      `json:"slide_shuffle,omitempty"`  // 幻灯片随机顺序
	// SingleWindow 为真时，再次打开图片复用已有查看器窗口并替换当前图片；
	// 默认为假：每次打开都新开一个独立窗口（多窗口）。
	SingleWindow bool `json:"single_window,omitempty"`
}

// DefaultPrefs 返回与 Rust ViewerPrefs::default 一致的默认值。
func DefaultPrefs() ViewerPrefs {
	return ViewerPrefs{
		Fit:           true,
		Strip:         true,
		StripHeight:   StripHeightDefault,
		Pathbar:       true,
		WrapNav:       true,
		CtrlWheelZoom: true,
		WheelPrompted: false,
		SlideInterval: 3,
	}
}

// Sanitize 把非法/越界的缩略图条高度与幻灯片间隔夹回合法范围。
func (p *ViewerPrefs) Sanitize() {
	if p.StripHeight <= 0 || p.StripHeight != p.StripHeight { // 0/NaN
		p.StripHeight = StripHeightDefault
	} else if p.StripHeight < StripHeightMin {
		p.StripHeight = StripHeightMin
	} else if p.StripHeight > StripHeightMax {
		p.StripHeight = StripHeightMax
	}
	if !validSlideInterval(p.SlideInterval) {
		p.SlideInterval = 3
	}
}

func validSlideInterval(sec int) bool {
	for _, v := range SlideIntervals {
		if v == sec {
			return true
		}
	}
	return false
}

// GetPrefs 读取查看器偏好（缺省/损坏时回落默认值并做边界校正）。
func GetPrefs(cfg core.ConfigWithLegacy) ViewerPrefs {
	p := DefaultPrefs()
	if raw, ok := cfg.ToolData[ToolID]; ok && len(raw) > 0 {
		var stored ViewerPrefs
		if err := json.Unmarshal(raw, &stored); err == nil {
			// 用默认值打底，再覆盖已解析字段：缺失字段保持默认。
			// 注意：slide_interval omitted 时 stored 为 0，要保留默认 3。
			interval := stored.SlideInterval
			p = stored
			if interval == 0 {
				p.SlideInterval = 3
			}
		}
	}
	p.Sanitize()
	return p
}

// UpdatePrefs 读-改-写查看器偏好（修改后的配置写回 cfg.ToolData）。
func UpdatePrefs(cfg *core.ConfigWithLegacy, change func(*ViewerPrefs)) {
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

// MigratePrefs 把旧版平铺在 Config.Legacy 的字段一次性迁进 tool_data["images"]。
// 返回是否发生了迁移。
func MigratePrefs(cfg *core.ConfigWithLegacy) bool {
	p := GetPrefs(*cfg)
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
	take("image_fit", &p.Fit)
	take("viewer_pos", &p.Pos)
	take("viewer_size", &p.Size)
	take("viewer_strip", &p.Strip)
	take("viewer_strip_height", &p.StripHeight)
	take("viewer_pathbar", &p.Pathbar)
	take("viewer_wrap_nav", &p.WrapNav)
	take("viewer_ctrl_wheel_zoom", &p.CtrlWheelZoom)
	take("viewer_wheel_prompted", &p.WheelPrompted)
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
func (p ViewerPrefs) SizeValue() (w, h float64, ok bool) {
	if len(p.Size) < 2 || p.Size[0] <= 0 || p.Size[1] <= 0 {
		return 0, 0, false
	}
	return p.Size[0], p.Size[1], true
}

// PosValue 返回记忆的窗口位置（x, y），没有记录返回 ok=false。
func (p ViewerPrefs) PosValue() (x, y float64, ok bool) {
	if len(p.Pos) < 2 {
		return 0, 0, false
	}
	return p.Pos[0], p.Pos[1], true
}
