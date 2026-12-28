// Package shell 的窗口几何记忆：记录每个窗口在哪块屏、什么位置关闭，
// 重启时若该屏仍连接就原位恢复。用 MyGo 的 Display.ID 做屏幕归属校验，
// 比单纯记坐标更可靠（多屏不同 DPI、副屏在左侧的负坐标都能正确处理）。
//
// 不依赖 MyGo 的 StateKey：这里自己管，是为了能显式校验屏幕归属，
// 并在屏幕拔掉时回落到主屏居中，而不是把窗口放到屏幕外。
package shell

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

const (
	// minimizedCoord 是 Windows 最小化窗口 GetWindowRect 返回的哨兵坐标（常见 -32000）。
	// 一旦被记进几何文件，下次启动会把窗口恢复到屏幕外，表现为「只有进程没有界面」。
	minimizedCoord = -30000
	// 正常窗口（含迷你小窗 320×200）不会小于这个尺寸；最小化时会缩成 160×28 之类。
	minValidWinW = 240
	minValidWinH = 160
)

// validWindowGeometry 过滤最小化/异常几何，避免把窗口恢复或记忆到屏幕外。
func validWindowGeometry(g WindowGeometry) bool {
	if g.W < minValidWinW || g.H < minValidWinH {
		return false
	}
	return g.X > minimizedCoord && g.Y > minimizedCoord
}

// GeometryPath 返回几何记忆文件路径（运行目录，与 config.json 同目录）。
func GeometryPath() string { return filepath.Join(DataDir(), "geometry.json") }

// WindowGeometry 是一个窗口的记忆几何。
type WindowGeometry struct {
	X, Y, W, H int    // 位置与尺寸（DIP，与 mygo.Window.Position 同坐标系）
	DisplayID  int64  // 关闭时所在屏幕的 Display.ID
	Label      string // 屏幕名，仅用于日志
}

// RestoreGeometry 是注入工具的恢复回调：屏幕仍在则回原位，否则用默认位置。
func RestoreGeometry(key string) (x, y, w, h int, ok bool) {
	g, ok := NewGeometryStore().Restore(key)
	if !ok {
		return 0, 0, 0, 0, false
	}
	return g.X, g.Y, g.W, g.H, true
}

// RememberGeometry 是注入工具的记忆回调。
func RememberGeometry(key string, x, y, w, h int) {
	g := WindowGeometry{X: x, Y: y, W: w, H: h}
	if !validWindowGeometry(g) {
		return
	}
	disp := mygo.Screen.DisplayMatching(mygo.Rectangle{X: x, Y: y, Width: w, Height: h})
	store := NewGeometryStore()
	all := store.Load()
	all[key] = WindowGeometry{X: x, Y: y, W: w, H: h, DisplayID: disp.ID, Label: disp.Label}
	if err := store.Save(all); err != nil {
		// 几何记忆失败不该影响关窗，忽略即可。
		return
	}
}

// GeometryStore 按窗口 key 读写几何。
type GeometryStore struct {
	path     string
	loadHook func() ([]byte, error)
	saveHook func([]byte) error
}

var (
	geometryLoadHook func() ([]byte, error)
	geometrySaveHook func([]byte) error
)

// SetGeometryBackend 注入几何持久化后端（由宿主接到 SQLite）；为空时使用 geometry.json。
func SetGeometryBackend(load func() ([]byte, error), save func([]byte) error) {
	geometryLoadHook, geometrySaveHook = load, save
}

// NewGeometryStore 构造几何存储。
func NewGeometryStore() *GeometryStore {
	return &GeometryStore{path: GeometryPath(), loadHook: geometryLoadHook, saveHook: geometrySaveHook}
}

// Load 读取全部记忆。文件不存在/损坏时返回空表。
func (s *GeometryStore) Load() map[string]WindowGeometry {
	if s.loadHook != nil {
		data, err := s.loadHook()
		if err != nil || len(data) == 0 {
			return map[string]WindowGeometry{}
		}
		var out map[string]WindowGeometry
		if json.Unmarshal(data, &out) != nil || out == nil {
			return map[string]WindowGeometry{}
		}
		return out
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]WindowGeometry{}
	}
	if err != nil {
		return map[string]WindowGeometry{}
	}
	var out map[string]WindowGeometry
	if json.Unmarshal(data, &out) != nil || out == nil {
		return map[string]WindowGeometry{}
	}
	return out
}

// Save 原子写入。
func (s *GeometryStore) Save(states map[string]WindowGeometry) error {
	data, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return err
	}
	if s.saveHook != nil {
		return s.saveHook(data)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Restore 返回 key 对应的记忆位置：若该屏幕仍连接，返回原位置与 ok=true；
// 屏幕已拔掉则返回零值 ok=false（调用方居中到主屏）。
func (s *GeometryStore) Restore(key string) (WindowGeometry, bool) {
	g, ok := s.Load()[key]
	if !ok || !validWindowGeometry(g) {
		return WindowGeometry{}, false
	}
	for _, d := range mygo.Screen.Displays() {
		// 优先按设备名（Label，如 \\.\DISPLAY2）匹配：Windows 的 HMONITOR 句柄
		// 重启后可能变化，用 ID 判断会误以为屏幕已拔掉而居中到主屏。
		if g.Label != "" && d.Label == g.Label {
			return g, true
		}
		if g.Label == "" && d.ID == g.DisplayID {
			return g, true
		}
	}
	return WindowGeometry{}, false
}

// Remember 记录窗口关闭时的几何：位置 + 所在屏幕 ID。
func (s *GeometryStore) Remember(key string, win *mygo.Window) {
	x, y := win.Position()
	w, h := win.Size()
	g := WindowGeometry{X: x, Y: y, W: w, H: h}
	if !validWindowGeometry(g) {
		return
	}
	disp := mygo.Screen.DisplayMatching(mygo.Rectangle{X: x, Y: y, Width: w, Height: h})
	all := s.Load()
	all[key] = WindowGeometry{X: x, Y: y, W: w, H: h, DisplayID: disp.ID, Label: disp.Label}
	if err := s.Save(all); err != nil {
		// 几何记忆失败不该影响关窗，写日志即可（core 日志）。
		_ = err
	}
}

// ClearToolGeometry 删除某工具全部文件的几何记忆（键前缀 "vlite-<toolID>-"，
// 与 tools.FileStateKey 的命名一致）。工具设置里的「重置窗口尺寸」用。
func ClearToolGeometry(toolID string) {
	if toolID == "" {
		return
	}
	prefix := "vlite-" + toolID + "-"
	store := NewGeometryStore()
	all := store.Load()
	changed := false
	for k := range all {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(all, k)
			changed = true
		}
	}
	if changed {
		_ = store.Save(all)
	}
}
