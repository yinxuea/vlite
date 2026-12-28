// Package storage 是 VLite 的统一持久化层：所有配置、窗口几何与工具数据都放进
// SQLite（WAL + 事务 + 索引），值用 AES-256-GCM 加密，主密钥由 Windows DPAPI 保护。
package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yinxuea/vlite-go/internal/core"
)

const (
	DBFileName  = "vlite.db"
	ConfigKey   = "config"
	GeometryKey = "geometry"

	schemaVersion = 1
)

// ErrNotFound 表示指定设置键不存在。
var ErrNotFound = errors.New("storage: not found")

// Store 持有 SQLite 连接、加密主密钥与修订号。
type Store struct {
	db      *sql.DB
	dataDir string
	key     []byte
	rev     atomic.Uint64
	mu      sync.Mutex
}

var (
	defaultMu sync.RWMutex
	defaultS  *Store
)

// SetDefault 设置进程默认 Store（组合根与测试使用）。
func SetDefault(s *Store) {
	defaultMu.Lock()
	defaultS = s
	defaultMu.Unlock()
}

// Default 返回进程默认 Store；未打开时返回 nil。
func Default() *Store {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultS
}

// Open 打开（必要时创建）dataDir/vlite.db，并完成旧 config.json / geometry.json 的导入。
func Open(dataDir string) (*Store, error) {
	if dataDir == "" {
		return nil, errors.New("storage: empty data dir")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadOrCreateKey(dataDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, DBFileName)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// 单连接避免进程内写竞争；跨进程并发由 WAL + busy_timeout 处理。
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=FULL",
		"PRAGMA foreign_keys=ON",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA wal_autocheckpoint=1000",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	s := &Store{db: db, dataDir: dataDir, key: key}
	if err := s.initSchema(); err != nil {
		db.Close()
		return nil, err
	}
	if err := s.importLegacyFiles(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initSchema() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value BLOB NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES('schema_version', ?)
		ON CONFLICT(key) DO NOTHING`, fmt.Sprint(schemaVersion)); err != nil {
		return err
	}
	return nil
}

// importLegacyFiles 把同目录旧 JSON 配置导入 SQLite，成功后删除明文旧文件。
func (s *Store) importLegacyFiles() error {
	if _, err := s.GetSetting(ConfigKey); errors.Is(err, ErrNotFound) {
		cfgPath := filepath.Join(s.dataDir, "config.json")
		if _, statErr := os.Stat(cfgPath); statErr == nil {
			cfg := core.LoadFrom(cfgPath)
			if err := s.SaveConfig(cfg); err != nil {
				return fmt.Errorf("导入 config.json 失败: %w", err)
			}
			if err := os.Remove(cfgPath); err != nil {
				return fmt.Errorf("导入后删除 config.json 失败: %w", err)
			}
			core.Info("已把 config.json 导入加密 SQLite 数据库")
		}
	} else if err != nil {
		return err
	}
	if _, err := s.GetSetting(GeometryKey); errors.Is(err, ErrNotFound) {
		geoPath := filepath.Join(s.dataDir, "geometry.json")
		if data, err := os.ReadFile(geoPath); err == nil {
			if err := s.SetSetting(GeometryKey, data); err != nil {
				return fmt.Errorf("导入 geometry.json 失败: %w", err)
			}
			_ = os.Remove(geoPath)
			core.Info("已把 geometry.json 导入加密 SQLite 数据库")
		}
	} else if err != nil {
		return err
	}
	return nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB 返回底层连接，供同进程的工具存储模块（如剪贴板）共用同一数据库。
func (s *Store) DB() *sql.DB { return s.db }

// DataDir 返回数据目录。
func (s *Store) DataDir() string { return s.dataDir }

// Revision 返回最近一次写入的修订号，用于窗口/进程感知数据变化。
func (s *Store) Revision() uint64 { return s.rev.Load() }

// BumpRevision 手动推进修订号（工具表写入后调用）。
func (s *Store) BumpRevision() { s.rev.Add(1) }

// Encrypt 使用主密钥加密数据。
func (s *Store) Encrypt(plain []byte) ([]byte, error) { return encryptData(s.key, plain) }

// Decrypt 使用主密钥解密数据。
func (s *Store) Decrypt(ciphertext []byte) ([]byte, error) { return decryptData(s.key, ciphertext) }

// GetSetting 读取并解密一个设置值；不存在返回 ErrNotFound。
func (s *Store) GetSetting(key string) ([]byte, error) {
	var blob []byte
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Decrypt(blob)
}

// SetSetting 加密并写入一个设置值（单语句事务）。
func (s *Store) SetSetting(key string, value []byte) error {
	blob, err := s.Encrypt(value)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, blob, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	s.rev.Add(1)
	return nil
}

// DeleteSetting 删除一个设置值。
func (s *Store) DeleteSetting(key string) error {
	if _, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key); err != nil {
		return err
	}
	s.rev.Add(1)
	return nil
}

// LoadConfig 从加密设置表读取完整配置；不存在时返回默认配置。
func (s *Store) LoadConfig() (core.ConfigWithLegacy, error) {
	data, err := s.GetSetting(ConfigKey)
	if errors.Is(err, ErrNotFound) {
		return core.DefaultConfig(), nil
	}
	if err != nil {
		return core.DefaultConfig(), err
	}
	cfg, err := core.Parse(string(data))
	if err != nil {
		return core.DefaultConfig(), fmt.Errorf("解析 SQLite 配置失败: %w", err)
	}
	return cfg, nil
}

// SaveConfig 把完整配置序列化后加密写入 settings 表。
func (s *Store) SaveConfig(cfg core.ConfigWithLegacy) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if len(data) > core.MaxConfigBytes {
		return fmt.Errorf("config 超过 %d MB 上限", core.MaxConfigBytes>>20)
	}
	return s.SetSetting(ConfigKey, data)
}
