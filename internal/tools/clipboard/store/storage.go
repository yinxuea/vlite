// Package store 是剪贴板工具的持久化层：
//   - 轻量偏好 / 暂停状态留在 core.ConfigWithLegacy.ToolData["clipboard"]（config.json）
//   - 体积大、更新频繁的历史记录放到数据目录的 data/clipboard.json（快照）
//     与 data/clipboard.jsonl（增量日志）；首次运行自动从旧 config.json 迁移
//   - 图片内容仍单独存数据目录下的 clipboard-images/*.png
//
// 剪贴板数据（历史快照 + 日志 + 图片）总预算硬限制 20MB；超出时优先淘汰
// 最旧的未固定条目，并清理其图片缓存。
package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/storage"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

const (
	DataKey      = "clipboard"
	ImageDirName = "clipboard-images"

	StoreDirName    = "data"
	HistoryFileName = "clipboard.json"
	LogFileName     = "clipboard.jsonl"

	storeSchemaVersion = 1
	// MaxDataBytes 是剪贴板历史（快照 + 增量日志）与图片缓存的总预算上限。
	MaxDataBytes = 20 << 20
	// 日志超过该大小或累计操作较多时压缩成快照，保证启动读取与磁盘占用可控。
	logCompactBytes = 1 << 20
	logCompactOps   = 500
)

// Payload 是剪贴板工具的完整状态。
// Paused 由后台常驻监听与打开的窗口共享，保证「暂停捕获」在关窗后依然生效。
type Payload struct {
	Prefs   domain.Prefs   `json:"prefs"`
	History domain.History `json:"history"`
	Paused  bool           `json:"paused,omitempty"`
}

type configPayload struct {
	Prefs   json.RawMessage `json:"prefs"`
	History domain.History  `json:"history"`
	Paused  bool            `json:"paused"`
}

type prefsWire struct {
	Prefs  domain.Prefs `json:"prefs"`
	Paused bool         `json:"paused,omitempty"`
}

type snapshotFile struct {
	SchemaVersion int            `json:"schema_version"`
	History       domain.History `json:"history"`
}

type logRecord struct {
	Op    string        `json:"op"`
	Entry *domain.Entry `json:"entry,omitempty"`
	ID    string        `json:"id,omitempty"`
}

var (
	// defaultDataDir 由宿主启动时设置；为空时退回旧行为（历史存 config.json），
	// 方便纯单元测试与旧配置兼容。
	defaultDataDir atomic.Value // string

	revision atomic.Uint64
)

// SetDataDir 设置默认数据目录（统一为 %LOCALAPPDATA%\VLite，可用 VLITE_DATA_DIR 覆盖）。
func SetDataDir(dir string) { defaultDataDir.Store(dir) }

func dataDirOf(dirs []string) string {
	for _, d := range dirs {
		if d != "" {
			return d
		}
	}
	if v, ok := defaultDataDir.Load().(string); ok {
		return v
	}
	return ""
}

// HistoryPath 返回剪贴板历史快照路径（data/clipboard.json）。
func HistoryPath(dataDir string) string {
	return filepath.Join(dataDir, StoreDirName, HistoryFileName)
}

// LogPath 返回剪贴板增量日志路径（data/clipboard.jsonl）。
func LogPath(dataDir string) string {
	return filepath.Join(dataDir, StoreDirName, LogFileName)
}

func loadConfigPayload(cfg core.ConfigWithLegacy) (prefs domain.Prefs, history domain.History, paused bool) {
	prefs = domain.DefaultPrefs()
	raw := cfg.ToolData[DataKey]
	if len(raw) == 0 {
		return prefs, history, false
	}
	var file configPayload
	if err := json.Unmarshal(raw, &file); err != nil {
		core.Warn("读取剪贴板历史失败，使用空历史: %v", err)
		return prefs, history, false
	}
	return domain.DecodePrefs(file.Prefs), file.History, file.Paused
}

// LoadPrefs 只读取配置里的剪贴板偏好与暂停状态，不加载历史数据；
// 设置页和热键同步应使用它，避免每次打开设置都读几 MB 历史。
func LoadPrefs(cfg core.ConfigWithLegacy) domain.Prefs {
	prefs, _, _ := loadConfigPayload(cfg)
	return prefs.Normalize()
}

// Load 从配置 + 独立数据目录还原偏好与历史，并清洗排序、按容量裁剪。
// 数据目录没有历史文件时回退读取旧 config.json 里的历史（首次迁移兜底）。
func Load(cfg core.ConfigWithLegacy, dataDir ...string) Payload {
	if s := storage.Default(); s != nil {
		return loadSQLite(cfg, s)
	}
	prefs, legacyHistory, paused := loadConfigPayload(cfg)
	p := Payload{Prefs: prefs, History: legacyHistory, Paused: paused}
	dir := dataDirOf(dataDir)
	if dir != "" {
		if h, ok := loadHistory(dir); ok {
			p.History = h
		}
	}
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	return p
}

// Save 把偏好与历史落盘。提供数据目录时：
//   - 偏好 / 暂停状态写回 config.json 的 tool_data["clipboard"]（小数据）
//   - 历史以快照 + 增量日志写入 data/clipboard.json / clipboard.jsonl
//   - 写入前执行 20MB 总预算裁剪
//
// 未提供数据目录时保持旧行为（全部写入 config.json），供旧测试与兼容路径使用。
func Save(cfg *core.ConfigWithLegacy, p Payload, dataDir ...string) error {
	if s := storage.Default(); s != nil {
		return saveSQLite(cfg, p, s)
	}
	p.Prefs = p.Prefs.Normalize()
	p.History.Normalize(p.Prefs.MaxItems)
	if cfg.ToolData == nil {
		cfg.ToolData = map[string]json.RawMessage{}
	}
	dir := dataDirOf(dataDir)
	if dir == "" {
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		cfg.ToolData[DataKey] = b
		revision.Add(1)
		return nil
	}
	trimHistory(dir, &p.History)
	if err := writePrefs(cfg, p.Prefs, p.Paused); err != nil {
		return err
	}
	if err := saveHistory(dir, &p.History); err != nil {
		return err
	}
	revision.Add(1)
	return nil
}

// UpdatePrefs 只更新偏好，不读取/重写历史；供设置页开关与热键设置使用。
func UpdatePrefs(cfg *core.ConfigWithLegacy, fn func(*domain.Prefs)) error {
	if s := storage.Default(); s != nil {
		return updatePrefsSQLite(cfg, fn, s)
	}
	dir := dataDirOf(nil)
	if dir == "" || !dataFilesExist(dir) {
		// 没有独立数据文件时（旧配置尚未迁移）走完整 Load/Save，
		// 避免只写 prefs 把 config.json 里尚未迁移的历史丢掉。
		p := Load(*cfg)
		fn(&p.Prefs)
		return Save(cfg, p)
	}
	prefs, _, paused := loadConfigPayload(*cfg)
	prefs = prefs.Normalize()
	fn(&prefs)
	prefs = prefs.Normalize()
	if err := writePrefs(cfg, prefs, paused); err != nil {
		return err
	}
	revision.Add(1)
	return nil
}

// ClearHistory 清空全部历史（含固定项），但不动偏好与系统剪贴板。
func ClearHistory(cfg *core.ConfigWithLegacy, dataDir ...string) error {
	if s := storage.Default(); s != nil {
		return clearHistorySQLite(cfg, s)
	}
	prefs, _, paused := loadConfigPayload(*cfg)
	p := Payload{Prefs: prefs.Normalize(), Paused: paused}
	return Save(cfg, p, dataDir...)
}

func writePrefs(cfg *core.ConfigWithLegacy, prefs domain.Prefs, paused bool) error {
	if cfg.ToolData == nil {
		cfg.ToolData = map[string]json.RawMessage{}
	}
	b, err := json.Marshal(prefsWire{Prefs: prefs, Paused: paused})
	if err != nil {
		return err
	}
	cfg.ToolData[DataKey] = b
	return nil
}

// Migrate 把旧 config.json 中的剪贴板历史一次性迁到独立数据目录，
// 并从 config.json 的 tool_data["clipboard"] 中移除 history 字段。
// 返回 true 表示发生了迁移，调用方应随后保存配置。
func Migrate(cfg *core.ConfigWithLegacy, dataDir string) bool {
	if s := storage.Default(); s != nil {
		return migrateSQLite(cfg, dataDir, s)
	}
	if dataDir == "" || dataFilesExist(dataDir) {
		return false
	}
	prefs, legacy, _ := loadConfigPayload(*cfg)
	legacy.Normalize(prefs.Normalize().MaxItems)
	if len(legacy.Entries) == 0 {
		return false
	}
	trimHistory(dataDir, &legacy)
	if err := saveHistory(dataDir, &legacy); err != nil {
		core.Warn("迁移剪贴板历史失败，保留旧 config.json 数据: %v", err)
		return false
	}
	if err := stripHistoryFromConfig(cfg); err != nil {
		core.Warn("迁移后清理 config.json 历史字段失败: %v", err)
		return false
	}
	revision.Add(1)
	return true
}

func stripHistoryFromConfig(cfg *core.ConfigWithLegacy) error {
	raw := cfg.ToolData[DataKey]
	if len(raw) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	delete(fields, "history")
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	cfg.ToolData[DataKey] = b
	return nil
}

func dataFilesExist(dataDir string) bool {
	return fileExists(HistoryPath(dataDir)) || fileExists(LogPath(dataDir))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// loadHistory 读取快照并重放增量日志；没有任何历史文件时返回 ok=false。
func loadHistory(dataDir string) (domain.History, bool) {
	has := false
	var h domain.History
	if data, err := os.ReadFile(HistoryPath(dataDir)); err == nil {
		has = true
		var snap snapshotFile
		if err := json.Unmarshal(data, &snap); err != nil {
			core.Warn("读取剪贴板快照失败，尝试从日志恢复: %v", err)
		} else {
			h = snap.History
		}
	}
	if f, err := os.Open(LogPath(dataDir)); err == nil {
		has = true
		defer f.Close()
		r := bufio.NewReaderSize(f, 1<<20)
		warned := false
		for {
			line, readErr := r.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				var rec logRecord
				if err := json.Unmarshal(bytes.TrimSpace(line), &rec); err != nil {
					if !warned {
						core.Warn("跳过损坏的剪贴板日志行: %v", err)
						warned = true
					}
				} else {
					applyLogRecord(&h, rec)
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					core.Warn("读取剪贴板日志中断: %v", readErr)
				}
				break
			}
		}
	}
	if !has {
		return domain.History{}, false
	}
	h.Normalize(0)
	return h, true
}

func applyLogRecord(h *domain.History, rec logRecord) {
	switch rec.Op {
	case "upsert":
		if rec.Entry == nil {
			return
		}
		if rec.Entry.ID == "" {
			return
		}
		for i, e := range h.Entries {
			if e != nil && e.ID == rec.Entry.ID {
				h.Entries[i] = rec.Entry
				return
			}
		}
		h.Entries = append(h.Entries, rec.Entry)
	case "delete":
		if rec.ID == "" {
			return
		}
		for i, e := range h.Entries {
			if e != nil && e.ID == rec.ID {
				h.Entries = append(h.Entries[:i], h.Entries[i+1:]...)
				return
			}
		}
	}
}

type historyState struct {
	mu          sync.Mutex
	entries     map[string]string
	logSize     int64
	logOps      int
	hasSnapshot bool
}

var historyStates sync.Map // map[string]*historyState

func stateFor(dataDir string) *historyState {
	if v, ok := historyStates.Load(dataDir); ok {
		return v.(*historyState)
	}
	st := &historyState{}
	actual, _ := historyStates.LoadOrStore(dataDir, st)
	return actual.(*historyState)
}

func (st *historyState) ensureLoaded(dataDir string) {
	if st.entries != nil {
		return
	}
	st.entries = map[string]string{}
	if h, ok := loadHistory(dataDir); ok {
		for _, e := range h.Entries {
			if e == nil {
				continue
			}
			if b, err := json.Marshal(e); err == nil {
				st.entries[e.ID] = string(b)
			}
		}
	}
	if fi, err := os.Stat(HistoryPath(dataDir)); err == nil {
		st.hasSnapshot = true
		_ = fi
	}
	if fi, err := os.Stat(LogPath(dataDir)); err == nil {
		st.logSize = fi.Size()
		// 近似统计日志条数；压缩阈值主要看字节数，条数用于短日志频繁更新。
		if data, err := os.ReadFile(LogPath(dataDir)); err == nil {
			st.logOps = bytes.Count(data, []byte("\n"))
		}
	}
}

func saveHistory(dataDir string, h *domain.History) error {
	st := stateFor(dataDir)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.ensureLoaded(dataDir)

	newEntries := make(map[string]string, len(h.Entries))
	var ops []logRecord
	for _, e := range h.Entries {
		if e == nil {
			continue
		}
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		s := string(b)
		newEntries[e.ID] = s
		if old, ok := st.entries[e.ID]; !ok || old != s {
			ops = append(ops, logRecord{Op: "upsert", Entry: e})
		}
	}
	for id := range st.entries {
		if _, ok := newEntries[id]; !ok {
			ops = append(ops, logRecord{Op: "delete", ID: id})
		}
	}
	var buf bytes.Buffer
	for _, rec := range ops {
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	compact := !st.hasSnapshot ||
		st.logSize+int64(buf.Len()) > logCompactBytes ||
		st.logOps+len(ops) > logCompactOps
	if compact {
		snap := snapshotFile{SchemaVersion: storeSchemaVersion, History: *h}
		b, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		if err := writeFileAtomic(HistoryPath(dataDir), b, 0o600); err != nil {
			return err
		}
		_ = os.Remove(LogPath(dataDir))
		st.logSize = 0
		st.logOps = 0
		st.hasSnapshot = true
	} else if buf.Len() > 0 {
		if err := appendFile(LogPath(dataDir), buf.Bytes()); err != nil {
			return err
		}
		st.logSize += int64(buf.Len())
		st.logOps += len(ops)
	}
	st.entries = newEntries
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil && !errors.Is(err, os.ErrPermission) {
		// Windows 上 Chmod 对普通文件可能无效，不阻塞保存。
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func appendFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// trimHistory 按总预算（历史 JSON + 图片缓存）淘汰最旧条目。
// History 已按「固定优先、时间倒序」排序，因此尾部始终是最旧的可淘汰项。
func trimHistory(dataDir string, h *domain.History) bool {
	if h == nil || len(h.Entries) == 0 {
		pruneOrphanImages(dataDir, h)
		return false
	}
	pruneOrphanImages(dataDir, h)
	total := imageDirSize(dataDir)
	sizes := make(map[string]int64, len(h.Entries))
	for _, e := range h.Entries {
		if e == nil {
			continue
		}
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		sizes[e.ID] = int64(len(b))
		total += int64(len(b))
	}
	trimmed := false
	for total > MaxDataBytes && len(h.Entries) > 0 {
		last := len(h.Entries) - 1
		e := h.Entries[last]
		h.Entries = h.Entries[:last]
		total -= sizes[e.ID]
		if e != nil && e.ImageFile != "" {
			path := ImagePath(dataDir, e.ImageFile)
			if fi, err := os.Stat(path); err == nil {
				total -= fi.Size()
			}
			RemoveImage(dataDir, e.ImageFile)
		}
		trimmed = true
	}
	if trimmed {
		pruneOrphanImages(dataDir, h)
	}
	return trimmed
}

func imageDirSize(dataDir string) int64 {
	entries, err := os.ReadDir(ImageDir(dataDir))
	if err != nil {
		return 0
	}
	var total int64
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if info, err := ent.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

// PruneImages 删除历史不再引用的 PNG 缓存文件。
func PruneImages(dataDir string, h domain.History) {
	pruneOrphanImages(dataDir, &h)
}

func pruneOrphanImages(dataDir string, h *domain.History) {
	keep := map[string]bool{}
	if h != nil {
		for _, e := range h.Entries {
			if e != nil && e.ImageFile != "" {
				keep[e.ImageFile] = true
			}
		}
	}
	entries, err := os.ReadDir(ImageDir(dataDir))
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() && !keep[ent.Name()] {
			RemoveImage(dataDir, ent.Name())
		}
	}
}

// ImageDir 返回图片缓存目录。
func ImageDir(dataDir string) string {
	return filepath.Join(dataDir, ImageDirName)
}

// ImagePath 用固定目录 + 白名单文件名拼接路径，拒绝路径穿越。
func ImagePath(dataDir, file string) string {
	if file == "" {
		return ""
	}
	base := filepath.Base(strings.ReplaceAll(file, "\\", "/"))
	if base != file || base == "." || base == ".." || !strings.HasSuffix(base, ".png") {
		return ""
	}
	return filepath.Join(ImageDir(dataDir), base)
}

var imageSeq atomic.Uint64

// Revision 返回最近一次配置写入的版本号；已打开的窗口据此感知设置页改动。
func Revision() uint64 {
	if s := storage.Default(); s != nil {
		return s.Revision()
	}
	return revision.Load()
}

// SaveImage 校验 PNG 与尺寸，写入图片目录并返回可用的相对文件名与像素尺寸。
func SaveImage(dataDir string, png []byte) (string, int, int, error) {
	if len(png) == 0 {
		return "", 0, 0, errors.New("empty image")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil {
		return "", 0, 0, err
	}
	dir := ImageDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, 0, err
	}
	sum := sha256.Sum256(png)
	name := time.Now().UTC().Format("20060102-150405") + "-" +
		hex.EncodeToString(sum[:6]) + "-" +
		hex.EncodeToString([]byte{byte(imageSeq.Add(1))}) + ".png"
	out := png
	if s := storage.Default(); s != nil {
		enc, err := s.Encrypt(png)
		if err != nil {
			return "", 0, 0, err
		}
		out = enc
	}
	if err := os.WriteFile(filepath.Join(dir, name), out, 0o600); err != nil {
		return "", 0, 0, err
	}
	return name, cfg.Width, cfg.Height, nil
}

// ReadImage 读取图片缓存；SQLite 模式下图片是加密存储的，这里自动解密。
func ReadImage(dataDir, file string) ([]byte, error) {
	path := ImagePath(dataDir, file)
	if path == "" {
		return nil, errors.New("invalid image name")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if s := storage.Default(); s != nil && storage.IsEncrypted(data) {
		return s.Decrypt(data)
	}
	return data, nil
}

// RemoveImage 删除不再被引用的图片缓存文件（失败不影响历史操作）。
func RemoveImage(dataDir, file string) {
	path := ImagePath(dataDir, file)
	if path == "" {
		return
	}
	_ = os.Remove(path)
}
