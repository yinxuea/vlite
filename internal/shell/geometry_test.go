// 几何记忆回归：保存/加载往返，损坏文件回落空表。
package shell

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGeometryStoreRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "geometry.json")
	s := &GeometryStore{path: path}

	want := map[string]WindowGeometry{
		"vlite-shell": {X: -1920, Y: 100, W: 1200, H: 800, DisplayID: 42, Label: `\\.\DISPLAY2`},
	}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	got := s.Load()
	g, ok := got["vlite-shell"]
	if !ok || g.X != -1920 || g.Y != 100 || g.W != 1200 || g.H != 800 || g.Label != `\\.\DISPLAY2` {
		t.Errorf("roundtrip = %+v, ok=%v", g, ok)
	}
	// 负坐标（副屏在左侧）和屏幕名必须原样保留。
	if g.DisplayID != 42 {
		t.Errorf("DisplayID = %d", g.DisplayID)
	}
}

// 最小化时 GetWindowRect 会返回 -32000 与 160×28 之类的哨兵几何；
// 这类记录必须被拒绝，否则启动会把窗口放到屏幕外，只剩进程看不到界面。
func TestValidWindowGeometryFiltersMinimized(t *testing.T) {
	cases := []struct {
		g    WindowGeometry
		want bool
	}{
		{WindowGeometry{X: -32000, Y: -32000, W: 160, H: 28, Label: `\\.\DISPLAY1`}, false},
		{WindowGeometry{X: -30001, Y: 100, W: 1040, H: 720}, false},
		{WindowGeometry{X: 100, Y: 100, W: 1040, H: 720}, true},
		{WindowGeometry{X: -1920, Y: 0, W: 1728, H: 928}, true}, // 左侧副屏是合法负坐标
		{WindowGeometry{X: 0, Y: 0, W: 320, H: 200}, true},      // 迷你小窗下限
		{WindowGeometry{X: 0, Y: 0, W: 0, H: 0}, false},
	}
	for _, tc := range cases {
		if got := validWindowGeometry(tc.g); got != tc.want {
			t.Errorf("validWindowGeometry(%+v) = %v, want %v", tc.g, got, tc.want)
		}
	}
}

func TestGeometryStoreRestoreRejectsMinimized(t *testing.T) {
	dir := t.TempDir()
	s := &GeometryStore{path: filepath.Join(dir, "geometry.json")}
	if err := s.Save(map[string]WindowGeometry{
		"vlite-shell": {X: -32000, Y: -32000, W: 160, H: 28, DisplayID: 131073, Label: `\\.\DISPLAY1`},
	}); err != nil {
		t.Fatal(err)
	}
	if g, ok := s.Restore("vlite-shell"); ok {
		t.Errorf("minimized geometry should not be restored: %+v", g)
	}
}

func TestGeometryStoreCorruptFallsBack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "geometry.json")
	if err := os.WriteFile(path, []byte("{bad json"), 0644); err != nil {
		t.Fatal(err)
	}
	s := &GeometryStore{path: path}
	if got := s.Load(); len(got) != 0 {
		t.Errorf("损坏文件应回落空表, got %v", got)
	}
}
