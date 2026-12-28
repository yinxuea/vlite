package domain

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
)

// 旧版平铺在 Legacy 的偏好一次性迁进 tool_data["images"]，并清理旧键。
func TestMigratePrefsLegacyKeys(t *testing.T) {
	cfg := core.DefaultConfig()
	cfg.Legacy = map[string]json.RawMessage{
		"image_fit":              json.RawMessage("false"),
		"viewer_pos":             json.RawMessage("[-320.5, 120]"),
		"viewer_size":            json.RawMessage("[1024, 768]"),
		"viewer_strip":           json.RawMessage("false"),
		"viewer_strip_height":    json.RawMessage("24"), // 低于下限，须夹到 56
		"viewer_pathbar":         json.RawMessage("false"),
		"viewer_wrap_nav":        json.RawMessage("false"),
		"viewer_ctrl_wheel_zoom": json.RawMessage("false"),
		"viewer_wheel_prompted":  json.RawMessage("true"),
		"unrelated_legacy_key":   json.RawMessage(`"keep"`),
	}
	if !MigratePrefs(&cfg) {
		t.Fatal("first MigratePrefs should report migration")
	}
	got := GetPrefs(cfg)
	if got.Fit || got.Strip || got.Pathbar || got.WrapNav || got.CtrlWheelZoom || !got.WheelPrompted {
		t.Errorf("migrated bools wrong: %+v", got)
	}
	if got.StripHeight != StripHeightMin {
		t.Errorf("sanitized strip height = %v, want %v", got.StripHeight, StripHeightMin)
	}
	if got.SlideInterval != 3 {
		t.Errorf("slide interval = %d, want default 3", got.SlideInterval)
	}
	if x, y, ok := got.PosValue(); !ok || x != -320.5 || y != 120 {
		t.Errorf("migrated pos = (%v,%v,%v)", x, y, ok)
	}
	if w, h, ok := got.SizeValue(); !ok || w != 1024 || h != 768 {
		t.Errorf("migrated size = (%v,%v,%v)", w, h, ok)
	}
	for _, key := range []string{
		"image_fit", "viewer_pos", "viewer_size", "viewer_strip", "viewer_strip_height",
		"viewer_pathbar", "viewer_wrap_nav", "viewer_ctrl_wheel_zoom", "viewer_wheel_prompted",
	} {
		if _, ok := cfg.Legacy[key]; ok {
			t.Errorf("legacy key %q was not deleted", key)
		}
	}
	if _, ok := cfg.Legacy["unrelated_legacy_key"]; !ok {
		t.Error("unrelated legacy key should be preserved")
	}
	raw := cfg.ToolData[ToolID]
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("tool_data[%q] = %q: %v", ToolID, raw, err)
	}
	if stored["strip_height"] != float64(StripHeightMin) {
		t.Errorf("stored strip_height = %v, want %v", stored["strip_height"], StripHeightMin)
	}
	before := string(raw)
	if MigratePrefs(&cfg) {
		t.Error("second MigratePrefs should return false")
	}
	if string(cfg.ToolData[ToolID]) != before {
		t.Error("second MigratePrefs should not rewrite tool_data")
	}
}

// tool_data["images"] 损坏时回落默认值。
func TestGetPrefsCorruptToolData(t *testing.T) {
	for _, raw := range []string{`{not json`, `[]`, `123`, `""`} {
		cfg := core.DefaultConfig()
		cfg.ToolData[ToolID] = json.RawMessage(raw)
		if got := GetPrefs(cfg); !reflect.DeepEqual(got, DefaultPrefs()) {
			t.Errorf("corrupt %q gave %+v, want %+v", raw, got, DefaultPrefs())
		}
	}
}

// UpdatePrefs 在 ToolData 为 nil 时自行初始化并写回。
func TestUpdatePrefsWithNilToolData(t *testing.T) {
	var cfg core.ConfigWithLegacy
	if cfg.ToolData != nil {
		t.Fatal("expected nil ToolData")
	}
	UpdatePrefs(&cfg, func(p *ViewerPrefs) {
		p.Strip = false
		p.StripHeight = 10 // 低于下限
		p.SlideInterval = 5
	})
	if cfg.ToolData == nil {
		t.Fatal("UpdatePrefs should allocate ToolData")
	}
	got := GetPrefs(cfg)
	if got.Strip || got.StripHeight != StripHeightMin || got.SlideInterval != 5 {
		t.Errorf("updated prefs = %+v", got)
	}
	if !got.Fit || got.SlideInterval != 5 {
		t.Errorf("defaults lost on update: %+v", got)
	}
}

// Sanitize 处理 NaN、越界高度与非法幻灯片间隔。
func TestViewerPrefsSanitizeValues(t *testing.T) {
	heights := []struct {
		in, want float64
	}{
		{math.NaN(), StripHeightDefault},
		{0, StripHeightDefault},
		{-10, StripHeightDefault},
		{1, StripHeightMin},
		{30, StripHeightMin},
		{StripHeightMin, StripHeightMin},
		{StripHeightDefault, StripHeightDefault},
		{120, 120},
		{999, StripHeightMax},
	}
	for _, c := range heights {
		p := ViewerPrefs{StripHeight: c.in, SlideInterval: 3}
		p.Sanitize()
		if math.IsNaN(c.in) {
			if p.StripHeight != StripHeightDefault {
				t.Errorf("Sanitize NaN height = %v, want %v", p.StripHeight, StripHeightDefault)
			}
		} else if p.StripHeight != c.want {
			t.Errorf("Sanitize height %v = %v, want %v", c.in, p.StripHeight, c.want)
		}
	}
	intervals := []struct {
		in, want int
	}{
		{0, 3}, {-1, 3}, {1, 3}, {2, 2}, {3, 3}, {4, 3}, {5, 5}, {99, 3},
	}
	for _, c := range intervals {
		p := ViewerPrefs{StripHeight: StripHeightDefault, SlideInterval: c.in}
		p.Sanitize()
		if p.SlideInterval != c.want {
			t.Errorf("Sanitize interval %d = %d, want %d", c.in, p.SlideInterval, c.want)
		}
	}
}

// SizeValue 拒绝过短或非正的尺寸；PosValue 保留副屏的负坐标。
func TestSizeAndPosValues(t *testing.T) {
	sizes := []struct {
		in     []float64
		wantW  float64
		wantH  float64
		wantOK bool
	}{
		{nil, 0, 0, false},
		{[]float64{800}, 0, 0, false},
		{[]float64{0, 600}, 0, 0, false},
		{[]float64{800, 0}, 0, 0, false},
		{[]float64{-800, 600}, 0, 0, false},
		{[]float64{800, 600}, 800, 600, true},
		{[]float64{800, 600, 120}, 800, 600, true},
	}
	for _, c := range sizes {
		w, h, ok := (ViewerPrefs{Size: c.in}).SizeValue()
		if ok != c.wantOK || (ok && (w != c.wantW || h != c.wantH)) {
			t.Errorf("SizeValue(%v) = (%v,%v,%v), want (%v,%v,%v)", c.in, w, h, ok, c.wantW, c.wantH, c.wantOK)
		}
	}
	poses := []struct {
		in     []float64
		wantX  float64
		wantY  float64
		wantOK bool
	}{
		{nil, 0, 0, false},
		{[]float64{-1920}, 0, 0, false},
		{[]float64{-2560.5, -144}, -2560.5, -144, true},
		{[]float64{10, -20}, 10, -20, true},
		{[]float64{0, 0}, 0, 0, true},
	}
	for _, c := range poses {
		x, y, ok := (ViewerPrefs{Pos: c.in}).PosValue()
		if ok != c.wantOK || (ok && (x != c.wantX || y != c.wantY)) {
			t.Errorf("PosValue(%v) = (%v,%v,%v), want (%v,%v,%v)", c.in, x, y, ok, c.wantX, c.wantY, c.wantOK)
		}
	}
}
