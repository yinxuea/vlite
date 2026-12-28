package domain

import "encoding/json"

// Prefs 是剪贴板工具的私有偏好（存 tool_data["clipboard"].prefs）。
type Prefs struct {
	AutoCapture        bool   `json:"auto_capture"`          // 监听剪贴板变化自动记录
	CaptureImages      bool   `json:"capture_images"`        // 是否保存图片内容
	MaxItems           int    `json:"max_items"`             // 历史容量
	MaxTextChars       int    `json:"max_text_chars"`        // 单条文本最大字符数
	MaxImageBytes      int    `json:"max_image_bytes"`       // 单张 PNG 最大字节数
	AlwaysOnTop        bool   `json:"always_on_top"`         // 窗口始终置顶
	IgnoreSensitive    bool   `json:"ignore_sensitive"`      // 忽略疑似密码/密钥内容
	QuickPickHotkey    string `json:"quick_pick_hotkey"`     // 快选小窗全局热键（off / alt+v / ...）
	QuickPickAutoPaste bool   `json:"quick_pick_auto_paste"` // 选中后尽力自动粘贴到原窗口（实验性）
}

const (
	MaxItemsMin, MaxItemsDefault, MaxItemsMax        = 10, 100, 500
	MaxTextCharsMin, MaxTextCharsDefault, MaxTextMax = 500, 20000, 200000
	MaxImageBytesMin                                 = 64 * 1024
	MaxImageBytesDefault                             = 4 * 1024 * 1024
	MaxImageBytesMax                                 = 16 * 1024 * 1024
)

// DefaultPrefs 返回带默认值的偏好。
func DefaultPrefs() Prefs {
	return Prefs{
		AutoCapture:     true,
		CaptureImages:   true,
		MaxItems:        MaxItemsDefault,
		MaxTextChars:    MaxTextCharsDefault,
		MaxImageBytes:   MaxImageBytesDefault,
		QuickPickHotkey: QuickPickHotkeyDefault,
	}
}

// Normalize 把越界或零值夹回合法范围。
func (p Prefs) Normalize() Prefs {
	d := DefaultPrefs()
	if p.MaxItems <= 0 {
		p.MaxItems = d.MaxItems
	}
	if p.MaxItems < MaxItemsMin {
		p.MaxItems = MaxItemsMin
	}
	if p.MaxItems > MaxItemsMax {
		p.MaxItems = MaxItemsMax
	}
	if p.MaxTextChars <= 0 {
		p.MaxTextChars = d.MaxTextChars
	}
	if p.MaxTextChars < MaxTextCharsMin {
		p.MaxTextChars = MaxTextCharsMin
	}
	if p.MaxTextChars > MaxTextMax {
		p.MaxTextChars = MaxTextMax
	}
	if p.MaxImageBytes <= 0 {
		p.MaxImageBytes = d.MaxImageBytes
	}
	if p.MaxImageBytes < MaxImageBytesMin {
		p.MaxImageBytes = MaxImageBytesMin
	}
	if p.MaxImageBytes > MaxImageBytesMax {
		p.MaxImageBytes = MaxImageBytesMax
	}
	if !validQuickPickHotkey(p.QuickPickHotkey) {
		p.QuickPickHotkey = QuickPickHotkeyDefault
	}
	return p
}

// DecodePrefs 从 JSON 还原偏好：缺失的布尔开关沿用默认值 true，
// 避免老配置或空配置意外关闭自动捕获。
func DecodePrefs(raw json.RawMessage) Prefs {
	p := DefaultPrefs()
	if len(raw) == 0 {
		return p
	}
	var wire struct {
		AutoCapture        *bool   `json:"auto_capture"`
		CaptureImages      *bool   `json:"capture_images"`
		AlwaysOnTop        *bool   `json:"always_on_top"`
		IgnoreSensitive    *bool   `json:"ignore_sensitive"`
		MaxItems           *int    `json:"max_items"`
		MaxTextChars       *int    `json:"max_text_chars"`
		MaxImageBytes      *int    `json:"max_image_bytes"`
		QuickPickHotkey    *string `json:"quick_pick_hotkey"`
		QuickPickAutoPaste *bool   `json:"quick_pick_auto_paste"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return p
	}
	if wire.AutoCapture != nil {
		p.AutoCapture = *wire.AutoCapture
	}
	if wire.CaptureImages != nil {
		p.CaptureImages = *wire.CaptureImages
	}
	if wire.AlwaysOnTop != nil {
		p.AlwaysOnTop = *wire.AlwaysOnTop
	}
	if wire.IgnoreSensitive != nil {
		p.IgnoreSensitive = *wire.IgnoreSensitive
	}
	if wire.MaxItems != nil {
		p.MaxItems = *wire.MaxItems
	}
	if wire.MaxTextChars != nil {
		p.MaxTextChars = *wire.MaxTextChars
	}
	if wire.MaxImageBytes != nil {
		p.MaxImageBytes = *wire.MaxImageBytes
	}
	if wire.QuickPickHotkey != nil {
		p.QuickPickHotkey = *wire.QuickPickHotkey
	}
	if wire.QuickPickAutoPaste != nil {
		p.QuickPickAutoPaste = *wire.QuickPickAutoPaste
	}
	return p.Normalize()
}
