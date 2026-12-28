package hotreload

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "cmd", "vlite-go")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := findRoot(nested)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("findRoot() = %q, want %q", got, root)
	}
}

func TestFindRootMissing(t *testing.T) {
	if _, err := findRoot(t.TempDir()); err == nil {
		t.Fatal("findRoot() 在没有 go.mod 时应返回错误")
	}
}

func TestSnapshotFilters(t *testing.T) {
	root := t.TempDir()
	files := []string{
		"go.mod",
		"go.sum",
		"internal/foo.go",
		"readme.txt",
		"legacy/rust/crates/old.go",
		".git/hooks/hook.go",
		"dist/gen.go",
		".hidden/secret.go",
	}
	for _, name := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got, err := snapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"go.mod", "go.sum", "internal/foo.go"}
	if len(got) != len(want) {
		t.Fatalf("snapshot() 采集了 %d 个文件，want %d: %v", len(got), len(want), got)
	}
	for _, name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("snapshot() 缺少 %q", name)
		}
	}
}

func TestChanged(t *testing.T) {
	a := map[string]fileStamp{"a.go": {1, 10}, "b.go": {2, 20}}
	b := map[string]fileStamp{"a.go": {1, 10}, "b.go": {2, 20}}
	if changed(a, b) {
		t.Fatal("相同指纹不应判定为变更")
	}

	b["a.go"] = fileStamp{modTime: 3, size: 10}
	if !changed(a, b) {
		t.Fatal("修改时间变化应判定为变更")
	}

	b = map[string]fileStamp{"a.go": {1, 10}, "b.go": {2, 20}, "c.go": {3, 30}}
	if !changed(a, b) {
		t.Fatal("新增文件应判定为变更")
	}

	b = map[string]fileStamp{"a.go": {1, 10}}
	if !changed(a, b) {
		t.Fatal("删除文件应判定为变更")
	}
}

func TestNewBuildPath(t *testing.T) {
	if got, want := newBuildPath(`C:\tmp\vlite-dev.exe`), `C:\tmp\vlite-dev.new.exe`; got != want {
		t.Fatalf("newBuildPath() = %q, want %q", got, want)
	}
	if got, want := newBuildPath("/tmp/vlite-dev"), "/tmp/vlite-dev.new.exe"; got != want {
		t.Fatalf("newBuildPath() = %q, want %q", got, want)
	}
}

// 判断外部启动的 exe 是否为热重载产物：Windows 路径大小写不敏感。
func TestIsSameExecutable(t *testing.T) {
	if !isSameExecutable(`C:\Temp\vlite-hotreload\vlite-dev.exe`, `c:\temp\vlite-hotreload\VLITE-DEV.EXE`) {
		t.Error("paths differing only in case should match")
	}
	if !isSameExecutable(`C:\Temp\vlite-hotreload\vlite-dev.exe`, `C:\Temp\vlite-hotreload\.\vlite-dev.exe`) {
		t.Error("paths with dot segment should match")
	}
	if isSameExecutable(`C:\Temp\vlite-hotreload\vlite-dev.exe`, `C:\Temp\vlite-hotreload\vlite.exe`) {
		t.Error("different executables should not match")
	}
	if isSameExecutable("", `C:\Temp\vlite-hotreload\vlite-dev.exe`) ||
		isSameExecutable(`C:\Temp\vlite-hotreload\vlite-dev.exe`, "") {
		t.Error("empty path should not match")
	}
}
