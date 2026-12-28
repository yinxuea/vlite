package domain

import "testing"

// 菜单「播放间隔」文案必须跟随当前间隔（而不是写死 3 秒）。
func TestMenuIntervalLabelFollowsState(t *testing.T) {
	for _, sec := range []int{2, 3, 5} {
		items := BuildMenu(MenuContext{HasFile: true, SlideInterval: sec}, false)
		want := "播放间隔：" + itoa(sec) + " 秒"
		found := false
		for _, it := range items {
			if it.Action == "interval" {
				found = true
				if it.Label != want {
					t.Errorf("interval = %q, want %q", it.Label, want)
				}
			}
		}
		if !found {
			t.Errorf("interval item missing for %d s", sec)
		}
	}
	// 0（老调用方未设置）回落到默认 3 秒。
	for _, it := range BuildMenu(MenuContext{HasFile: true}, false) {
		if it.Action == "interval" && it.Label != "播放间隔：3 秒" {
			t.Errorf("default interval = %q", it.Label)
		}
	}
}

// 偏好中的幻灯片间隔/随机顺序：默认值、合法值、非法回落。
func TestPrefsSlideFields(t *testing.T) {
	p := DefaultPrefs()
	if p.SlideInterval != 3 || p.SlideShuffle {
		t.Fatalf("default slide prefs = %d/%v", p.SlideInterval, p.SlideShuffle)
	}
	p.SlideInterval, p.SlideShuffle = 5, true
	p.Sanitize()
	if p.SlideInterval != 5 || !p.SlideShuffle {
		t.Errorf("sanitize lost valid values: %+v", p)
	}
	p.SlideInterval = 99
	p.Sanitize()
	if p.SlideInterval != 3 {
		t.Errorf("invalid interval should fall back to 3, got %d", p.SlideInterval)
	}
}
