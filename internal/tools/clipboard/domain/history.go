// Package domain 是剪贴板工具的纯领域层：历史模型、去重、筛选与格式化，
// 不依赖 MyGo、Win32 或剪贴板 API。
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// Kind 是剪贴板条目的类型。
type Kind string

const (
	KindText  Kind = "text"
	KindLink  Kind = "link"
	KindFiles Kind = "files"
	KindImage Kind = "image"
)

// Entry 是一条剪贴板历史。图片内容以 PNG 文件形式存放在工具图片目录，
// 历史里只保存文件名，避免把二进制塞进 config.json。
type Entry struct {
	ID          string    `json:"id"`
	Kind        Kind      `json:"kind"`
	Text        string    `json:"text,omitempty"`
	HTML        string    `json:"html,omitempty"`
	Files       []string  `json:"files,omitempty"`
	ImageFile   string    `json:"image_file,omitempty"`
	ImageW      int       `json:"image_w,omitempty"`
	ImageH      int       `json:"image_h,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Pinned      bool      `json:"pinned,omitempty"`
	UseCount    int       `json:"use_count,omitempty"`
	At          time.Time `json:"at"`
}

// 伪筛选类型与时间范围/排序模式（均不写入 Entry.Kind）。
const (
	KindPinned   Kind = "pinned"
	TimeAll           = 0
	TimeToday         = 1
	TimeWeek          = 2
	SortRecent        = 0
	SortFrequent      = 1
)

// FilterOptions 是筛选与排序的完整参数；Now 由调用方注入，便于测试。
type FilterOptions struct {
	Query     string
	Kind      Kind
	TimeRange int
	Sort      int
	Now       time.Time
}

// History 是可序列化的历史集合；顺序为「固定项优先、同组按时间倒序」。
type History struct {
	Entries []*Entry `json:"entries"`
}

// Fingerprint 计算内容的去重指纹。图片用 PNG 字节，其它用类型 + 内容。
func Fingerprint(kind Kind, text string, files []string, png []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	switch kind {
	case KindImage:
		_, _ = h.Write(png)
	case KindFiles:
		for _, f := range files {
			_, _ = h.Write([]byte(strings.ToLower(filepath.Clean(f))))
			_, _ = h.Write([]byte{0})
		}
	default:
		_, _ = h.Write([]byte(text))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ClassifyText 按内容判断纯文本还是链接。
func ClassifyText(text string) Kind {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "file://") || strings.HasPrefix(s, "ftp://") {
		if !strings.ContainsAny(s, " \t\r\n") {
			return KindLink
		}
	}
	return KindText
}

// KindLabel 返回界面展示的类型名。
func KindLabel(k Kind) string {
	switch k {
	case KindLink:
		return "链接"
	case KindFiles:
		return "文件"
	case KindImage:
		return "图片"
	default:
		return "文本"
	}
}

// Normalize 清洗历史：去空指针、补 ID/时间/指纹、排序；max > 0 时按容量裁剪。
// pinned 条目不被普通容量裁剪淘汰，只有固定项本身超过容量才裁最旧的固定项。
func (h *History) Normalize(max int) {
	seen := map[string]bool{}
	out := make([]*Entry, 0, len(h.Entries))
	for _, e := range h.Entries {
		if e == nil {
			continue
		}
		if e.ID == "" {
			e.ID = NewID(e.At, e.Fingerprint)
		}
		if e.At.IsZero() {
			e.At = time.Now()
		}
		if e.Fingerprint == "" {
			e.Fingerprint = Fingerprint(e.Kind, e.Text, e.Files, nil)
		}
		if e.Kind == "" {
			e.Kind = ClassifyText(e.Text)
		}
		if e.Fingerprint != "" && seen[e.Fingerprint] {
			continue
		}
		seen[e.Fingerprint] = true
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return out[i].At.After(out[j].At)
	})
	if max > 0 && len(out) > max {
		// 两组各自保持「时间倒序」；优先从非固定尾部淘汰最旧的，
		// 非固定全删完仍超容量才淘汰最旧的固定项。
		var unpinned, pinned []*Entry
		for _, e := range out {
			if e.Pinned {
				pinned = append(pinned, e)
			} else {
				unpinned = append(unpinned, e)
			}
		}
		drop := len(out) - max
		dropUnpinned := min(drop, len(unpinned))
		dropPinned := min(drop-dropUnpinned, len(pinned))
		out = append(pinned[:len(pinned)-dropPinned], unpinned[:len(unpinned)-dropUnpinned]...)
	}
	h.Entries = out
}

// Add 插入一条新历史（或把已有相同内容提到最前），返回是否新增条目。
func (h *History) Add(e *Entry, max int) bool {
	if e == nil || (e.Text == "" && len(e.Files) == 0 && e.ImageFile == "") {
		return false
	}
	if e.ID == "" {
		e.ID = NewID(e.At, e.Fingerprint)
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.Fingerprint == "" {
		var png []byte
		if e.Kind == KindImage && e.ImageFile != "" {
			png = []byte(e.ImageFile) // 已落盘的条目用文件名参与指纹兜底
		}
		e.Fingerprint = Fingerprint(e.Kind, e.Text, e.Files, png)
	}
	for _, old := range h.Entries {
		if old != nil && old.Fingerprint == e.Fingerprint {
			old.Text, old.HTML, old.Files = e.Text, e.HTML, e.Files
			old.ImageFile, old.ImageW, old.ImageH = e.ImageFile, e.ImageW, e.ImageH
			old.At = e.At
			latest := time.Time{}
			for _, other := range h.Entries {
				if other != nil && other != old && other.At.After(latest) {
					latest = other.At
				}
			}
			if !old.At.After(latest) {
				old.At = latest.Add(time.Nanosecond)
			}
			h.Normalize(max)
			return false
		}
	}
	// Windows 时钟粒度可能让连续两次复制落在同一时间戳；保证新条目严格晚于
	// 当前最新条目，避免列表顺序被 SliceStable 保持成旧条目在前。
	latest := time.Time{}
	for _, old := range h.Entries {
		if old != nil && old.At.After(latest) {
			latest = old.At
		}
	}
	if !e.At.After(latest) {
		e.At = latest.Add(time.Nanosecond)
	}
	h.Entries = append(h.Entries, e)
	h.Normalize(max)
	return true
}

// Editable 表示条目内容是否可以在剪贴板窗口里直接编辑。
// 图片是二进制缓存，不支持文本编辑；文本、链接与文件路径列表可编辑。
func (e *Entry) Editable() bool {
	return e != nil && (e.Kind == KindText || e.Kind == KindLink || e.Kind == KindFiles)
}

// EditableText 返回进入编辑态时文本框里显示的文本。
func (e *Entry) EditableText() string {
	if e == nil {
		return ""
	}
	if e.Kind == KindFiles {
		return strings.Join(e.Files, "\n")
	}
	return e.Text
}

// EditContent 修改一条历史的内容，重新分类文本/链接、重算指纹并持久化前的
// 归一化。返回 changed 表示内容是否真的变化，ok 表示该条目是否可编辑且输入有效。
// 编辑后若与已有条目内容相同，会合并为一条并保留固定/使用次数。
func (h *History) EditContent(id, text string) (changed bool, ok bool) {
	e := h.ByID(id)
	if e == nil || !e.Editable() {
		return false, false
	}
	switch e.Kind {
	case KindText, KindLink:
		if strings.TrimSpace(text) == "" {
			return false, false
		}
		kind := ClassifyText(text)
		fp := Fingerprint(kind, text, nil, nil)
		if kind == e.Kind && text == e.Text {
			return false, true
		}
		e.Text = text
		e.Kind = kind
		e.Fingerprint = fp
		e.HTML = ""
		h.mergeDuplicate(e)
		h.Normalize(0)
		return true, true
	case KindFiles:
		var files []string
		for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				files = append(files, line)
			}
		}
		if len(files) == 0 {
			return false, false
		}
		if slices.Equal(files, e.Files) {
			return false, true
		}
		e.Files = files
		e.Text = strings.Join(files, "\n")
		e.Fingerprint = Fingerprint(KindFiles, "", files, nil)
		h.mergeDuplicate(e)
		h.Normalize(0)
		return true, true
	default:
		return false, false
	}
}

// mergeDuplicate 把与 e 指纹相同的其它条目并入 e（保留 e 的 ID/顺序语义），
// 避免编辑后出现两条内容相同的记录。
func (h *History) mergeDuplicate(e *Entry) {
	if e == nil || e.Fingerprint == "" {
		return
	}
	out := make([]*Entry, 0, len(h.Entries))
	for _, other := range h.Entries {
		if other != nil && other != e && other.Fingerprint == e.Fingerprint {
			if other.Pinned {
				e.Pinned = true
			}
			e.UseCount += other.UseCount
			if other.At.After(e.At) {
				e.At = other.At
			}
			continue
		}
		out = append(out, other)
	}
	h.Entries = out
}

// ByID 按 ID 找条目。
func (h *History) ByID(id string) *Entry {
	for _, e := range h.Entries {
		if e != nil && e.ID == id {
			return e
		}
	}
	return nil
}

// TogglePin 切换固定状态并重排，返回切换后的状态。
func (h *History) TogglePin(id string) (bool, bool) {
	e := h.ByID(id)
	if e == nil {
		return false, false
	}
	e.Pinned = !e.Pinned
	h.Normalize(0)
	return e.Pinned, true
}

// Remove 删除单条历史，返回被删条目（方便清理对应图片文件）。
func (h *History) Remove(id string) *Entry {
	for i, e := range h.Entries {
		if e != nil && e.ID == id {
			h.Entries = append(h.Entries[:i], h.Entries[i+1:]...)
			return e
		}
	}
	return nil
}

// Clear 清空全部历史，返回被移除的图片文件名（方便清理图片文件）。
func (h *History) Clear() []string {
	var imgs []string
	for _, e := range h.Entries {
		if e != nil && e.ImageFile != "" {
			imgs = append(imgs, e.ImageFile)
		}
	}
	h.Entries = nil
	return imgs
}

// Filter 返回按关键词和类型过滤后的条目（保持固定优先、时间倒序）。
func (h *History) Filter(query string, kind Kind) []*Entry {
	return h.FilterWith(FilterOptions{Query: query, Kind: kind, Now: time.Now()})
}

// FilterWith 按关键词、类型、时间范围与排序模式过滤条目。
// 固定项始终排在前面；KindPinned 为只看固定项的伪类型。
func (h *History) FilterWith(o FilterOptions) []*Entry {
	q := strings.ToLower(strings.TrimSpace(o.Query))
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	start := time.Time{}
	switch o.TimeRange {
	case TimeToday:
		y, m, d := now.Date()
		start = time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	case TimeWeek:
		start = now.Add(-7 * 24 * time.Hour)
	}
	out := make([]*Entry, 0, len(h.Entries))
	for _, e := range h.Entries {
		if e == nil {
			continue
		}
		if o.Kind == KindPinned {
			if !e.Pinned {
				continue
			}
		} else if o.Kind != "" && e.Kind != o.Kind {
			continue
		}
		if !start.IsZero() && e.At.Before(start) {
			continue
		}
		if q != "" && !matchesQuery(e, q) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if o.Sort == SortFrequent && out[i].UseCount != out[j].UseCount {
			return out[i].UseCount > out[j].UseCount
		}
		return out[i].At.After(out[j].At)
	})
	return out
}

// MarkUsed 记录一次复制使用，供「按常用排序」统计。
func (h *History) MarkUsed(id string) {
	if e := h.ByID(id); e != nil {
		e.UseCount++
	}
}

// RemoveIDs 批量删除命中 ID 的条目，返回被删条目用于撤销与图片清理。
func (h *History) RemoveIDs(ids map[string]bool) []*Entry {
	if len(ids) == 0 {
		return nil
	}
	var removed, kept []*Entry
	for _, e := range h.Entries {
		if e != nil && ids[e.ID] {
			removed = append(removed, e)
		} else if e != nil {
			kept = append(kept, e)
		}
	}
	h.Entries = kept
	return removed
}

// SetPin 批量设置固定状态，返回实际变更的条目 ID。
func (h *History) SetPin(ids map[string]bool, pin bool) []string {
	var changed []string
	for _, e := range h.Entries {
		if e != nil && ids[e.ID] && e.Pinned != pin {
			e.Pinned = pin
			changed = append(changed, e.ID)
		}
	}
	if len(changed) > 0 {
		h.Normalize(0)
	}
	return changed
}

// Restore 把撤销快照合并回历史（已存在的 ID 以快照内容为准），再按容量裁剪。
func (h *History) Restore(items []*Entry, max int) {
	byID := map[string]int{}
	for i, e := range h.Entries {
		if e != nil {
			byID[e.ID] = i
		}
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		if i, ok := byID[item.ID]; ok {
			h.Entries[i] = item
		} else {
			byID[item.ID] = len(h.Entries)
			h.Entries = append(h.Entries, item)
		}
	}
	h.Normalize(max)
}

func matchesQuery(e *Entry, q string) bool {
	if strings.Contains(strings.ToLower(e.Text), q) ||
		strings.Contains(strings.ToLower(e.HTML), q) ||
		strings.Contains(strings.ToLower(KindLabel(e.Kind)), q) {
		return true
	}
	for _, f := range e.Files {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// MatchesQuery 判断条目是否命中搜索词（大小写不敏感，搜索文本、HTML、类型与文件路径）。
func MatchesQuery(e *Entry, query string) bool {
	if e == nil {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	return matchesQuery(e, q)
}

// Preview 返回用于列表展示的单行摘要。
func (e *Entry) Preview(maxLen int) string {
	if maxLen <= 0 {
		maxLen = 120
	}
	var raw string
	switch e.Kind {
	case KindFiles:
		names := make([]string, 0, len(e.Files))
		for _, f := range e.Files {
			names = append(names, filepath.Base(f))
		}
		raw = strings.Join(names, "、")
	case KindImage:
		raw = ""
		if e.ImageW > 0 && e.ImageH > 0 {
			raw = "图片 " + itoa(e.ImageW) + "×" + itoa(e.ImageH)
		} else {
			raw = "图片"
		}
	default:
		raw = e.Text
	}
	raw = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, raw)
	raw = strings.Join(strings.Fields(raw), " ")
	if raw == "" {
		return KindLabel(e.Kind)
	}
	runes := []rune(raw)
	if len(runes) > maxLen {
		return string(runes[:maxLen]) + "…"
	}
	return raw
}

var idSeq atomic.Uint64

// NewID 生成稳定的条目 ID（时间 + 指纹 + 进程内单调序号）。
// Windows 时钟粒度可能让连续两条落在同一时间戳，单调序号保证 ID 不碰撞。
func NewID(at time.Time, fp string) string {
	sum := sha256.Sum256([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + fp + "|" + strconv.FormatUint(idSeq.Add(1), 10)))
	return hex.EncodeToString(sum[:8])
}

func itoa(v int) string {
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

// FormatBytes 把字节数格式化成可读大小。
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(int(n)) + " B"
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	val := float64(n) / float64(div)
	digits := 0
	if val < 10 {
		digits = 1
	}
	s := formatFixed(val, digits)
	units := []string{"KB", "MB", "GB", "TB"}
	return s + " " + units[exp]
}

func formatFixed(v float64, digits int) string {
	scale := 1.0
	for i := 0; i < digits; i++ {
		scale *= 10
	}
	rounded := int(v*scale + 0.5)
	intPart := rounded / int(scale)
	frac := rounded % int(scale)
	if digits == 0 {
		return itoa(intPart)
	}
	fracStr := itoa(frac)
	for len(fracStr) < digits {
		fracStr = "0" + fracStr
	}
	return itoa(intPart) + "." + fracStr
}
