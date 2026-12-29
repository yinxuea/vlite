// Package core 的 config 子实现对应 Rust 的 crates/vlite-core/src/config.rs。
// 关键点：serde(default) 缺字段回退、#[serde(flatten)] legacy 捕获、
// sanitize_shortcuts / drop_corrupted_recents、原子写、确定性 JSON 键序。
package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
)

// MaxConfigBytes 是 config.json 的硬上限。设置类数据应远小于该值；
// 剪贴板历史等大体积状态由各自工具的数据文件保存，不进入这里。
const MaxConfigBytes = 20 << 20

// ThemeKind 对应 Rust ThemeKind（serde rename_all lowercase）。
type ThemeKind string

const (
	ThemeLight ThemeKind = "light"
	ThemeDark  ThemeKind = "dark"
)

// Config 只存宿主级字段，工具私有状态进 ToolData。字段顺序与 Rust struct 声明一致，
// 保证 encoding/json 的输出顺序与 serde_json 对齐（字节级往返的必要条件）。
type Config struct {
	RecentFiles         []string                   `json:"recent_files"`
	RecentLimit         int                        `json:"recent_limit"`
	CheckAssociations   bool                       `json:"check_associations"`
	AggressiveDefault   bool                       `json:"aggressive_default"`
	CheckUpdates        bool                       `json:"check_updates"`
	CloseToTray         bool                       `json:"close_to_tray"`
	AssociationsClaimed bool                       `json:"associations_claimed"`
	WindowPos           *[2]float64                `json:"window_pos"`
	LastPage            string                     `json:"last_page"`
	ShortcutOverrides   map[string]string          `json:"shortcut_overrides"`
	AssocBackup         map[string]string          `json:"assoc_backup"`
	Theme               ThemeKind                  `json:"theme"`
	ToolData            map[string]json.RawMessage `json:"tool_data"`
}

// legacy 是 #[serde(flatten)] 捕获的未知顶层字段，不直接进 JSON 结构定义，
// 由 MarshalJSON/UnmarshalJSON 手工拼接到顶层，且键按字典序（对齐 BTreeMap）。
type ConfigWithLegacy struct {
	Config
	Legacy map[string]json.RawMessage `json:"-"`
}

// DefaultConfig 对应 Rust Config::default 的缺省值。
func DefaultConfig() ConfigWithLegacy {
	return ConfigWithLegacy{
		Config: Config{
			RecentFiles:         []string{},
			RecentLimit:         20,
			CheckAssociations:   true,
			AggressiveDefault:   true,
			CheckUpdates:        true,
			CloseToTray:         true,
			AssociationsClaimed: false,
			WindowPos:           nil,
			LastPage:            "dashboard",
			ShortcutOverrides:   map[string]string{},
			AssocBackup:         map[string]string{},
			Theme:               ThemeDark,
			ToolData:            map[string]json.RawMessage{},
		},
		Legacy: map[string]json.RawMessage{},
	}
}

// knownKeys 是 Config 的 JSON 键集合。UnmarshalJSON 用它把未知键分离进 Legacy。
var knownKeys = map[string]bool{
	"recent_files": true, "recent_limit": true, "check_associations": true,
	"aggressive_default": true, "check_updates": true, "close_to_tray": true, "associations_claimed": true, "window_pos": true,
	"last_page": true, "shortcut_overrides": true, "assoc_backup": true,
	"theme": true, "tool_data": true,
}

// UnmarshalJSON 实现 serde(default) + flatten：先套默认值，再用输入覆盖已知键，
// 未知键进 Legacy。这样缺字段回退、空对象都对齐 Rust。
func (c *ConfigWithLegacy) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	base := DefaultConfig()
	*c = base

	// 用别名避免递归调用本方法。关键：从默认值出发反序列化，
	// 才能对齐 serde(default)——缺字段保留默认，而不是被零值覆盖。
	type plain Config
	p := plain(base.Config)
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	c.Config = Config(p)

	// 已知的 map 字段若 JSON 里是 null，Go 会得到 nil；Rust serde 对 null 用 default。
	// 这里显式归零成空 map/slice，对齐 serde(default)。
	if c.RecentFiles == nil {
		c.RecentFiles = []string{}
	}
	if c.ShortcutOverrides == nil {
		c.ShortcutOverrides = map[string]string{}
	}
	if c.AssocBackup == nil {
		c.AssocBackup = map[string]string{}
	}
	if c.ToolData == nil {
		c.ToolData = map[string]json.RawMessage{}
	}

	c.Legacy = map[string]json.RawMessage{}
	for k, v := range raw {
		if !knownKeys[k] {
			c.Legacy[k] = v
		}
	}
	return nil
}

// MarshalJSON 把 Config 字段按声明顺序写出，再按字典序追加 Legacy 键（对齐 BTreeMap flatten）。
// 用 json.Encoder 的 SetEscapeHTML(false) 对齐 serde_json 默认不转义 <>&。
func (c ConfigWithLegacy) MarshalJSON() ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)

	buf.WriteString("{\n")
	writeField(&buf, enc, "recent_files", c.RecentFiles, true)
	writeField(&buf, enc, "recent_limit", c.RecentLimit, true)
	writeField(&buf, enc, "check_associations", c.CheckAssociations, true)
	writeField(&buf, enc, "aggressive_default", c.AggressiveDefault, true)
	writeField(&buf, enc, "check_updates", c.CheckUpdates, true)
	writeField(&buf, enc, "close_to_tray", c.CloseToTray, true)
	writeField(&buf, enc, "associations_claimed", c.AssociationsClaimed, true)
	writeField(&buf, enc, "window_pos", c.WindowPos, true)
	writeField(&buf, enc, "last_page", c.LastPage, true)
	writeField(&buf, enc, "shortcut_overrides", c.ShortcutOverrides, true)
	writeField(&buf, enc, "assoc_backup", c.AssocBackup, true)
	writeField(&buf, enc, "theme", c.Theme, true)
	writeField(&buf, enc, "tool_data", c.ToolData, true)

	// Legacy 键按字典序，对齐 BTreeMap。
	keys := make([]string, 0, len(c.Legacy))
	for k := range c.Legacy {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		writeField(&buf, enc, k, json.RawMessage(c.Legacy[k]), true)
	}

	// 去掉最后一个字段后的逗号（用回退方式重建）。
	s := buf.String()
	s = strings.TrimSuffix(s, ",\n") + "\n}"
	return []byte(s), nil
}

// writeField 写一个 JSON 字段行，形如 `  "key": value,\n`。
// 用 encoder 编码 value（带尾随 \n），去掉 \n 后拼进去。
func writeField(buf *strings.Builder, enc *json.Encoder, key string, value any, comma bool) {
	var vbuf strings.Builder
	// 用同一个转义设置：编码器不带缩进，值可能是对象（多行来自 RawMessage 原样）。
	venc := json.NewEncoder(&vbuf)
	venc.SetEscapeHTML(false)
	_ = venc.Encode(value)
	val := strings.TrimSuffix(vbuf.String(), "\n")
	val = reindent(val, "  ", "    ")
	buf.WriteString("  ")
	buf.WriteString(strconv.Quote(key))
	buf.WriteString(": ")
	buf.WriteString(val)
	if comma {
		buf.WriteString(",\n")
	}
}

// reindent 给多行 JSON 值加缩进：第一行不加（由调用方写），后续行加 childIndent。
func reindent(s, firstIndent, childIndent string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = childIndent + lines[i]
	}
	return strings.Join(lines, "\n")
}

var saveSeq atomic.Uint64

// Parse 解析配置文本，等价于 Rust Config::parse：sanitize + drop corrupted recents。
func Parse(text string) (ConfigWithLegacy, error) {
	var c ConfigWithLegacy
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		return DefaultConfig(), err
	}
	c.dropCorruptedRecents()
	c.sanitizeShortcuts()
	return c, nil
}

// dropCorruptedRecents 清掉含 U+FFFD 替换符的历史乱码路径。
func (c *ConfigWithLegacy) dropCorruptedRecents() {
	kept := c.RecentFiles[:0]
	for _, p := range c.RecentFiles {
		if strings.ContainsRune(p, unicode.ReplacementChar) {
			continue
		}
		kept = append(kept, p)
	}
	c.RecentFiles = kept
}

// sanitizeShortcuts 丢掉不合法的键位覆盖：必须含 '.'、scope/action/keys 非空、无空白、全小写。
func (c *ConfigWithLegacy) sanitizeShortcuts() {
	for key, keys := range c.ShortcutOverrides {
		scope, action, found := strings.Cut(key, ".")
		if !found || scope == "" || action == "" || keys == "" {
			delete(c.ShortcutOverrides, key)
			continue
		}
		bad := false
		for _, r := range keys {
			if unicode.IsSpace(r) {
				bad = true
				break
			}
		}
		if bad || keys != strings.ToLower(keys) {
			delete(c.ShortcutOverrides, key)
		}
	}
}

// overrideKey 生成 "<scope>.<action>" 配置键。
func overrideKey(scope, action string) string { return scope + "." + action }

// OverrideFor 读某个作用域某动作的键位覆盖，nil 表示用默认键位。
func (c *ConfigWithLegacy) OverrideFor(scope, action string) (string, bool) {
	v, ok := c.ShortcutOverrides[overrideKey(scope, action)]
	return v, ok
}

// SetOverride 记一条覆盖。
func (c *ConfigWithLegacy) SetOverride(scope, action, keys string) {
	c.ShortcutOverrides[overrideKey(scope, action)] = keys
}

// ClearOverride 删一条覆盖，返回是否真的删掉了。
func (c *ConfigWithLegacy) ClearOverride(scope, action string) bool {
	key := overrideKey(scope, action)
	if _, ok := c.ShortcutOverrides[key]; ok {
		delete(c.ShortcutOverrides, key)
		return true
	}
	return false
}

// ClearScopeOverrides 按 "<scope>." 前缀整组删除（不能用 contains，host 不能删 hostile）。
func (c *ConfigWithLegacy) ClearScopeOverrides(scope string) int {
	prefix := scope + "."
	before := len(c.ShortcutOverrides)
	for k := range c.ShortcutOverrides {
		if strings.HasPrefix(k, prefix) {
			delete(c.ShortcutOverrides, k)
		}
	}
	return before - len(c.ShortcutOverrides)
}

// HasScopeOverrides 判断某作用域是否有覆盖。
func (c *ConfigWithLegacy) HasScopeOverrides(scope string) bool {
	prefix := scope + "."
	for k := range c.ShortcutOverrides {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// AddRecent 去重、置顶、按上限截断；相对路径绝对化。
func (c *ConfigWithLegacy) AddRecent(file string) {
	file = absolutize(file)
	kept := c.RecentFiles[:0]
	for _, p := range c.RecentFiles {
		if p != file {
			kept = append(kept, p)
		}
	}
	kept = append([]string{file}, kept...)
	c.RecentFiles = kept
	if len(c.RecentFiles) > c.RecentLimit {
		c.RecentFiles = c.RecentFiles[:c.RecentLimit]
	}
}

// absolutize 相对路径转绝对路径，失败退回原路径。
func absolutize(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Join(cwd, path)
	}
	return path
}

// TakeLegacy 取走一个旧版顶层字段（迁移用），取走后不再残留。
func (c *ConfigWithLegacy) TakeLegacy(key string) (json.RawMessage, bool) {
	v, ok := c.Legacy[key]
	if ok {
		delete(c.Legacy, key)
	}
	return v, ok
}

// SaveTo 原子写：临时文件 + fsync + rename，等价于 Rust Config::save_to。
func (c ConfigWithLegacy) SaveTo(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > MaxConfigBytes {
		return fmt.Errorf("config.json 超过 %d MB 上限", MaxConfigBytes>>20)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	seq := saveSeq.Add(1)
	tmp := fmt.Sprintf("%s.json.%d.%d.tmp", strings.TrimSuffix(path, filepath.Ext(path)), os.Getpid(), seq)
	f, err := os.Create(tmp)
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
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadFrom 从路径读取，文件不存在回默认值，解析失败回默认值。
func LoadFrom(path string) ConfigWithLegacy {
	text, err := os.ReadFile(path)
	if err != nil {
		return DefaultConfig()
	}
	c, err := Parse(string(text))
	if err != nil {
		return DefaultConfig()
	}
	return c
}

// ErrBadConfig 供错误分类测试使用。
var ErrBadConfig = errors.New("bad config")
