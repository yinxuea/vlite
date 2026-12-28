package store

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

func TestLoadSaveRoundTrip(t *testing.T) {
	cfg := core.DefaultConfig()
	p := Load(cfg)
	if !p.Prefs.AutoCapture || p.Prefs.MaxItems != domain.MaxItemsDefault {
		t.Fatalf("default prefs = %+v", p.Prefs)
	}
	now := time.Now()
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "hello", At: now}, p.Prefs.MaxItems)
	p.Prefs.MaxItems = 42
	if err := Save(&cfg, p); err != nil {
		t.Fatal(err)
	}
	back := Load(cfg)
	if back.Prefs.MaxItems != 42 || len(back.History.Entries) != 1 || back.History.Entries[0].Text != "hello" {
		t.Fatalf("round trip = %+v", back)
	}
	if Revision() == 0 {
		t.Fatal("save should bump revision")
	}
}

func TestSaveImageAndPathSafety(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	name, w, h, err := SaveImage(dir, buf.Bytes())
	if err != nil || w != 3 || h != 2 || name == "" {
		t.Fatalf("SaveImage = %q %dx%d %v", name, w, h, err)
	}
	path := ImagePath(dir, name)
	if path == "" {
		t.Fatal("valid image name rejected")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, buf.Bytes()) {
		t.Fatalf("saved bytes mismatch: %v", err)
	}
	if _, _, _, err := SaveImage(dir, []byte("not png")); err == nil {
		t.Fatal("invalid png should fail")
	}
	for _, bad := range []string{"../secret.png", `..\secret.png`, "a.jpg", "dir/a.png"} {
		if got := ImagePath(dir, bad); got != "" {
			t.Errorf("unsafe name %q accepted: %s", bad, got)
		}
	}
	if filepath.Dir(ImagePath(dir, name)) != ImageDir(dir) {
		t.Fatal("image escaped cache dir")
	}
	RemoveImage(dir, name)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("RemoveImage did not delete")
	}
}

func TestSeparatedHistoryStorage(t *testing.T) {
	cfg := core.DefaultConfig()
	dir := t.TempDir()
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "first", At: time.Now()}, p.Prefs.MaxItems)
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(HistoryPath(dir)); err != nil {
		t.Fatalf("history snapshot missing: %v", err)
	}
	raw := string(cfg.ToolData[DataKey])
	if bytes.Contains([]byte(raw), []byte("first")) || bytes.Contains([]byte(raw), []byte(`"history"`)) {
		t.Fatalf("config should not contain history after split: %s", raw)
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 1 || back.History.Entries[0].Text != "first" {
		t.Fatalf("round trip = %+v", back)
	}
	// 修改一条记录应追加增量日志，而不是重写整份快照。
	back.History.Entries[0].UseCount = 3
	if err := Save(&cfg, back, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LogPath(dir)); err != nil {
		t.Fatalf("incremental log missing: %v", err)
	}
	back2 := Load(cfg, dir)
	if len(back2.History.Entries) != 1 || back2.History.Entries[0].UseCount != 3 {
		t.Fatalf("log replay = %+v", back2)
	}
}

func TestUpdatePrefsKeepsHistoryAndClearHistory(t *testing.T) {
	dir := t.TempDir()
	SetDataDir(dir)
	t.Cleanup(func() { SetDataDir("") })
	cfg := core.DefaultConfig()
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "keep me", At: time.Now()}, p.Prefs.MaxItems)
	if err := Save(&cfg, p); err != nil {
		t.Fatal(err)
	}
	if err := UpdatePrefs(&cfg, func(p *domain.Prefs) { p.MaxItems = 42 }); err != nil {
		t.Fatal(err)
	}
	back := Load(cfg)
	if back.Prefs.MaxItems != 42 || len(back.History.Entries) != 1 || back.History.Entries[0].Text != "keep me" {
		t.Fatalf("prefs update lost history: %+v", back)
	}
	if err := ClearHistory(&cfg); err != nil {
		t.Fatal(err)
	}
	back = Load(cfg)
	if len(back.History.Entries) != 0 || back.Prefs.MaxItems != 42 {
		t.Fatalf("clear history = %+v", back)
	}
}

func TestMigrateLegacyHistory(t *testing.T) {
	cfg := core.DefaultConfig()
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "legacy entry", At: time.Now()}, p.Prefs.MaxItems)
	if err := Save(&cfg, p); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(cfg.ToolData[DataKey], []byte("legacy entry")) {
		t.Fatal("legacy fixture should keep history in config")
	}
	dir := t.TempDir()
	if !Migrate(&cfg, dir) {
		t.Fatal("Migrate should move legacy history")
	}
	if bytes.Contains(cfg.ToolData[DataKey], []byte("legacy entry")) || bytes.Contains(cfg.ToolData[DataKey], []byte(`"history"`)) {
		t.Fatalf("config still has history after migrate: %s", cfg.ToolData[DataKey])
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 1 || back.History.Entries[0].Text != "legacy entry" {
		t.Fatalf("migrated history = %+v", back)
	}
	if Migrate(&cfg, dir) {
		t.Fatal("second Migrate should be a no-op")
	}
}

func TestHistoryBudgetEvictsOldest(t *testing.T) {
	cfg := core.DefaultConfig()
	dir := t.TempDir()
	p := Payload{Prefs: domain.DefaultPrefs()}
	now := time.Now()
	big := string(bytes.Repeat([]byte("a"), 8<<20))
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: big + "1", At: now.Add(-2 * time.Second)}, 100)
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: big + "2", At: now.Add(-time.Second)}, 100)
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: big + "3", At: now}, 100)
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 2 {
		t.Fatalf("budget should evict oldest, got %d entries", len(back.History.Entries))
	}
	for _, e := range back.History.Entries {
		if e.Text == big+"1" {
			t.Fatal("oldest entry should be evicted")
		}
	}
	if fi, err := os.Stat(HistoryPath(dir)); err != nil {
		t.Fatal(err)
	} else if fi.Size() > MaxDataBytes {
		t.Fatalf("snapshot size %d exceeds budget %d", fi.Size(), MaxDataBytes)
	}
}

func TestIncrementalLogCompacts(t *testing.T) {
	cfg := core.DefaultConfig()
	dir := t.TempDir()
	p := Payload{Prefs: domain.DefaultPrefs()}
	now := time.Now()
	for i := 0; i < 60; i++ {
		text := strconv.Itoa(i) + string(bytes.Repeat([]byte{byte('a' + i%26)}, 20_000))
		p.History.Add(&domain.Entry{Kind: domain.KindText, Text: text, At: now.Add(time.Duration(i) * time.Millisecond)}, 100)
	}
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LogPath(dir)); err == nil {
		t.Fatal("first save should write snapshot without log")
	}
	// 更新全部条目，累计日志超过 1MB 后应自动压缩回快照。
	for i, e := range p.History.Entries {
		e.Text = strconv.Itoa(i) + string(bytes.Repeat([]byte{byte('A' + i%26)}, 20_000))
	}
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LogPath(dir)); err == nil {
		t.Fatal("large log should be compacted and removed")
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 60 {
		t.Fatalf("after compaction entries = %d, want 60", len(back.History.Entries))
	}
	for _, e := range back.History.Entries {
		if bytes.Contains([]byte(e.Text), []byte("aaaa")) {
			t.Fatalf("compacted snapshot has stale entry: %q", e.Text[:4])
		}
	}
}
