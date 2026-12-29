package update

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeZip(t *testing.T, files map[string][]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "release.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func fakeExe() []byte {
	b := bytes.Repeat([]byte{0x90}, 256)
	copy(b, "MZ")
	return b
}

func TestStageZipExtractsRootExe(t *testing.T) {
	exe := fakeExe()
	zipPath := writeZip(t, map[string][]byte{
		"vlite.exe":        exe,
		"README.txt":       []byte("ignored"),
		"nested/other.txt": []byte("ignored"),
	})
	out := filepath.Join(t.TempDir(), "updates", "vlite.exe")
	if err := StageZip(zipPath, out); err != nil {
		t.Fatalf("StageZip error: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, exe) {
		t.Error("staged exe content mismatch")
	}
	if _, err := os.Stat(out + ".part"); !os.IsNotExist(err) {
		t.Error("part file should not remain")
	}
}

func TestStageZipRejectsInvalidArchives(t *testing.T) {
	cases := []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"missing exe", map[string][]byte{"README.txt": []byte("x")}, "没有找到 vlite.exe"},
		{"nested only", map[string][]byte{"sub/vlite.exe": fakeExe()}, "没有找到 vlite.exe"},
		{"path traversal", map[string][]byte{"../vlite.exe": fakeExe()}, "没有找到 vlite.exe"},
		{"duplicate exe", map[string][]byte{"vlite.exe": fakeExe(), "VLITE.EXE": fakeExe()}, "多个 vlite.exe"},
		{"not PE", map[string][]byte{"vlite.exe": []byte("this is not a PE file, just text.....................................................................")}, "不是有效的 Windows 可执行文件"},
		{"too small", map[string][]byte{"vlite.exe": []byte("MZ")}, "不是有效的 Windows 可执行文件"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zipPath := writeZip(t, tc.files)
			outDir := t.TempDir()
			out := filepath.Join(outDir, "vlite.exe")
			err := StageZip(zipPath, out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("StageZip error = %v, want containing %q", err, tc.want)
			}
			if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
				t.Error("output should not exist on failure")
			}
			// 路径穿越条目不能被写到上层目录。
			if _, statErr := os.Stat(filepath.Join(filepath.Dir(outDir), "vlite.exe")); statErr == nil {
				t.Error("traversal entry must not be extracted")
			}
		})
	}
}

func TestStageZipCaseInsensitiveExeName(t *testing.T) {
	exe := fakeExe()
	zipPath := writeZip(t, map[string][]byte{"VLITE.EXE": exe})
	out := filepath.Join(t.TempDir(), "vlite.exe")
	if err := StageZip(zipPath, out); err != nil {
		t.Fatalf("StageZip error: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(got, exe) {
		t.Fatalf("staged exe mismatch: %v", err)
	}
}
