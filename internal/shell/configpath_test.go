package shell

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestDataDirUsesLocalAppData(t *testing.T) {
	local := t.TempDir()
	t.Setenv("VLITE_DATA_DIR", "")
	t.Setenv("LOCALAPPDATA", local)
	if got, want := DataDir(), filepath.Join(local, "VLite"); got != want {
		t.Fatalf("DataDir = %q, want %q", got, want)
	}
	override := filepath.Join(t.TempDir(), "custom")
	t.Setenv("VLITE_DATA_DIR", override)
	if got := DataDir(); got != override {
		t.Fatalf("DataDir override = %q, want %q", got, override)
	}
}

func TestMigrateLegacyDataMovesEverything(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()
	now := time.Now()
	writeTestFile(t, filepath.Join(oldDir, "config.json"), "old-config", now)
	writeTestFile(t, filepath.Join(oldDir, "geometry.json"), "old-geo", now)
	writeTestFile(t, filepath.Join(oldDir, "vlite.log"), "old-log", now)
	writeTestFile(t, filepath.Join(oldDir, "data", "clipboard.json"), "old-history", now)
	writeTestFile(t, filepath.Join(oldDir, "clipboard-images", "a.png"), "png", now)

	if moved := migrateLegacyData(oldDir, newDir); moved != 5 {
		t.Fatalf("moved = %d, want 5", moved)
	}
	if got := readTestFile(t, filepath.Join(newDir, "config.json")); got != "old-config" {
		t.Errorf("config = %q", got)
	}
	if got := readTestFile(t, filepath.Join(newDir, "data", "clipboard.json")); got != "old-history" {
		t.Errorf("history = %q", got)
	}
	if got := readTestFile(t, filepath.Join(newDir, "clipboard-images", "a.png")); got != "png" {
		t.Errorf("image = %q", got)
	}
	for _, name := range []string{"config.json", "geometry.json", "vlite.log", "data", "clipboard-images"} {
		if _, err := os.Stat(filepath.Join(oldDir, name)); !os.IsNotExist(err) {
			t.Errorf("old %s should be moved away, err=%v", name, err)
		}
	}
	if moved := migrateLegacyData(oldDir, newDir); moved != 0 {
		t.Fatalf("second migrate moved = %d, want 0", moved)
	}
}

func TestMigrateLegacyDataPrefersRunDirAndBacksUp(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()
	writeTestFile(t, filepath.Join(oldDir, "config.json"), "run-dir-config", time.Now())
	writeTestFile(t, filepath.Join(newDir, "config.json"), "old-target-config", time.Now().Add(-time.Hour))
	writeTestFile(t, filepath.Join(oldDir, "geometry.json"), "run-dir-geo", time.Now())
	writeTestFile(t, filepath.Join(newDir, "geometry.json"), "old-target-geo", time.Now().Add(-time.Hour))

	if moved := migrateLegacyData(oldDir, newDir); moved != 2 {
		t.Fatalf("moved = %d, want 2", moved)
	}
	if got := readTestFile(t, filepath.Join(newDir, "config.json")); got != "run-dir-config" {
		t.Errorf("config should come from run dir, got %q", got)
	}
	if got := readTestFile(t, filepath.Join(newDir, "geometry.json")); got != "run-dir-geo" {
		t.Errorf("geometry should come from run dir, got %q", got)
	}
	legacy, err := os.ReadDir(filepath.Join(newDir, "legacy"))
	if err != nil {
		t.Fatalf("legacy backup dir missing: %v", err)
	}
	if len(legacy) != 2 {
		t.Fatalf("legacy backups = %d, want 2", len(legacy))
	}
	for _, name := range []string{"config.json", "geometry.json"} {
		if _, err := os.Stat(filepath.Join(oldDir, name)); !os.IsNotExist(err) {
			t.Errorf("old %s should be moved away", name)
		}
	}
}

func TestMigrateLegacyDataAppendsLog(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()
	writeTestFile(t, filepath.Join(oldDir, "vlite.log"), "old-log\n", time.Now())
	writeTestFile(t, filepath.Join(newDir, "vlite.log"), "new-log\n", time.Now())
	if moved := migrateLegacyData(oldDir, newDir); moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}
	if got := readTestFile(t, filepath.Join(newDir, "vlite.log")); got != "new-log\nold-log\n" {
		t.Fatalf("merged log = %q", got)
	}
	if _, err := os.Stat(filepath.Join(oldDir, "vlite.log")); !os.IsNotExist(err) {
		t.Fatalf("old log should be removed, err=%v", err)
	}
}
