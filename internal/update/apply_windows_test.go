//go:build windows

package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestInstallFromSelfAndRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vlite.exe")
	self := filepath.Join(dir, "updates", "vlite.exe")
	if err := os.MkdirAll(filepath.Dir(self), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, target, "old-version")
	mustWrite(t, self, "new-version")

	old, err := installFromSelf(target, self)
	if err != nil {
		t.Fatalf("installFromSelf error: %v", err)
	}
	if old != target+".old" {
		t.Errorf("backup path = %q, want %q", old, target+".old")
	}
	if got := readFile(t, target); got != "new-version" {
		t.Errorf("target = %q, want new-version", got)
	}
	if got := readFile(t, target+".old"); got != "old-version" {
		t.Errorf("backup = %q, want old-version", got)
	}
	if _, err := os.Stat(target + ".new"); !os.IsNotExist(err) {
		t.Error(".new temp should not remain")
	}

	if err := rollbackExecutable(target, old); err != nil {
		t.Fatalf("rollbackExecutable error: %v", err)
	}
	if got := readFile(t, target); got != "old-version" {
		t.Errorf("target after rollback = %q, want old-version", got)
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Error("backup should be consumed by rollback")
	}
}

func TestInstallFromSelfWithoutExistingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vlite.exe")
	self := filepath.Join(dir, "self.exe")
	mustWrite(t, self, "new-version")
	if _, err := installFromSelf(target, self); err != nil {
		t.Fatalf("installFromSelf error: %v", err)
	}
	if got := readFile(t, target); got != "new-version" {
		t.Errorf("target = %q", got)
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Error("no backup expected when target did not exist")
	}
}

func TestInstallFromSelfRestoresOldVersionOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vlite.exe")
	mustWrite(t, target, "old-version")
	// 助手源文件不存在：复制失败后必须把旧版本恢复回原位。
	if _, err := installFromSelf(target, filepath.Join(dir, "missing-self.exe")); err == nil {
		t.Fatal("installFromSelf should fail when self is missing")
	}
	if got := readFile(t, target); got != "old-version" {
		t.Errorf("target after failed install = %q, want old-version", got)
	}
	if _, err := os.Stat(target + ".old"); !os.IsNotExist(err) {
		t.Error("backup should be moved back to target")
	}
	if _, err := os.Stat(target + ".new"); !os.IsNotExist(err) {
		t.Error(".new temp should be removed on failure")
	}
}

// .old 被占用（这里用非空目录模拟删不掉）时改用带时间戳的备份；回滚必须用实际备份路径。
func TestInstallFromSelfTimestampedBackupRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "vlite.exe")
	self := filepath.Join(dir, "self.exe")
	mustWrite(t, target, "old-version")
	mustWrite(t, self, "new-version")
	lockedOld := target + ".old"
	if err := os.MkdirAll(filepath.Join(lockedOld, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(lockedOld, "keep", "x"), "locked")

	old, err := installFromSelf(target, self)
	if err != nil {
		t.Fatalf("installFromSelf error: %v", err)
	}
	if old == lockedOld || !strings.HasPrefix(old, lockedOld+".") {
		t.Fatalf("backup path = %q, want timestamped fallback under %q", old, lockedOld)
	}
	if got := readFile(t, target); got != "new-version" {
		t.Errorf("target = %q, want new-version", got)
	}
	if got := readFile(t, old); got != "old-version" {
		t.Errorf("backup = %q, want old-version", got)
	}

	if err := rollbackExecutable(target, old); err != nil {
		t.Fatalf("rollbackExecutable error: %v", err)
	}
	if got := readFile(t, target); got != "old-version" {
		t.Errorf("target after rollback = %q, want old-version", got)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("timestamped backup should be consumed by rollback, err=%v", err)
	}
}

func TestCheckDirWritable(t *testing.T) {
	if err := checkDirWritable(t.TempDir()); err != nil {
		t.Errorf("temp dir should be writable: %v", err)
	}
	if err := checkDirWritable(filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Error("missing dir should not be writable")
	}
}

func TestCleanupArtifacts(t *testing.T) {
	dataDir := t.TempDir()
	exeDir := t.TempDir()
	exe := filepath.Join(exeDir, "vlite.exe")
	mustWrite(t, exe, "new")
	mustWrite(t, exe+".old", "old")
	mustWrite(t, exe+".old.20250101000000", "older")
	mustWrite(t, exe+".new", "partial")
	updatesDir := filepath.Join(dataDir, "VLite-updates")
	if err := os.MkdirAll(filepath.Join(updatesDir, "v0.2.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(updatesDir, "v0.2.0", "vlite.exe"), "staged")

	CleanupArtifacts(updatesDir, exe)

	// 最近一次备份保留一轮：.old 改名为 .old.prev，首启异常时还能手动恢复。
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Error(".old backup should be rotated to .old.prev")
	}
	if got := readFile(t, exe+".old.prev"); got != "old" {
		t.Errorf(".old.prev = %q, want old", got)
	}
	for _, gone := range []string{exe + ".old.20250101000000", exe + ".new"} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be cleaned", gone)
		}
	}
	if _, err := os.Stat(updatesDir); !os.IsNotExist(err) {
		t.Error("updates cache should be cleaned")
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("current exe must not be touched, got %q", got)
	}
	// 不存在的文件不应导致 panic 或破坏其它文件。
	CleanupArtifacts(filepath.Join(dataDir, "missing"), filepath.Join(exeDir, "missing.exe"))

	// 再启动一次：上一轮保留的 .old.prev 此时才清掉。
	CleanupArtifacts(filepath.Join(dataDir, "missing"), exe)
	if _, err := os.Stat(exe + ".old.prev"); !os.IsNotExist(err) {
		t.Error(".old.prev should be cleaned on the next startup")
	}
}

func TestWaitForPIDExitGoneProcess(t *testing.T) {
	if err := waitForPIDExit(0, time.Second); err != nil {
		t.Errorf("pid 0 should be treated as already exited: %v", err)
	}
	// 一个几乎不可能存在的 pid：OpenProcess 失败（进程不存在）应视为已退出。
	if err := waitForPIDExit(0x7ffffff0, 100*time.Millisecond); err != nil {
		t.Errorf("missing pid should be treated as exited: %v", err)
	}
}

func TestRunApplyHelperRejectsBadTarget(t *testing.T) {
	cases := []HelperRequest{
		{Target: ""},
		{Target: `relative\vlite.exe`},
		{Target: `C:\Apps\vlite.txt`},
	}
	for _, req := range cases {
		if err := RunApplyHelper(req); err == nil {
			t.Errorf("RunApplyHelper(%+v) should fail", req)
		}
	}
	// 目标存在但没有令牌（手工 CLI 调用）：必须拒绝，不能变成任意 exe 覆盖。
	target := filepath.Join(t.TempDir(), "vlite.exe")
	mustWrite(t, target, "exe")
	if err := RunApplyHelper(HelperRequest{Target: target}); err == nil || !strings.Contains(err.Error(), "令牌") {
		t.Errorf("RunApplyHelper without token: err=%v, want token error", err)
	}
	if got := readFile(t, target); got != "exe" {
		t.Errorf("target must be untouched, got %q", got)
	}
}

func TestApplyToken(t *testing.T) {
	tok, err := newApplyToken()
	if err != nil {
		t.Fatal(err)
	}
	if !validApplyToken(tok) {
		t.Fatalf("generated token %q should be valid", tok)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A", 32), strings.Repeat("g", 32), strings.Repeat("a", 31)} {
		if validApplyToken(bad) {
			t.Errorf("token %q should be invalid", bad)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}
