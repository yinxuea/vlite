package tools

import (
	"reflect"
	"sort"
	"testing"
)

// 对应 Rust main.rs 的 CLI 路由测试意图。
func TestParseProgIDRoutesToImages(t *testing.T) {
	r := ParseOpenArgs([]string{"VLite.Image", "C:\\photos\\a.png"})
	if r.Tool != "images" || r.Path != "C:\\photos\\a.png" || r.Disabled {
		t.Errorf("got %+v", r)
	}
}

func TestParseAliasRoutesToImages(t *testing.T) {
	for _, alias := range []string{"--view", "view", "images"} {
		r := ParseOpenArgs([]string{alias, "a.jpg"})
		if r.Tool != "images" {
			t.Errorf("alias %q → tool %q, want images", alias, r.Tool)
		}
	}
}

func TestParseByExtension(t *testing.T) {
	cases := map[string]string{
		"a.png": "images", "b.JPG": "images", "c.gif": "images",
	}
	for path, want := range cases {
		r := ParseOpenArgs([]string{path})
		if r.Tool != want {
			t.Errorf("%q → %q, want %q", path, r.Tool, want)
		}
	}
}

func TestDisabledToolGivesVisibleHint(t *testing.T) {
	r := ParseOpenArgs([]string{"VLite.Video", "movie.mp4"})
	if !r.Disabled || r.Tool != "video" {
		t.Fatalf("got %+v", r)
	}
	if r.Reason == "" {
		t.Error("disabled tool must have a visible reason")
	}
	// 旧别名也要命中禁用提示
	r2 := ParseOpenArgs([]string{"--play", "movie.mp4"})
	if !r2.Disabled {
		t.Errorf("--play should hit disabled hint, got %+v", r2)
	}
}

func TestVideoExtensionNotClaimedByDefaultBuild(t *testing.T) {
	// 播放器未启用时，.mp4 不能被推断成任何工具——挂没实现的能力等于废掉用户原播放器。
	r := ParseOpenArgs([]string{"movie.mp4"})
	if r.Tool != "" {
		t.Errorf(".mp4 should not route to any enabled tool, got %q", r.Tool)
	}
	claim := ClaimableExtensions()
	sort.Strings(claim)
	// 权威表在 tool.go：与 mygo.json / viewer 解码能力一致（含 tif/tiff/ico/avif）。
	want := []string{"avif", "bmp", "gif", "ico", "jpeg", "jpg", "png", "tif", "tiff", "webp"}
	if !reflect.DeepEqual(claim, want) {
		t.Errorf("claimable = %v, want %v", claim, want)
	}
}

func TestKnownToolName(t *testing.T) {
	if name, ok := KnownToolName("VLite.Video"); !ok || name != "视频播放器" {
		t.Errorf("got %q,%v", name, ok)
	}
	if _, ok := KnownToolName("pdf"); ok {
		t.Error("unknown tool should be absent")
	}
}
