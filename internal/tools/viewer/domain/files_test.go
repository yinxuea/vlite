package domain

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewCollectionNaturalOrder(t *testing.T) {
	path := "C:/pics/img10.png"
	entries := []string{"img2.png", "img10.png", "img1.png", "note.txt", "IMG3.JPG", "a.bmp"}
	c, pos := NewCollection(path, entries)
	if pos != 4 {
		t.Errorf("pos = %d, want 4", pos)
	}
	want := []string{"a.bmp", "img1.png", "img2.png", "IMG3.JPG", "img10.png"}
	if len(c.Files) != len(want) {
		t.Fatalf("files = %v, want %v", c.Files, want)
	}
	for i := range want {
		if filepath.Base(c.Files[i]) != want[i] {
			t.Errorf("files[%d] = %s, want %s", i, filepath.Base(c.Files[i]), want[i])
		}
	}
}

func TestCollectionMoveNoWrap(t *testing.T) {
	c, _ := NewCollection("d/1.png", []string{"1.png", "2.png", "3.png"})
	if !c.Move(1, false) || c.Index != 1 {
		t.Errorf("move next: index=%d", c.Index)
	}
	if !c.Move(1, false) || c.Index != 2 {
		t.Errorf("move to last: index=%d", c.Index)
	}
	if c.Move(1, false) || c.Index != 2 {
		t.Errorf("move past end should fail: index=%d", c.Index)
	}
	if c.Move(-5, false) || c.Index != 2 {
		t.Errorf("out-of-range move should fail: index=%d", c.Index)
	}
}

func TestCollectionMoveWrap(t *testing.T) {
	c, _ := NewCollection("d/1.png", []string{"1.png", "2.png", "3.png"})
	c.Index = 2
	if !c.Move(1, true) || c.Index != 0 {
		t.Errorf("wrap forward: index=%d", c.Index)
	}
	if !c.Move(-1, true) || c.Index != 2 {
		t.Errorf("wrap backward: index=%d", c.Index)
	}
}

func TestCollectionFirstLastPosition(t *testing.T) {
	c, _ := NewCollection("d/1.png", []string{"1.png", "2.png", "3.png"})
	c.Index = 1
	if !c.Last() || c.Index != 2 {
		t.Errorf("last: %d", c.Index)
	}
	if !c.First() || c.Index != 0 {
		t.Errorf("first: %d", c.Index)
	}
	if got := c.Position(); got != "1 / 3" {
		t.Errorf("position = %s", got)
	}
}

func TestIsImage(t *testing.T) {
	cases := map[string]bool{
		"a.PNG": true, "b.jpeg": true, "c.tif": true, "d.webp": true,
		"e.mp4": false, "f.txt": false, "g": false,
	}
	for path, want := range cases {
		if got := IsImage(path); got != want {
			t.Errorf("IsImage(%s) = %v, want %v", path, got, want)
		}
	}
}

func TestCollectionRemove(t *testing.T) {
	p := func(name string) string { return filepath.Join("d", name) }
	c, _ := NewCollection(p("2.png"), []string{"1.png", "2.png", "3.png"})
	if c.Index != 1 {
		t.Fatalf("initial index = %d", c.Index)
	}
	if !c.Remove(p("2.png")) {
		t.Fatal("collection should still have files")
	}
	if len(c.Files) != 2 || c.Index != 1 || filepath.Base(c.Current()) != "3.png" {
		t.Errorf("after remove middle: files=%v index=%d current=%s", c.Files, c.Index, c.Current())
	}
	c.Index = 1
	if !c.Remove(p("3.png")) || c.Index != 0 || filepath.Base(c.Current()) != "1.png" {
		t.Errorf("after remove last: files=%v index=%d current=%s", c.Files, c.Index, c.Current())
	}
	if c.Remove(p("1.png")) || len(c.Files) != 0 {
		t.Errorf("after remove all: files=%v", c.Files)
	}
}

// CollectionFromPath 跳过子目录（含以图片扩展名命名的目录）与非图片文件，
// 混合大小写扩展名按自然序排列。
func TestCollectionFromPathMixedCaseAndSubdirs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"img10.JpG", "img2.PNG", "img1.pNg", "notes.txt", "movie.mp4"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, sub := range []string{"sub", "fake.JPG"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, "nested.png"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "img10.JpG")
	coll := CollectionFromPath(path)
	want := []string{"img1.pNg", "img2.PNG", "img10.JpG"}
	if len(coll.Files) != len(want) {
		t.Fatalf("files = %v, want %v", coll.Files, want)
	}
	for i, name := range want {
		if coll.Files[i] != filepath.Join(dir, name) {
			t.Errorf("files[%d] = %s, want %s", i, coll.Files[i], filepath.Join(dir, name))
		}
	}
	if coll.Dir != dir || coll.Index != 2 || coll.Current() != path || coll.Position() != "3 / 3" {
		t.Errorf("collection = dir %q index %d current %q pos %q", coll.Dir, coll.Index, coll.Current(), coll.Position())
	}
}

// 读不到目录时返回空集合，不 panic；Current 为空、Position 为 "0 / 0"。
func TestCollectionFromPathMissingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing-sub")
	path := filepath.Join(dir, "solo.png")
	coll := CollectionFromPath(path)
	if coll.Dir != dir || len(coll.Files) != 0 || coll.Index != 0 {
		t.Fatalf("missing dir collection = %+v, want empty collection in %q", coll, dir)
	}
	if coll.Current() != "" || coll.Position() != "0 / 0" {
		t.Errorf("current=%q position=%q", coll.Current(), coll.Position())
	}
}

// Jump 夹取到 [0, n-1]，且下标未变化返回 false。
func TestCollectionJumpClampAndUnchanged(t *testing.T) {
	c, _ := NewCollection(filepath.Join("d", "2.png"), []string{"1.png", "2.png", "3.png"})
	cases := []struct {
		index     int
		wantIndex int
		wantMoved bool
	}{
		{-5, 0, true},
		{0, 0, false},
		{99, 2, true},
		{2, 2, false},
		{1, 1, true},
	}
	for _, tc := range cases {
		moved := c.Jump(tc.index)
		if moved != tc.wantMoved || c.Index != tc.wantIndex {
			t.Errorf("Jump(%d) = %v index=%d, want %v/%d", tc.index, moved, c.Index, tc.wantMoved, tc.wantIndex)
		}
	}
}

// 空集合与越界游标的 Current / Position / Jump 行为。
func TestCollectionEmptyAndInvalidIndex(t *testing.T) {
	empty := Collection{}
	if empty.Current() != "" || empty.Position() != "0 / 0" {
		t.Errorf("empty current=%q position=%q", empty.Current(), empty.Position())
	}
	if empty.Jump(0) || empty.Jump(5) || empty.First() || empty.Last() || empty.Move(1, true) {
		t.Error("empty collection should not move")
	}
	c, _ := NewCollection(filepath.Join("d", "2.png"), []string{"1.png", "2.png", "3.png"})
	for _, idx := range []int{-1, 3, 99} {
		c.Index = idx
		if got := c.Current(); got != "" {
			t.Errorf("index %d Current() = %q, want empty", idx, got)
		}
	}
	c.Index = 3
	if got := c.Position(); got != "4 / 3" {
		t.Errorf("invalid index Position() = %q, want %q", got, "4 / 3")
	}
	if !c.Jump(0) || c.Current() != filepath.Join("d", "1.png") {
		t.Errorf("Jump(0) should recover, got index=%d current=%q", c.Index, c.Current())
	}
}

// 移除位于当前下标之前的文件，游标自动前移一位并保持指向同一张图。
func TestCollectionRemoveBeforeIndexKeepsCurrent(t *testing.T) {
	p := func(name string) string { return filepath.Join("d", name) }
	c, _ := NewCollection(p("3.png"), []string{"1.png", "2.png", "3.png", "4.png"})
	if c.Index != 2 || c.Current() != p("3.png") {
		t.Fatalf("initial index=%d current=%q", c.Index, c.Current())
	}
	if !c.Remove(p("1.png")) {
		t.Fatal("collection should still have files")
	}
	if c.Index != 1 || c.Current() != p("3.png") || c.Position() != "2 / 3" {
		t.Errorf("after remove before: index=%d current=%q pos=%q", c.Index, c.Current(), c.Position())
	}
	if len(c.Files) != 3 || c.Files[0] != p("2.png") || c.Files[1] != p("3.png") || c.Files[2] != p("4.png") {
		t.Errorf("remaining files = %v", c.Files)
	}
}
