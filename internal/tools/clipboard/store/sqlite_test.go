package store

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/storage"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

func withSQLiteStore(t *testing.T) (*storage.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	storage.SetDefault(s)
	t.Cleanup(func() {
		storage.SetDefault(nil)
		_ = s.Close()
	})
	return s, dir
}

func TestSQLiteHistoryRoundTripEncrypted(t *testing.T) {
	s, dir := withSQLiteStore(t)
	cfg := core.DefaultConfig()
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.Prefs.MaxItems = 500
	now := time.Now()
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "绝密剪贴板内容-secret-token", At: now}, 100)
	p.History.Add(&domain.Entry{Kind: domain.KindLink, Text: "https://example.com/private", At: now.Add(time.Second)}, 100)
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	// 数据库文件里不能出现明文剪贴板内容。
	raw, err := os.ReadFile(filepath.Join(dir, storage.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"绝密剪贴板内容", "secret-token", "example.com/private"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("database leaks plaintext %q", secret)
		}
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 2 {
		t.Fatalf("loaded %d entries", len(back.History.Entries))
	}
	found := false
	for _, e := range back.History.Entries {
		if e.Text == "绝密剪贴板内容-secret-token" {
			found = true
		}
	}
	if !found {
		t.Fatalf("decrypted entries = %+v", back.History.Entries)
	}
	if err := UpdatePrefs(&cfg, func(p *domain.Prefs) { p.MaxItems = 42 }); err != nil {
		t.Fatal(err)
	}
	back = Load(cfg, dir)
	if back.Prefs.MaxItems != 42 || len(back.History.Entries) != 2 {
		t.Fatalf("prefs update = %+v", back.Prefs)
	}
	if err := ClearHistory(&cfg); err != nil {
		t.Fatal(err)
	}
	if len(Load(cfg, dir).History.Entries) != 0 {
		t.Fatal("clear history failed")
	}
	_ = s
}

func TestSQLiteQueryPaginationFiltersAndSort(t *testing.T) {
	_, dir := withSQLiteStore(t)
	cfg := core.DefaultConfig()
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.Prefs.MaxItems = 500
	base := time.Now().Add(-10 * 24 * time.Hour)
	for i := 0; i < 120; i++ {
		kind := domain.KindText
		text := "普通文本 " + itoaTest(i)
		if i%5 == 0 {
			kind = domain.KindLink
			text = "https://example.com/item/" + itoaTest(i)
		}
		if i%7 == 0 {
			kind = domain.KindFiles
			text = `C:\docs\file` + itoaTest(i) + ".txt"
		}
		e := &domain.Entry{
			Kind: kind, Text: text, At: base.Add(time.Duration(i) * time.Minute),
			UseCount: i % 9, Pinned: i == 0,
		}
		if kind == domain.KindFiles {
			e.Files = []string{text}
		}
		p.History.Add(e, 500)
	}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "需要全文搜索的关键词 needle-xyz", At: time.Now(), UseCount: 99}, 500)
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}

	// 分页：每页 25 条，第 2 页与总数。
	page1, err := Query(cfg, QueryOptions{Limit: 25, Offset: 0}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if page1.Total != 121 || len(page1.Entries) != 25 || !page1.HasMore {
		t.Fatalf("page1 total=%d len=%d hasMore=%v", page1.Total, len(page1.Entries), page1.HasMore)
	}
	page2, err := Query(cfg, QueryOptions{Limit: 25, Offset: 25}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Entries) != 25 || page2.Offset != 25 {
		t.Fatalf("page2 len=%d offset=%d", len(page2.Entries), page2.Offset)
	}
	seen := map[string]bool{}
	for _, e := range append(page1.Entries, page2.Entries...) {
		if seen[e.ID] {
			t.Fatalf("duplicate entry across pages: %s", e.ID)
		}
		seen[e.ID] = true
	}
	last, err := Query(cfg, QueryOptions{Limit: 25, Offset: 100}, dir)
	if err != nil || len(last.Entries) != 21 || last.HasMore {
		t.Fatalf("last page len=%d hasMore=%v err=%v", len(last.Entries), last.HasMore, err)
	}

	// 类型过滤。
	links, err := Query(cfg, QueryOptions{Kind: domain.KindLink, Limit: 100}, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range links.Entries {
		if e.Kind != domain.KindLink {
			t.Fatalf("kind filter returned %q", e.Kind)
		}
	}
	if links.Total == 0 || links.Total >= 121 {
		t.Fatalf("link total = %d", links.Total)
	}

	// 固定过滤。
	pinned, err := Query(cfg, QueryOptions{Kind: domain.KindPinned, Limit: 100}, dir)
	if err != nil || pinned.Total != 1 || !pinned.Entries[0].Pinned {
		t.Fatalf("pinned total=%d err=%v", pinned.Total, err)
	}

	// 时间范围：今天只应包含刚加入的关键词条目。
	today, err := Query(cfg, QueryOptions{TimeRange: domain.TimeToday, Limit: 100}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if today.Total != 1 || !strings.Contains(today.Entries[0].Text, "needle-xyz") {
		t.Fatalf("today total=%d entries=%+v", today.Total, today.Entries)
	}

	// 常用优先排序：needle 条目 UseCount=99 排第一（固定项优先除外）。
	freq, err := Query(cfg, QueryOptions{Sort: domain.SortFrequent, Limit: 100}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(freq.Entries) < 2 || !strings.Contains(freq.Entries[1].Text, "needle-xyz") {
		t.Fatalf("frequent sort head = %q / %q", freq.Entries[0].Text, freq.Entries[1].Text)
	}

	// 全文搜索：命中加密文本内容，并支持分页参数。
	search, err := Query(cfg, QueryOptions{Search: "needle-xyz", Limit: 10}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if search.Total != 1 || !strings.Contains(search.Entries[0].Text, "needle-xyz") {
		t.Fatalf("full text search = %+v", search.Entries)
	}
	searchLink, err := Query(cfg, QueryOptions{Search: "item/1", Kind: domain.KindLink, Limit: 100}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if searchLink.Total == 0 {
		t.Fatal("search with kind filter returned nothing")
	}
}

func TestSQLiteMigrateLegacyAndEncryptImages(t *testing.T) {
	dir := t.TempDir()
	cfg := core.DefaultConfig()
	// 未启用 SQLite 时写入旧版 data/clipboard.json + 明文图片缓存。
	p := Payload{Prefs: domain.DefaultPrefs()}
	p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "legacy-sqlite-migrate", At: time.Now()}, 100)
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	name, _, _, err := SaveImage(dir, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p.History.Add(&domain.Entry{Kind: domain.KindImage, ImageFile: name, ImageW: 2, ImageH: 2, Text: "图片", At: time.Now()}, 100)
	if err := Save(&cfg, p, dir); err != nil {
		t.Fatal(err)
	}
	imgPath := ImagePath(dir, name)
	if raw, err := os.ReadFile(imgPath); err != nil || !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatalf("legacy image should be plaintext png: %v", err)
	}
	s, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	storage.SetDefault(s)
	t.Cleanup(func() { storage.SetDefault(nil); _ = s.Close() })
	if !Migrate(&cfg, dir) {
		t.Fatal("Migrate to SQLite should move legacy data")
	}
	back := Load(cfg, dir)
	if len(back.History.Entries) != 2 {
		t.Fatalf("migrated entries = %d", len(back.History.Entries))
	}
	if _, err := os.Stat(HistoryPath(dir)); !os.IsNotExist(err) {
		t.Fatal("legacy data/clipboard.json should be removed")
	}
	raw, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatal("image cache should be encrypted after migration")
	}
	got, err := ReadImage(dir, name)
	if err != nil || !bytes.Equal(got, buf.Bytes()) {
		t.Fatalf("ReadImage decrypted mismatch: %v", err)
	}
}

func TestSQLiteImageSaveEncryptedAndConcurrentWrites(t *testing.T) {
	_, dir := withSQLiteStore(t)
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	_ = png.Encode(&buf, img)
	name, w, h, err := SaveImage(dir, buf.Bytes())
	if err != nil || w != 2 || h != 2 {
		t.Fatalf("SaveImage = %q %dx%d %v", name, w, h, err)
	}
	raw, _ := os.ReadFile(ImagePath(dir, name))
	if bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatal("image should be encrypted in SQLite mode")
	}
	if got, err := ReadImage(dir, name); err != nil || !bytes.Equal(got, buf.Bytes()) {
		t.Fatalf("ReadImage = %v", err)
	}

	// 并发写入：WAL + 单连接 + busy_timeout，不应报错或损坏。
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			cfg := core.DefaultConfig()
			for i := 0; i < 10; i++ {
				p := Payload{Prefs: domain.DefaultPrefs()}
				p.History.Add(&domain.Entry{Kind: domain.KindText, Text: "concurrent-" + itoaTest(n) + "-" + itoaTest(i), At: time.Now()}, 100)
				if err := Save(&cfg, p, dir); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent save error: %v", err)
	}
	if got := Load(core.DefaultConfig(), dir); len(got.History.Entries) == 0 {
		t.Fatal("history empty after concurrent writes")
	}
}

func itoaTest(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
