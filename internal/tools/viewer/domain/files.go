// Package viewer 的图片集合与导航：从当前文件所在目录收集可打开图片，
// 自然序排列，提供上一张/下一张/首末张与循环翻页。纯逻辑，可无窗口单测。
package domain

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yinxuea/vlite-go/internal/core"
)

// ImageExts 是查看器可打开、并已声明到 mygo.json 的扩展名。
// WIC 优先直解；AVIF 在缺少 WIC AVIF 解码扩展时由纯 Go gav1d 兜底。
var ImageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff", ".ico", ".webp", ".avif"}

var imageExtSet = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range ImageExts {
		m[strings.ToLower(e)] = true
	}
	return m
}()

// IsImage 判断路径是否是支持的图片。
func IsImage(path string) bool {
	return imageExtSet[strings.ToLower(filepath.Ext(path))]
}

// Collection 是当前目录的图片集合与游标。
type Collection struct {
	Dir   string
	Files []string
	Index int
}

// NewCollection 以 path 所在目录建立集合，并把游标指向 path。
// dirEntries 是目录中的文件名（由调用方 IO 读取），path 用绝对或相对路径均可。
// 返回 (集合, path 在集合中的位置；不在为 -1)。
func NewCollection(path string, dirEntries []string) (Collection, int) {
	dir := filepath.Dir(path)
	var names []string
	for _, name := range dirEntries {
		if IsImage(name) {
			names = append(names, name)
		}
	}
	// 与 Rust 一致：自然序，大小写不敏感地在比较器里处理。
	sort.Slice(names, func(i, j int) bool { return core.NaturalCmp(names[i], names[j]) < 0 })

	files := make([]string, len(names))
	for i, n := range names {
		files[i] = filepath.Join(dir, n)
	}
	pos := -1
	base := filepath.Base(path)
	for i, f := range files {
		if filepath.Base(f) == base {
			pos = i
			break
		}
	}
	return Collection{Dir: dir, Files: files, Index: max0(pos)}, pos
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// CollectionFromPath 读取 path 所在目录，建立自然序集合。
// 读目录失败时退回仅含当前文件的集合（调用方仍可正常翻页显示）。
func CollectionFromPath(path string) Collection {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		coll, _ := NewCollection(path, nil)
		return coll
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	coll, _ := NewCollection(path, names)
	return coll
}

// Current 返回当前文件路径，集合为空返回 ""。
func (c *Collection) Current() string {
	if len(c.Files) == 0 || c.Index < 0 || c.Index >= len(c.Files) {
		return ""
	}
	return c.Files[c.Index]
}

// Move 按 delta 翻页；wrap 控制到头是否循环。返回是否真正发生了移动。
func (c *Collection) Move(delta int, wrap bool) bool {
	n := len(c.Files)
	if n == 0 {
		return false
	}
	next := c.Index + delta
	if wrap {
		next = ((next % n) + n) % n
	} else {
		if next < 0 || next >= n {
			return false
		}
	}
	c.Index = next
	return true
}

// Jump 跳到绝对下标（clamp 到合法范围）；返回是否变化。
func (c *Collection) Jump(index int) bool {
	n := len(c.Files)
	if n == 0 {
		return false
	}
	if index < 0 {
		index = 0
	}
	if index >= n {
		index = n - 1
	}
	if index == c.Index {
		return false
	}
	c.Index = index
	return true
}

// First / Last 跳到首末张。
func (c *Collection) First() bool { return c.Jump(0) }
func (c *Collection) Last() bool  { return c.Jump(len(c.Files) - 1) }

// Remove 从集合移除 path（删除到回收站后调用），游标落在原位置或新的最后一张。
// 返回是否还有剩余文件。
func (c *Collection) Remove(path string) bool {
	out := c.Files[:0]
	idx := c.Index
	for i, f := range c.Files {
		if f == path {
			if i < idx {
				idx--
			}
			continue
		}
		out = append(out, f)
	}
	c.Files = out
	if idx >= len(c.Files) {
		idx = len(c.Files) - 1
	}
	if idx < 0 {
		idx = 0
	}
	c.Index = idx
	return len(c.Files) > 0
}

// Position 返回 "3 / 12" 这样的位置文本。
func (c *Collection) Position() string {
	if len(c.Files) == 0 {
		return "0 / 0"
	}
	return itoa(c.Index+1) + " / " + itoa(len(c.Files))
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
