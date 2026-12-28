package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard"
	"github.com/yinxuea/vlite-go/internal/tools/video"
	"github.com/yinxuea/vlite-go/internal/tools/viewer"
)

// 漂移守卫：注册表、各工具 descriptor、mygo.json 三处的扩展名必须一致。
// 这次重构前 host 只有 6 个、viewer/mygo.json 有 9 个，正是这类漂移导致
// .tif/.tiff/.ico 双击打开时路由不到任何工具。
func TestToolRegistryExtensionConsistency(t *testing.T) {
	// 1) 宿主装配用的注册表（与 main 的 tools 变量同源）。
	reg := buildRegistry()
	fromRegistry := reg.ClaimableExtensions()

	// 2) 每个工具的 descriptor 必须与注册表里自己那条对齐。
	for _, d := range []tools.Tool{viewer.Descriptor(), video.Descriptor(), clipboard.Descriptor()} {
		regTool, ok := reg.ByID(d.ID)
		if !ok {
			t.Fatalf("tool %q not registered", d.ID)
		}
		var fromDescriptor, fromReg []string
		for _, e := range d.Extensions {
			fromDescriptor = append(fromDescriptor, trimDot(e))
		}
		for _, e := range regTool.Extensions {
			fromReg = append(fromReg, trimDot(e))
		}
		sort.Strings(fromDescriptor)
		sort.Strings(fromReg)
		if !equalSet(fromDescriptor, fromReg) {
			t.Errorf("registry %q extensions %v != descriptor %v", d.ID, fromReg, fromDescriptor)
		}
	}

	// 3) mygo.json 的文件关联声明对齐（打包器读它注册关联）：
	// 所有启用工具的扩展名并集必须与 mygo.json 一致。
	fromJSON := readMygoExtensions(t)
	if !equalSet(fromRegistry, fromJSON) {
		t.Errorf("registry %v != mygo.json %v", fromRegistry, fromJSON)
	}

	// 4) 每个已启用工具都有 opener，否则路由到了也没人开窗。
	for _, tool := range reg.Enabled() {
		if _, ok := openers[tool.ID]; !ok {
			t.Errorf("enabled tool %q has no opener", tool.ID)
		}
	}
	// 禁用工具不得登记 opener：挂没实现的能力等于废掉用户原播放器。
	for _, tool := range reg.All() {
		if !tool.Enabled {
			if _, ok := openers[tool.ID]; ok {
				t.Errorf("disabled tool %q unexpectedly has an opener", tool.ID)
			}
		}
	}
}

// 快捷键漂移守卫：注册表里的图片查看器快捷键必须与 viewer.Descriptor 一致。
// 底座工具页的「快捷键」页签读注册表镜像，不能与工具自己的权威表不一致。
func TestToolRegistryShortcutConsistency(t *testing.T) {
	reg := buildRegistry()
	img, ok := reg.ByID("images")
	if !ok {
		t.Fatal("images tool not registered")
	}
	vd := viewer.Descriptor()
	if len(img.Shortcuts) != len(vd.Shortcuts) {
		t.Fatalf("registry shortcuts %d != viewer %d", len(img.Shortcuts), len(vd.Shortcuts))
	}
	for i, sc := range img.Shortcuts {
		want := vd.Shortcuts[i]
		if sc.Action != want.Action || sc.Keys != want.Keys || sc.Label != want.Label {
			t.Errorf("shortcut[%d] = %+v, want %+v", i, sc, want)
		}
	}
	// 兜底注册表的镜像表也要同步（tools 包不能 import viewer）。
	fallback, ok := tools.BuiltinRegistry().ByID("images")
	if !ok {
		t.Fatal("builtin registry missing images")
	}
	if len(fallback.Shortcuts) != len(vd.Shortcuts) {
		t.Fatalf("builtin shortcuts %d != viewer %d", len(fallback.Shortcuts), len(vd.Shortcuts))
	}
	for i, sc := range fallback.Shortcuts {
		want := vd.Shortcuts[i]
		if sc.Action != want.Action || sc.Keys != want.Keys || sc.Label != want.Label {
			t.Errorf("builtin shortcut[%d] = %+v, want %+v", i, sc, want)
		}
	}
}

// 无路径工具（剪贴板）通过 CLI 别名也能路由到 opener。
func TestClipboardCLIRouting(t *testing.T) {
	for _, args := range [][]string{{"clipboard"}, {"clip"}, {"--clipboard"}, {"--open=clipboard"}} {
		req := tools.ParseOpenArgsWith(buildRegistry(), args)
		if req.Tool != "clipboard" || req.Path != "" || req.Disabled {
			t.Errorf("args %v = %+v, want clipboard with empty path", args, req)
		}
	}
	if _, ok := openers["clipboard"]; !ok {
		t.Fatal("clipboard opener not registered")
	}
}

func trimDot(s string) string {
	if len(s) > 0 && s[0] == '.' {
		return s[1:]
	}
	return s
}

func equalSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ma := map[string]bool{}
	for _, x := range a {
		ma[x] = true
	}
	for _, x := range b {
		if !ma[x] {
			return false
		}
	}
	return true
}

// readMygoExtensions 从仓库根的 mygo.json 读所有声明的扩展名。
func readMygoExtensions(t *testing.T) []string {
	t.Helper()
	path := filepath.Join("..", "..", "mygo.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg struct {
		FileAssociations []struct {
			Ext []string `json:"ext"`
		} `json:"fileAssociations"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	out := []string{}
	for _, assoc := range cfg.FileAssociations {
		for _, ext := range assoc.Ext {
			out = append(out, trimDot(ext))
		}
	}
	return out
}

// 加新工具的演练：注入一条 Tool + opener 后，注册表/路由/底座都能识别它，
// 证明扩展点只需改 tools.go 一处。
func TestRegistryExtensibility(t *testing.T) {
	fake := tools.Tool{
		ID: "pdf", Name: "PDF 阅读器", ProgID: "VLite.Pdf",
		Aliases: []string{"--read", "pdf"}, Extensions: []string{".pdf"}, Enabled: true,
	}
	reg := tools.NewRegistry(registry.All()...) // 复制当前构建的表
	if _, ok := reg.ByID("pdf"); ok {
		t.Fatal("test pollution")
	}
	// 组装方加一条即可。
	reg = tools.NewRegistry(append(registry.All(), fake)...)
	if _, ok := reg.ByID("pdf"); !ok {
		t.Fatal("new tool not registered")
	}
	r := tools.ParseOpenArgsWith(reg, []string{"doc.pdf"})
	if r.Tool != "pdf" {
		t.Errorf("new tool not routed: %+v", r)
	}
	if !equalSet(reg.ClaimableExtensions(), append(buildRegistry().ClaimableExtensions(), "pdf")) {
		t.Error("claimable extensions did not pick up new tool")
	}
}
