package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	clipboarddomain "github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	viewerdomain "github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 权威功能闭环：把「声明」（快捷键表 / 菜单表 / 设置表 / CLI 与关联动作 / 扩展名）
// 与「实现」（dispatch 分支 / 设置回调 / 宿主处理 / 已启用工具）逐条对齐，
// 保证不存在只有声明没有落地的空功能。行为正确性由各包测试与真机 GUI 验证覆盖。
func TestFeatureDeclarationClosure(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(parts...))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// 从 "XXX Action = \"value\"" / "XXX MenuAction = \"value\"" 提取常量名映射。
	consts := func(src, marker string) map[string]string {
		out := map[string]string{}
		for _, line := range strings.Split(src, "\n") {
			line = strings.TrimSpace(line)
			if i := strings.Index(line, marker); i >= 0 {
				name := strings.TrimSpace(line[:i])
				if j := strings.LastIndex(name, " "); j >= 0 {
					name = name[j+1:]
				}
				val := line[i+len(marker):]
				if k := strings.IndexByte(val, '"'); k >= 0 {
					out[val[:k]] = name
				}
			}
		}
		return out
	}

	viewerKeys := read("..", "..", "internal", "tools", "viewer", "domain", "keys.go")
	viewerMenu := read("..", "..", "internal", "tools", "viewer", "domain", "menu.go")
	viewerCtrl := read("..", "..", "internal", "tools", "viewer", "ui", "controller.go")
	viewerKeyConsts := consts(viewerKeys, `Action = "`)

	viewerActions := map[string]bool{}
	for _, d := range viewerdomain.SHORTCUTS {
		viewerActions[d.Action] = true
	}
	for _, line := range strings.Split(viewerMenu, "\n") {
		for _, m := range []string{`item("`, `check("`, `MenuDanger("`} {
			if i := strings.Index(line, m); i >= 0 {
				val := line[i+len(m):]
				if k := strings.IndexByte(val, '"'); k >= 0 {
					viewerActions[val[:k]] = true
				}
			}
		}
	}
	for a := range viewerActions {
		sym := viewerKeyConsts[a]
		if sym == "" {
			if !strings.Contains(viewerCtrl, `"`+a+`"`) {
				t.Errorf("查看器动作 %q 未实现", a)
			}
		} else if !strings.Contains(viewerCtrl, "domain."+sym) {
			t.Errorf("查看器动作 %q (%s) 未实现", a, sym)
		}
	}

	videoMenu := read("..", "..", "internal", "tools", "video", "domain", "menu.go")
	videoCtrl := read("..", "..", "internal", "tools", "video", "ui", "controller.go")
	videoView := read("..", "..", "internal", "tools", "video", "ui", "view.go")
	videoMenuConsts := consts(videoMenu, `MenuAction = "`)

	videoActions := map[string]bool{}
	for _, d := range domain.Shortcuts {
		videoActions[d.Action] = true
	}
	for _, entry := range domain.MenuItems() {
		if entry.Action != "" {
			videoActions[string(entry.Action)] = true
		}
	}
	for a := range videoActions {
		sym := videoMenuConsts[a]
		if sym != "" {
			if !strings.Contains(videoCtrl, "domain."+sym) && !strings.Contains(videoView, "domain."+sym) {
				t.Errorf("视频菜单动作 %q (%s) 未实现", a, sym)
			}
		} else if !strings.Contains(videoCtrl, `"`+a+`"`) && !strings.Contains(videoView, `"`+a+`"`) {
			t.Errorf("视频动作 %q 未实现", a)
		}
	}

	// 剪贴板快捷键声明必须有 dispatch 分支。
	clipCtrl := read("..", "..", "internal", "tools", "clipboard", "ui", "controller.go")
	for _, d := range clipboarddomain.SHORTCUTS {
		if !strings.Contains(clipCtrl, `"`+d.Action+`"`) {
			t.Errorf("剪贴板动作 %q 未实现", d.Action)
		}
	}

	// 设置声明必须有可执行的回调（或纯说明行）。
	for _, tool := range []string{"viewer", "video", "clipboard"} {
		src := read("..", "..", "internal", "tools", tool, "settings.go")
		keys := []string{}
		for _, line := range strings.Split(src, "\n") {
			if i := strings.Index(line, `Key: "`); i >= 0 {
				val := line[i+len(`Key: "`):]
				if k := strings.IndexByte(val, '"'); k >= 0 {
					keys = append(keys, val[:k])
				}
			}
		}
		for _, k := range keys {
			if !strings.Contains(src, `"note"`) && !strings.Contains(src, "OnBool:") &&
				!strings.Contains(src, "OnNumber:") && !strings.Contains(src, "OnAction:") {
				t.Errorf("%s 设置 %q 没有可执行回调", tool, k)
			}
		}
	}

	// 宿主文件关联动作闭环。
	mainSrc, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	main := string(mainSrc)
	for _, action := range []string{`"register"`, `"set-default"`, `"unregister"`, `"restore:"`, `"open-settings"`, `"open-type:"`} {
		if !strings.Contains(main, action) {
			t.Errorf("宿主未处理文件关联动作 %s", action)
		}
	}

	// 启用的工具与可接管的扩展名闭环。
	reg := buildRegistry()
	enabled := 0
	for _, tl := range reg.All() {
		if tl.Enabled {
			enabled++
		}
	}
	if enabled != 3 {
		t.Errorf("启用工具数 = %d, want 3（图片查看器 + 视频播放器 + 剪贴板）", enabled)
	}
	if len(reg.ClaimableExtensions()) != 23 {
		t.Errorf("可接管扩展名数 = %d, want 23", len(reg.ClaimableExtensions()))
	}
}
