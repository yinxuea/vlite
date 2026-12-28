package main

import (
	"bytes"
	"image/png"
	"testing"
)

func TestTrayMenuModelCoversBaseAndTools(t *testing.T) {
	items := trayMenuModel(buildRegistry(), false)
	got := map[string]trayAction{}
	for _, it := range items {
		if it.Separator {
			continue
		}
		if it.Label == "" {
			t.Fatal("托盘菜单项缺少文案")
		}
		if it.Action == "" {
			t.Fatalf("托盘菜单项 %q 缺少动作", it.Label)
		}
		got[it.Label] = it.Action
	}
	want := map[string]trayAction{
		"打开 VLite 底座":  trayActionShowShell,
		"工作台":          trayActionPageDash,
		"最近文件":         trayActionPageRecent,
		"设置":           trayActionPageSettings,
		"打开图片查看器…":     trayActionPickPrefix + "images",
		"打开视频播放器…":     trayActionPickPrefix + "video",
		"快选剪贴板（Alt+V）": trayActionQuickPick,
		"打开剪贴板历史":      trayActionOpenClip,
		"暂停后台捕获":       trayActionTogglePause,
		"退出 VLite":     trayActionQuit,
	}
	for label, action := range want {
		if got[label] != action {
			t.Errorf("托盘菜单 %q = %q，期望 %q", label, got[label], action)
		}
	}
	if len(got) != len(want) {
		t.Errorf("托盘菜单项数 = %d，期望 %d: %v", len(got), len(want), got)
	}
}

func TestTrayPausedLabel(t *testing.T) {
	items := trayMenuModel(buildRegistry(), true)
	found := false
	for _, it := range items {
		if it.Action == trayActionTogglePause {
			found = true
			if it.Label != "恢复后台捕获" {
				t.Errorf("暂停态菜单文案 = %q，期望 恢复后台捕获", it.Label)
			}
		}
	}
	if !found {
		t.Fatal("托盘菜单缺少暂停后台捕获项")
	}
}

func TestTrayMenuActionsAllHandled(t *testing.T) {
	for _, it := range trayMenuModel(buildRegistry(), false) {
		if it.Separator {
			continue
		}
		if trayActionHandler(it.Action) == nil {
			t.Errorf("托盘动作 %q（%s）没有实现", it.Action, it.Label)
		}
	}
	for _, bad := range []trayAction{"", "unknown", trayActionPickPrefix, trayActionOpenPrefix} {
		if trayActionHandler(bad) != nil {
			t.Errorf("未知托盘动作 %q 不应有处理器", bad)
		}
	}
}

func TestTrayIconIsDecodableAndTraySized(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(trayIconPNG))
	if err != nil {
		t.Fatalf("tray.png 不是有效 PNG: %v", err)
	}
	if cfg.Width != cfg.Height {
		t.Fatalf("托盘图标必须为正方形，实际 %dx%d", cfg.Width, cfg.Height)
	}
	if cfg.Width < 32 || cfg.Width > 64 {
		t.Fatalf("托盘图标尺寸 %dpx 不在 32–64 的托盘/高分屏范围内", cfg.Width)
	}
}

func TestShouldHideShellOnClose(t *testing.T) {
	cases := []struct {
		name      string
		quitting  bool
		trayReady bool
		want      bool
	}{
		{"点关闭且托盘可用", false, true, true},
		{"退出流程不拦截", true, true, false},
		{"托盘不可用时按普通关闭", false, false, false},
	}
	for _, tc := range cases {
		if got := shouldHideShellOnClose(tc.quitting, tc.trayReady); got != tc.want {
			t.Errorf("%s: shouldHideShellOnClose = %v, want %v", tc.name, got, tc.want)
		}
	}
}
