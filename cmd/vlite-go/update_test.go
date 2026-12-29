package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yinxuea/vlite-go/internal/update"
)

func TestSafeReleaseFileName(t *testing.T) {
	valid := []string{
		"vlite-v0.2.0-x86_64-windows.zip",
		"vlite-v0.2.0-beta.1-x86_64-windows.zip",
	}
	for _, name := range valid {
		if got, err := safeReleaseFileName(name); err != nil || got != name {
			t.Errorf("safeReleaseFileName(%q) = %q, %v", name, got, err)
		}
	}
	invalid := []string{
		"",
		"../vlite-v0.2.0-x86_64-windows.zip",
		`dir\vlite-v0.2.0-x86_64-windows.zip`,
		"dir/vlite-v0.2.0-x86_64-windows.zip",
		`C:\vlite-v0.2.0-x86_64-windows.zip`,
		"vlite-v0.2.0-x86_64-windows.exe",
		"evil.zip",
	}
	for _, name := range invalid {
		if got, err := safeReleaseFileName(name); err == nil {
			t.Errorf("safeReleaseFileName(%q) = %q, want error", name, got)
		}
	}
}

func TestSafeVersionDir(t *testing.T) {
	cases := map[string]string{
		"v0.2.0":         "0.2.0",
		"V0.2.0-beta.1":  "V0.2.0-beta.1",
		"../evil":        "..evil",
		"":               "latest",
		"///":            "latest",
		`0.2.0\..\evil`:  "0.2.0..evil",
		"v1.2.3+build.5": "1.2.3build.5",
		".":              "latest",
		"..":             "latest",
		"...":            "latest",
		"v.":             "latest",
	}
	for in, want := range cases {
		got := safeVersionDir(in)
		if got != want {
			t.Errorf("safeVersionDir(%q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, `/\:`) || got == "." || got == ".." {
			t.Errorf("safeVersionDir(%q) = %q is not a safe single path segment", in, got)
		}
	}
}

func TestInsideDir(t *testing.T) {
	base := t.TempDir()
	updates := filepath.Join(base, "updates")
	if !insideDir(filepath.Join(updates, "v0.2.0", "vlite.exe"), updates) {
		t.Error("staged exe should be inside updates dir")
	}
	if insideDir(updates, updates) {
		t.Error("dir itself is not inside itself")
	}
	if insideDir(filepath.Join(base, "other", "vlite.exe"), updates) {
		t.Error("sibling dir must not be inside updates dir")
	}
	if insideDir(filepath.Join(updates, "..", "vlite.exe"), updates) {
		t.Error("traversal path must not be inside updates dir")
	}
}

// 更新下载/暂存目录必须是系统临时目录下的 VLite-updates，而不是应用数据目录。
func TestUpdatesDirIsSystemTemp(t *testing.T) {
	dir := update.UpdatesDir()
	rel, err := filepath.Rel(os.TempDir(), dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		t.Fatalf("UpdatesDir() = %q, want a subdirectory of the system temp dir %q (rel=%q, err=%v)", dir, os.TempDir(), rel, err)
	}
	if filepath.Base(dir) != "VLite-updates" {
		t.Errorf("UpdatesDir() = %q, want base name VLite-updates", dir)
	}
	staged := filepath.Join(dir, "0.1.5-3", "vlite.exe")
	if !insideDir(staged, update.UpdatesDir()) {
		t.Errorf("staged exe %q should be accepted inside UpdatesDir()", staged)
	}
}

func TestUpdateInfoFromRelease(t *testing.T) {
	rel := update.Release{Tag: "0.2.0", Name: "VLite 0.2.0", Body: "notes", HTMLURL: "https://example.invalid/r"}
	asset := update.Asset{Name: "vlite-v0.2.0-x86_64-windows.zip", Size: 123}
	info := updateInfoFromRelease(rel, asset, true)
	if info.Tag != "v0.2.0" || info.AssetName != asset.Name || info.AssetSize != 123 || !info.Available {
		t.Errorf("info = %+v", info)
	}
	if info.Name != "VLite 0.2.0" || info.Notes != "notes" || info.URL != rel.HTMLURL {
		t.Errorf("info metadata = %+v", info)
	}
	rel.Tag = "v0.2.1"
	if info := updateInfoFromRelease(rel, asset, false); info.Tag != "v0.2.1" || info.Available {
		t.Errorf("info = %+v", info)
	}
}

func TestUpdateErrorText(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "超时"},
		{fmt.Errorf("wrapped: %w", update.ErrRateLimited), "过于频繁"},
		{fmt.Errorf("wrapped: %w", update.ErrNoRelease), "正式版本"},
		{fmt.Errorf("wrapped: %w", update.ErrNoAsset), "安装包"},
		{fmt.Errorf("wrapped: %w", update.ErrNoChecksum), "SHA-256"},
		{errors.New("boom"), "boom"},
		{nil, ""},
	}
	for _, c := range cases {
		got := updateErrorText(c.err)
		if !strings.Contains(got, c.want) {
			t.Errorf("updateErrorText(%v) = %q, want containing %q", c.err, got, c.want)
		}
	}
	long := errors.New(strings.Repeat("长", 300))
	if got := updateErrorText(long); len([]rune(got)) > 161 {
		t.Errorf("long error should be truncated, len=%d", len([]rune(got)))
	}
}
