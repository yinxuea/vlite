package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/storage"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// QueryOptions 是剪贴板历史的分页/复杂查询参数。
type QueryOptions struct {
	Search    string
	Kind      domain.Kind // "" 全部；KindPinned 只看固定；其它为具体类型
	TimeRange int
	Sort      int
	Limit     int
	Offset    int
	Now       time.Time
}

// Page 是一页查询结果。
type Page struct {
	Entries []*domain.Entry
	Total   int
	Limit   int
	Offset  int
	HasMore bool
}

const clipboardSchema = `
CREATE TABLE IF NOT EXISTS clipboard_entries (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	pinned INTEGER NOT NULL DEFAULT 0,
	use_count INTEGER NOT NULL DEFAULT 0,
	at INTEGER NOT NULL,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	fingerprint TEXT NOT NULL DEFAULT '',
	content_hash TEXT NOT NULL DEFAULT '',
	text_enc BLOB,
	html_enc BLOB,
	files_enc BLOB,
	image_file TEXT NOT NULL DEFAULT '',
	image_w INTEGER NOT NULL DEFAULT 0,
	image_h INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_clipboard_order ON clipboard_entries(pinned DESC, at DESC);
CREATE INDEX IF NOT EXISTS idx_clipboard_kind ON clipboard_entries(kind, pinned DESC, at DESC);
CREATE INDEX IF NOT EXISTS idx_clipboard_use ON clipboard_entries(use_count DESC, at DESC);
CREATE INDEX IF NOT EXISTS idx_clipboard_at ON clipboard_entries(at DESC);
`

func ensureClipboardSchema(s *storage.Store) error {
	_, err := s.DB().Exec(clipboardSchema)
	return err
}

func entryHash(e *domain.Entry) string {
	b, err := json.Marshal(e)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func encryptString(s *storage.Store, value string) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	return s.Encrypt([]byte(value))
}

func decryptString(s *storage.Store, blob []byte) (string, error) {
	if len(blob) == 0 {
		return "", nil
	}
	b, err := s.Decrypt(blob)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEntry(s *storage.Store, sc rowScanner) (*domain.Entry, error) {
	var e domain.Entry
	var kind string
	var pinned int
	var at int64
	var textEnc, htmlEnc, filesEnc []byte
	if err := sc.Scan(
		&e.ID, &kind, &pinned, &e.UseCount, &at, &e.Fingerprint,
		&textEnc, &htmlEnc, &filesEnc, &e.ImageFile, &e.ImageW, &e.ImageH,
	); err != nil {
		return nil, err
	}
	e.Kind = domain.Kind(kind)
	e.Pinned = pinned != 0
	e.At = time.Unix(0, at)
	var err error
	if e.Text, err = decryptString(s, textEnc); err != nil {
		return nil, fmt.Errorf("解密剪贴板文本失败: %w", err)
	}
	if e.HTML, err = decryptString(s, htmlEnc); err != nil {
		return nil, fmt.Errorf("解密剪贴板 HTML 失败: %w", err)
	}
	if filesJSON, err := decryptString(s, filesEnc); err != nil {
		return nil, fmt.Errorf("解密剪贴板文件列表失败: %w", err)
	} else if filesJSON != "" {
		if err := json.Unmarshal([]byte(filesJSON), &e.Files); err != nil {
			return nil, fmt.Errorf("解析剪贴板文件列表失败: %w", err)
		}
	}
	return &e, nil
}

func loadHistorySQLite(s *storage.Store) (domain.History, error) {
	if err := ensureClipboardSchema(s); err != nil {
		return domain.History{}, err
	}
	rows, err := s.DB().Query(`SELECT id, kind, pinned, use_count, at, fingerprint,
		text_enc, html_enc, files_enc, image_file, image_w, image_h
		FROM clipboard_entries ORDER BY pinned DESC, at DESC`)
	if err != nil {
		return domain.History{}, err
	}
	defer rows.Close()
	var h domain.History
	for rows.Next() {
		e, err := scanEntry(s, rows)
		if err != nil {
			return domain.History{}, err
		}
		h.Entries = append(h.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return domain.History{}, err
	}
	h.Normalize(0)
	return h, nil
}

func saveHistorySQLite(s *storage.Store, h *domain.History) error {
	if err := ensureClipboardSchema(s); err != nil {
		return err
	}
	tx, err := s.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing := map[string]string{}
	rows, err := tx.Query(`SELECT id, content_hash FROM clipboard_entries`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, hash string
		if err := rows.Scan(&id, &hash); err != nil {
			rows.Close()
			return err
		}
		existing[id] = hash
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	newIDs := map[string]bool{}
	for _, e := range h.Entries {
		if e == nil {
			continue
		}
		newIDs[e.ID] = true
		hash := entryHash(e)
		if old, ok := existing[e.ID]; ok && old == hash {
			continue
		}
		textEnc, err := encryptString(s, e.Text)
		if err != nil {
			return err
		}
		htmlEnc, err := encryptString(s, e.HTML)
		if err != nil {
			return err
		}
		filesJSON := ""
		if len(e.Files) > 0 {
			b, err := json.Marshal(e.Files)
			if err != nil {
				return err
			}
			filesJSON = string(b)
		}
		filesEnc, err := encryptString(s, filesJSON)
		if err != nil {
			return err
		}
		pinned := 0
		if e.Pinned {
			pinned = 1
		}
		if _, err := tx.Exec(`INSERT INTO clipboard_entries
			(id, kind, pinned, use_count, at, size_bytes, fingerprint, content_hash,
			 text_enc, html_enc, files_enc, image_file, image_w, image_h, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET
				kind=excluded.kind, pinned=excluded.pinned, use_count=excluded.use_count,
				at=excluded.at, size_bytes=excluded.size_bytes, fingerprint=excluded.fingerprint,
				content_hash=excluded.content_hash, text_enc=excluded.text_enc,
				html_enc=excluded.html_enc, files_enc=excluded.files_enc,
				image_file=excluded.image_file, image_w=excluded.image_w,
				image_h=excluded.image_h, updated_at=excluded.updated_at`,
			e.ID, string(e.Kind), pinned, e.UseCount, e.At.UnixNano(),
			len(e.Text)+len(e.HTML), e.Fingerprint, hash,
			textEnc, htmlEnc, filesEnc, e.ImageFile, e.ImageW, e.ImageH, now,
		); err != nil {
			return err
		}
	}
	for id := range existing {
		if !newIDs[id] {
			if _, err := tx.Exec(`DELETE FROM clipboard_entries WHERE id=?`, id); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func loadSQLite(cfg core.ConfigWithLegacy, s *storage.Store) Payload {
	prefs, legacy, paused := loadConfigPayload(cfg)
	p := Payload{Prefs: prefs, History: legacy, Paused: paused}
	if h, err := loadHistorySQLite(s); err == nil {
		if len(h.Entries) > 0 || !dataFilesExist(s.DataDir()) {
			p.History = h
		}
	} else {
		core.Warn("读取 SQLite 剪贴板历史失败: %v", err)
	}
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	return p
}

func saveSQLite(cfg *core.ConfigWithLegacy, p Payload, s *storage.Store) error {
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	trimHistory(s.DataDir(), &p.History)
	if err := writePrefs(cfg, p.Prefs, p.Paused); err != nil {
		return err
	}
	if err := saveHistorySQLite(s, &p.History); err != nil {
		return err
	}
	s.BumpRevision()
	return nil
}

func updatePrefsSQLite(cfg *core.ConfigWithLegacy, fn func(*domain.Prefs), s *storage.Store) error {
	prefs, _, paused := loadConfigPayload(*cfg)
	prefs = prefs.Normalize()
	fn(&prefs)
	prefs = prefs.Normalize()
	if err := writePrefs(cfg, prefs, paused); err != nil {
		return err
	}
	s.BumpRevision()
	return nil
}

func clearHistorySQLite(cfg *core.ConfigWithLegacy, s *storage.Store) error {
	prefs, _, paused := loadConfigPayload(*cfg)
	if err := writePrefs(cfg, prefs.Normalize(), paused); err != nil {
		return err
	}
	if err := ensureClipboardSchema(s); err != nil {
		return err
	}
	if _, err := s.DB().Exec(`DELETE FROM clipboard_entries`); err != nil {
		return err
	}
	pruneOrphanImages(s.DataDir(), &domain.History{})
	s.BumpRevision()
	return nil
}

func migrateSQLite(cfg *core.ConfigWithLegacy, dataDir string, s *storage.Store) bool {
	if dataDir == "" {
		return false
	}
	if err := ensureClipboardSchema(s); err != nil {
		return false
	}
	var count int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM clipboard_entries`).Scan(&count); err != nil {
		return false
	}
	if count > 0 {
		return false
	}
	prefs, legacy, _ := loadConfigPayload(*cfg)
	prefs = prefs.Normalize()
	if dataFilesExist(dataDir) {
		if h, ok := loadHistory(dataDir); ok && len(h.Entries) > 0 {
			legacy = h
		}
	}
	legacy.Normalize(prefs.MaxItems)
	if len(legacy.Entries) == 0 {
		return false
	}
	trimHistory(dataDir, &legacy)
	if err := saveHistorySQLite(s, &legacy); err != nil {
		core.Warn("迁移剪贴板历史到 SQLite 失败: %v", err)
		return false
	}
	if err := stripHistoryFromConfig(cfg); err != nil {
		core.Warn("迁移后清理配置中的剪贴板历史失败: %v", err)
		return false
	}
	_ = os.Remove(HistoryPath(dataDir))
	_ = os.Remove(LogPath(dataDir))
	_ = os.Remove(filepath.Join(dataDir, StoreDirName))
	encryptLegacyImages(dataDir, s)
	return true
}

func encryptLegacyImages(dataDir string, s *storage.Store) {
	entries, err := os.ReadDir(ImageDir(dataDir))
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		path := filepath.Join(ImageDir(dataDir), ent.Name())
		data, err := os.ReadFile(path)
		if err != nil || storage.IsEncrypted(data) {
			continue
		}
		enc, err := s.Encrypt(data)
		if err != nil {
			continue
		}
		_ = writeFileAtomic(path, enc, 0o600)
	}
}

// Query 按搜索词、类型、时间范围、排序做分页查询。
// SQLite 模式下元数据过滤/排序/分页走 SQL 索引；搜索时解密候选行做全文匹配
// （内容字段加密存储，不在磁盘上保留明文全文索引）。
func Query(cfg core.ConfigWithLegacy, opts QueryOptions, dataDir ...string) (Page, error) {
	if s := storage.Default(); s != nil {
		return querySQLite(s, opts)
	}
	p := Load(cfg, dataDir...)
	return QueryPayload(p, opts), nil
}

// SQLiteActive 报告当前进程是否已启用 SQLite 统一存储。
func SQLiteActive() bool { return storage.Default() != nil }

// QueryPayload 在内存中的历史集合上执行筛选、排序与分页（无 SQLite 时的回退路径）。
func QueryPayload(p Payload, opts QueryOptions) Page {
	all := p.History.FilterWith(domain.FilterOptions{
		Query: opts.Search, Kind: opts.Kind, TimeRange: opts.TimeRange,
		Sort: opts.Sort, Now: opts.Now,
	})
	return paginate(all, opts)
}

func paginate(all []*domain.Entry, opts QueryOptions) Page {
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return Page{
		Entries: all[offset:end],
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: end < total,
	}
}

func querySQLite(s *storage.Store, opts QueryOptions) (Page, error) {
	if err := ensureClipboardSchema(s); err != nil {
		return Page{}, err
	}
	where := []string{"1=1"}
	args := []any{}
	if opts.Kind == domain.KindPinned {
		where = append(where, "pinned=1")
	} else if opts.Kind != "" {
		where = append(where, "kind=?")
		args = append(args, string(opts.Kind))
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	var start time.Time
	switch opts.TimeRange {
	case domain.TimeToday:
		y, m, d := now.Date()
		start = time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	case domain.TimeWeek:
		start = now.Add(-7 * 24 * time.Hour)
	}
	if !start.IsZero() {
		where = append(where, "at>=?")
		args = append(args, start.UnixNano())
	}
	order := "pinned DESC, at DESC"
	if opts.Sort == domain.SortFrequent {
		order = "pinned DESC, use_count DESC, at DESC"
	}
	whereSQL := strings.Join(where, " AND ")
	baseSelect := `SELECT id, kind, pinned, use_count, at, fingerprint,
		text_enc, html_enc, files_enc, image_file, image_w, image_h
		FROM clipboard_entries WHERE ` + whereSQL + ` ORDER BY ` + order
	search := strings.TrimSpace(opts.Search)
	if search == "" {
		var total int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM clipboard_entries WHERE `+whereSQL, args...).Scan(&total); err != nil {
			return Page{}, err
		}
		limit := opts.Limit
		if limit <= 0 {
			limit = 100
		}
		offset := opts.Offset
		if offset < 0 {
			offset = 0
		}
		rows, err := s.DB().Query(baseSelect+` LIMIT ? OFFSET ?`, append(args, limit, offset)...)
		if err != nil {
			return Page{}, err
		}
		defer rows.Close()
		var entries []*domain.Entry
		for rows.Next() {
			e, err := scanEntry(s, rows)
			if err != nil {
				return Page{}, err
			}
			entries = append(entries, e)
		}
		if err := rows.Err(); err != nil {
			return Page{}, err
		}
		return Page{
			Entries: entries, Total: total, Limit: limit, Offset: offset,
			HasMore: offset+len(entries) < total,
		}, nil
	}
	rows, err := s.DB().Query(baseSelect, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	var matched []*domain.Entry
	for rows.Next() {
		e, err := scanEntry(s, rows)
		if err != nil {
			return Page{}, err
		}
		if domain.MatchesQuery(e, search) {
			matched = append(matched, e)
		}
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	return paginate(matched, opts), nil
}
