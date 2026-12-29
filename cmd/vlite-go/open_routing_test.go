package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// fileWillReachOnOpenFile 决定「交给 MyGo 的 OnOpenFile 投递」还是「宿主自己兜底开」。
// 口径错一边就会出现两种事故：该交的又自己开一次 → 一次双击两个窗口；
// 不该交的也交出去 → 文件不存在时什么反应都没有。
func TestFileWillReachOnOpenFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}
	png := write("a.png")
	unknown := write("a.xyz")
	missing := filepath.Join(dir, "missing.png")
	dirWithImageExt := filepath.Join(dir, "folder.png")
	if err := os.Mkdir(dirWithImageExt, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	reg := buildRegistry()
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"enabled tool extension and existing file", png, true},
		{"extension not owned by any tool", unknown, false},
		{"file does not exist", missing, false},
		{"directory with image extension", dirWithImageExt, false},
		{"empty path", "", false},
	}
	for _, tc := range cases {
		if got := fileWillReachOnOpenFile(reg, tc.path); got != tc.want {
			t.Errorf("%s: fileWillReachOnOpenFile(%q) = %v, want %v", tc.name, tc.path, got, tc.want)
		}
	}
	if got := fileWillReachOnOpenFile(nil, png); got {
		t.Error("nil registry must not claim delivery")
	}
}

// 单实例身份漂移守卫：单实例锁 key 由「exe 版本资源里的 MyGoIdentifier + App.Name()」
// 组成。mygo build 产物、普通 go build 产物与 dev 构建必须落同一个 key，否则底座在
// 托盘里时双击图片会另起进程而不是转发。这里同时锁住三处：mygo.json 的 identifier、
// 资源脚本写进 .syso 的 MyGoIdentifier、main 里固定的应用名。
func TestSingleInstanceIdentityConsistency(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var meta struct {
		Identifier string `json:"identifier"`
		Name       string `json:"name"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if meta.Identifier == "" || meta.Name == "" {
		t.Fatalf("mygo.json missing identity: %+v", meta)
	}

	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gen_resources.ps1"))
	if err != nil {
		t.Fatalf("read gen_resources.ps1: %v", err)
	}
	if !strings.Contains(string(script), `"MyGoIdentifier",   "`+meta.Identifier+`"`) {
		t.Errorf("gen_resources.ps1 does not write MyGoIdentifier=%s", meta.Identifier)
	}

	syso, err := os.ReadFile("vlite_resources.syso")
	if err != nil {
		t.Fatalf("read vlite_resources.syso: %v", err)
	}
	for _, needle := range []string{"MyGoIdentifier", meta.Identifier} {
		if !containsUTF16LE(syso, needle) {
			t.Errorf("vlite_resources.syso missing UTF-16 string %q (rerun scripts/gen_resources.ps1)", needle)
		}
	}

	mainSrc, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	if !strings.Contains(string(mainSrc), `mygo.App.SetName("`+meta.Name+`")`) {
		t.Errorf("main.go must pin mygo.App.SetName(%q) before RequestSingleInstanceLock", meta.Name)
	}
}

func containsUTF16LE(haystack []byte, needle string) bool {
	enc := utf16.Encode([]rune(needle))
	pat := make([]byte, 0, len(enc)*2)
	for _, u := range enc {
		pat = binary.LittleEndian.AppendUint16(pat, u)
	}
	return len(pat) > 0 && strings.Contains(string(haystack), string(pat))
}
