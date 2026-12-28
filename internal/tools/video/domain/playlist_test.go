package domain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// IsVideo 对声明的所有扩展名大小写不敏感，未知扩展名与无扩展名一律拒绝。
func TestIsVideo(t *testing.T) {
	for _, ext := range VideoExtensions {
		if !strings.HasPrefix(ext, ".") || ext != strings.ToLower(ext) {
			t.Errorf("VideoExtensions 含非法扩展名 %q", ext)
		}
		for _, name := range []string{
			"clip" + ext,
			"clip" + strings.ToUpper(ext),
			"clip" + strings.ToUpper(ext[:1]) + ext[1:],
			filepath.Join("D:", "Movies", "CLIP"+strings.ToUpper(ext)),
		} {
			if !IsVideo(name) {
				t.Errorf("IsVideo(%q) = false, want true", name)
			}
		}
	}
	for _, name := range []string{
		"clip.txt", "clip.png", "clip.mp3", "clip.mkv2", "clip.mp4.bak",
		"clip", "clip.", "D:\\Movies\\notes.pdf", "",
	} {
		if IsVideo(name) {
			t.Errorf("IsVideo(%q) = true, want false", name)
		}
	}
}

// VideoExtensions 保持 .mp4/.mkv 在前且无重复，避免拖放与过滤器顺序漂移。
func TestVideoExtensionsOrder(t *testing.T) {
	if len(VideoExtensions) < 2 || VideoExtensions[0] != ".mp4" || VideoExtensions[1] != ".mkv" {
		t.Fatalf("VideoExtensions 前两项应为 .mp4/.mkv，实际 %v", VideoExtensions)
	}
	seen := map[string]bool{}
	for _, ext := range VideoExtensions {
		if seen[ext] {
			t.Errorf("VideoExtensions 重复 %q", ext)
		}
		seen[ext] = true
	}
}

// Siblings 收集混合格式的视频，按小写文件名排序，忽略目录和非视频文件。
func TestSiblingsMixedFormats(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"10.MOV", "02.avi", "a.mkv", "B.WMV", "01.mp4",
		"z.webm", "c.3GP", "d.ts", "e.vob", "f.mpg", "g.mpeg", "h.flv", "i.m4v",
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "00.dir.avi"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}

	got := Siblings(dir)
	// 期望按小写文件名升序（大小写不敏感），跳过目录与非视频文件。
	wantNames := []string{
		"01.mp4", "02.avi", "10.MOV", "a.mkv", "B.WMV",
		"c.3GP", "d.ts", "e.vob", "f.mpg", "g.mpeg", "h.flv", "i.m4v", "z.webm",
	}
	if len(got) != len(wantNames) {
		t.Fatalf("Siblings 返回 %d 项，want %d: %v", len(got), len(wantNames), got)
	}
	for i, name := range wantNames {
		if base := filepath.Base(got[i]); base != name {
			t.Errorf("Siblings[%d] = %q, want %q", i, base, name)
		}
	}
	if got := Siblings(filepath.Join(dir, "not-exist")); len(got) != 0 {
		t.Errorf("不存在的目录应返回空表，实际 %v", got)
	}
}

// Neighbor 按当前文件大小写无关地取上/下一个，并处理回卷与边界。
func TestNeighbor(t *testing.T) {
	list := []string{`D:\v\01.mp4`, `D:\v\02.AVI`, `D:\v\03.mov`}
	if got := Neighbor(list, `d:\V\02.avi`, 1, false); got != list[2] {
		t.Errorf("next = %q, want %q", got, list[2])
	}
	if got := Neighbor(list, `D:\V\02.AVI`, -1, false); got != list[0] {
		t.Errorf("prev = %q, want %q", got, list[0])
	}
	if got := Neighbor(list, list[0], -1, false); got != "" {
		t.Errorf("首项不回卷应为空，实际 %q", got)
	}
	if got := Neighbor(list, list[2], 1, false); got != "" {
		t.Errorf("末项不回卷应为空，实际 %q", got)
	}
	if got := Neighbor(list, list[0], -1, true); got != list[2] {
		t.Errorf("首项回卷 = %q, want %q", got, list[2])
	}
	if got := Neighbor(list, list[2], 1, true); got != list[0] {
		t.Errorf("末项回卷 = %q, want %q", got, list[0])
	}
	if got := Neighbor(list, `D:\v\missing.avi`, 1, true); got != "" {
		t.Errorf("不在列表内应返回空，实际 %q", got)
	}
	if got := Neighbor(list, list[0], 0, true); got != "" {
		t.Errorf("step=0 应返回空，实际 %q", got)
	}
	if got := Neighbor(nil, list[0], 1, true); got != "" {
		t.Errorf("空表应返回空，实际 %q", got)
	}
}

// 排序模式纯函数：夹取范围、循环切换、按钮文案与说明一一对应。
func TestPlaylistSortPureFunctions(t *testing.T) {
	for _, tc := range []struct{ in, want int }{
		{-9, PlaylistSortName}, {0, PlaylistSortName}, {1, PlaylistSortNewest},
		{2, PlaylistSortOldest}, {99, PlaylistSortOldest},
	} {
		if got := ClampPlaylistSort(tc.in); got != tc.want {
			t.Errorf("ClampPlaylistSort(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want int }{
		{-3, PlaylistSortNewest}, {PlaylistSortName, PlaylistSortNewest},
		{PlaylistSortNewest, PlaylistSortOldest}, {PlaylistSortOldest, PlaylistSortName},
		{42, PlaylistSortName},
	} {
		if got := NextPlaylistSort(tc.in); got != tc.want {
			t.Errorf("NextPlaylistSort(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	labels := map[string]string{}
	for _, mode := range []int{PlaylistSortName, PlaylistSortNewest, PlaylistSortOldest, -1, 99} {
		clamped := ClampPlaylistSort(mode)
		label, desc := PlaylistSortLabel(mode), PlaylistSortDesc(mode)
		if label == "" || desc == "" {
			t.Errorf("mode %d 文案为空: %q / %q", mode, label, desc)
		}
		if want := PlaylistSortLabel(clamped); label != want {
			t.Errorf("PlaylistSortLabel(%d) = %q, want %q", mode, label, want)
		}
		if want := PlaylistSortDesc(clamped); desc != want {
			t.Errorf("PlaylistSortDesc(%d) = %q, want %q", mode, desc, want)
		}
		if clamped == mode {
			if _, dup := labels[label]; dup {
				t.Errorf("排序按钮文案重复 %q", label)
			}
			labels[label] = desc
		}
	}
}

// SiblingsSorted 支持文件名与修改时间升/降序；mtime 相同时按文件名小写序兜底。
func TestSiblingsSorted(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	// 故意让文件名序与 mtime 序相反，并让 a.avi / b.mkv 拥有相同 mtime。
	files := []struct {
		name  string
		delta time.Duration
	}{
		{"z.mp4", 1 * time.Hour}, // 最早
		{"b.mkv", 3 * time.Hour}, // 与 a.avi 同 mtime
		{"a.avi", 3 * time.Hour}, // 与 b.mkv 同 mtime
		{"c.mov", 5 * time.Hour}, // 最新
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatalf("write %s: %v", f.name, err)
		}
		if err := os.Chtimes(p, base.Add(f.delta), base.Add(f.delta)); err != nil {
			t.Fatalf("chtimes %s: %v", f.name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		mode int
		want []string
	}{
		{PlaylistSortName, []string{"a.avi", "b.mkv", "c.mov", "z.mp4"}},
		{PlaylistSortNewest, []string{"c.mov", "a.avi", "b.mkv", "z.mp4"}},
		{PlaylistSortOldest, []string{"z.mp4", "a.avi", "b.mkv", "c.mov"}},
		{-5, []string{"a.avi", "b.mkv", "c.mov", "z.mp4"}}, // 负越界夹回文件名序
		{99, []string{"z.mp4", "a.avi", "b.mkv", "c.mov"}}, // 正越界夹回最早优先
	}
	for _, tc := range cases {
		got := SiblingsSorted(dir, tc.mode)
		if len(got) != len(tc.want) {
			t.Fatalf("mode %d 返回 %d 项，want %d: %v", tc.mode, len(got), len(tc.want), got)
		}
		for i, want := range tc.want {
			if base := filepath.Base(got[i]); base != want {
				t.Errorf("mode %d [%d] = %q, want %q", tc.mode, i, base, want)
			}
		}
	}
	// Siblings 与默认文件名排序完全等价，不存在的目录仍返回空表。
	nameOrder := SiblingsSorted(dir, PlaylistSortName)
	legacy := Siblings(dir)
	if len(legacy) != len(nameOrder) {
		t.Fatalf("Siblings = %v, SiblingsSorted = %v", legacy, nameOrder)
	}
	for i := range legacy {
		if legacy[i] != nameOrder[i] {
			t.Errorf("Siblings[%d] = %q, want %q", i, legacy[i], nameOrder[i])
		}
	}
	if got := SiblingsSorted(filepath.Join(dir, "missing"), PlaylistSortNewest); len(got) != 0 {
		t.Errorf("不存在目录应返回空表，实际 %v", got)
	}
}

// 播放列表宽度夹在 [PlaylistWidthMin, PlaylistWidthMax]，默认 240px。
func TestClampPlaylistWidth(t *testing.T) {
	cases := []struct{ in, want int }{
		{-100, PlaylistWidthMin},
		{0, PlaylistWidthMin},
		{PlaylistWidthMin - 1, PlaylistWidthMin},
		{PlaylistWidthMin, PlaylistWidthMin},
		{PlaylistWidthDefault, PlaylistWidthDefault},
		{320, 320},
		{PlaylistWidthMax, PlaylistWidthMax},
		{PlaylistWidthMax + 1, PlaylistWidthMax},
		{9999, PlaylistWidthMax},
	}
	for _, tc := range cases {
		if got := ClampPlaylistWidth(tc.in); got != tc.want {
			t.Errorf("ClampPlaylistWidth(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if PlaylistWidthMin >= PlaylistWidthDefault || PlaylistWidthDefault >= PlaylistWidthMax {
		t.Fatal("宽度常量顺序错误")
	}
}
