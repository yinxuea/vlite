package viewer

import (
	"strconv"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 设置项自描述：key 唯一、回调齐全、读写同一份 ViewerPrefs。
func TestSettingsSelfDescribeAndWriteBack(t *testing.T) {
	cfg := core.DefaultConfig()
	defs := Settings(cfg)
	if len(defs) != 10 {
		t.Fatalf("settings len = %d, want 10", len(defs))
	}
	byKey := map[string]tools.SettingDef{}
	for _, d := range defs {
		if d.Key == "" || d.Label == "" {
			t.Errorf("setting missing key/label: %+v", d)
		}
		if _, dup := byKey[d.Key]; dup {
			t.Errorf("duplicate setting key %q", d.Key)
		}
		byKey[d.Key] = d
		switch d.Kind {
		case "toggle":
			if d.OnBool == nil {
				t.Errorf("%s: toggle missing OnBool", d.Key)
			}
		case "number":
			if d.OnNumber == nil {
				t.Errorf("%s: number missing OnNumber", d.Key)
			}
		case "action":
			if d.OnAction == nil {
				t.Errorf("%s: action missing OnAction", d.Key)
			}
		case "note":
			if d.OnBool != nil || d.OnNumber != nil || d.OnAction != nil {
				t.Errorf("%s: note should not have callbacks", d.Key)
			}
		default:
			t.Errorf("%s: unknown kind %q", d.Key, d.Kind)
		}
	}

	// 开关写回 tool_data["images"] 的对应字段。
	byKey["single_window"].OnBool(&cfg, true)
	if !domain.GetPrefs(cfg).SingleWindow {
		t.Error("single_window toggle did not persist")
	}
	if domain.DefaultPrefs().SingleWindow {
		t.Error("single_window should default to false (multi-window)")
	}
	byKey["fit"].OnBool(&cfg, false)
	if domain.GetPrefs(cfg).Fit {
		t.Error("fit toggle did not persist")
	}
	byKey["strip"].OnBool(&cfg, false)
	if domain.GetPrefs(cfg).Strip {
		t.Error("strip toggle did not persist")
	}
	byKey["pathbar"].OnBool(&cfg, false)
	if domain.GetPrefs(cfg).Pathbar {
		t.Error("pathbar toggle did not persist")
	}
	byKey["wrap_nav"].OnBool(&cfg, false)
	if domain.GetPrefs(cfg).WrapNav {
		t.Error("wrap_nav toggle did not persist")
	}
	byKey["ctrl_wheel_zoom"].OnBool(&cfg, false)
	if domain.GetPrefs(cfg).CtrlWheelZoom {
		t.Error("ctrl_wheel_zoom toggle did not persist")
	}

	// 数值写回并夹在合法范围。
	byKey["strip_height"].OnNumber(&cfg, 120)
	if got := domain.GetPrefs(cfg).StripHeight; got != 120 {
		t.Errorf("strip_height = %v, want 120", got)
	}
	byKey["strip_height"].OnNumber(&cfg, 9999)
	if got := domain.GetPrefs(cfg).StripHeight; got != domain.StripHeightMax {
		t.Errorf("strip_height clamp = %v, want %v", got, domain.StripHeightMax)
	}

	// 重置窗口尺寸：清掉记住的 pos/size，且标记由底座清理几何记忆。
	domain.UpdatePrefs(&cfg, func(p *domain.ViewerPrefs) {
		p.Size = []float64{1000, 700}
		p.Pos = []float64{10, 20}
	})
	byKey["viewer_size_reset"].OnAction(&cfg)
	if p := domain.GetPrefs(cfg); p.Size != nil || p.Pos != nil {
		t.Errorf("reset did not clear size/pos: %+v", p)
	}
	if !byKey["viewer_size_reset"].ResetWindowGeometry {
		t.Error("viewer_size_reset should ask the shell to clear geometry")
	}

	// 幻灯片间隔在 2/3/5 秒间循环，随机顺序开关写回偏好。
	for _, want := range []int{5, 2, 3} {
		cur := byKeyOf(Settings(cfg), "slide_interval")
		if cur.ActionLabel != strconv.Itoa(domain.GetPrefs(cfg).SlideInterval)+" 秒" {
			t.Errorf("slide_interval label out of sync: %q", cur.ActionLabel)
		}
		cur.OnAction(&cfg)
		if got := domain.GetPrefs(cfg).SlideInterval; got != want {
			t.Errorf("slide_interval = %d, want %d", got, want)
		}
	}
	byKey["slide_shuffle"].OnBool(&cfg, true)
	if !domain.GetPrefs(cfg).SlideShuffle {
		t.Error("slide_shuffle toggle did not persist")
	}
}

func byKeyOf(defs []tools.SettingDef, key string) tools.SettingDef {
	for _, d := range defs {
		if d.Key == key {
			return d
		}
	}
	return tools.SettingDef{}
}
