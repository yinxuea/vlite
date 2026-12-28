// 视频初始几何的纯逻辑测试：视频比例、工作区夹取、多开级联与记忆几何。
package video

import (
	"testing"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	"github.com/yinxuea/vlite-go/internal/ui/window"
)

func testDisplays() []mygo.Display {
	return []mygo.Display{
		{
			ID: 1, Label: "primary", Primary: true,
			Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080},
			WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1000},
		},
		{
			ID: 2, Label: "secondary",
			Bounds:   mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1080},
			WorkArea: mygo.Rectangle{X: -1920, Y: 0, Width: 1920, Height: 1000},
		},
	}
}

func restoreNone() (int, int, int, int, bool) { return 0, 0, 0, 0, false }

func restoreAt(x, y, w, h int) func() (int, int, int, int, bool) {
	return func() (int, int, int, int, bool) { return x, y, w, h, true }
}

// 默认视口 1280×800：宽屏/竖屏/小视频/未知尺寸都不超边界，
// 且不低于 560×360；无记忆位置时首开交给 MyGo 居中。
func TestInitialVideoGeometryRatio(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea
	cases := []struct {
		name       string
		srcW, srcH int
	}{
		{"wide", 1920, 1080},
		{"tall", 720, 1280},
		{"small", 320, 240},
		{"square", 800, 800},
		{"unknown", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x, y, w, h, needPos := initialWindowGeometry(
				nil, float64(tc.srcW), float64(tc.srcH), 1280, 800, 0,
				restoreNone, ds, primary)
			if needPos {
				t.Errorf("first open should let MyGo center (x=%d,y=%d)", x, y)
			}
			if w < domain.MinWidth || w > 1280 || h < domain.MinHeight || h > 800 {
				t.Errorf("size %dx%d out of [560..1280]x[360..800]", w, h)
			}
			if tc.name == "unknown" {
				if w != domain.FallbackWidth || h != domain.FallbackHeight {
					t.Errorf("unknown video = %dx%d, want 960x540", w, h)
				}
			} else if w > 1280 || h > 800 {
				t.Errorf("size %dx%d exceeds default viewport", w, h)
			}
		})
	}
}

// 工作区夹取：超过工作区 90% 的尺寸被压回，且窗口完整落在工作区内。
func TestInitialVideoGeometryWorkAreaClamp(t *testing.T) {
	ds := testDisplays()
	primary := mygo.Rectangle{X: 0, Y: 0, Width: 1000, Height: 700}
	_, _, w, h, _ := initialWindowGeometry(
		nil, 1920, 1080, 1400, 1000, 0,
		restoreNone, ds, primary)
	if w > 900 || h > 630 {
		t.Errorf("size %dx%d exceeds 90%% of work area (900x630)", w, h)
	}
	if w < domain.MinWidth || h < domain.MinHeight {
		t.Errorf("size %dx%d below minimum", w, h)
	}

	// 记忆几何超出原工作区：坐标与尺寸被夹回，标题栏与按钮可见。
	x, y, rw, rh, needPos := initialWindowGeometry(
		nil, 0, 0, 1280, 800, 0,
		restoreAt(1850, 950, 1200, 900), ds, ds[0].WorkArea)
	if !needPos {
		t.Fatal("restored geometry should set explicit position")
	}
	if x+rw > 1920 || y+rh > 1000 || x < 0 || y < 0 {
		t.Errorf("restored geometry %d,%d %dx%d not clamped into work area", x, y, rw, rh)
	}
}

// 级联偏移：首次不偏移，后续每次 +24px，最多绕回 8 次不无限漂移；
// 与工作区夹取合并后不会越出屏幕。
func TestInitialVideoGeometryCascade(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea
	w, h := 800, 600
	baseX := primary.X + (primary.Width-w)/2
	baseY := primary.Y + (primary.Height-h)/2

	_, _, _, _, needPos := initialWindowGeometry(
		nil, 0, 0, 1280, 800, 0,
		restoreAt(baseX, baseY, w, h), ds, primary)
	if !needPos {
		t.Fatal("restored geometry should set explicit position")
	}
	for _, cascade := range []int{1, 2, 7, 8, 9} {
		x, y, cw, ch, needPos := initialWindowGeometry(
			nil, 0, 0, 1280, 800, cascade,
			restoreAt(baseX, baseY, w, h), ds, primary)
		if !needPos {
			t.Fatalf("cascade %d: should set explicit position", cascade)
		}
		wantOff := window.CascadeOffset(cascade)
		if wantOff >= window.CascadeWrap*int(domain.CascadeStep) {
			t.Fatalf("cascade offset unbounded: %d", wantOff)
		}
		wantX := window.ClampInt(baseX+wantOff, primary.X, primary.X+primary.Width-cw)
		wantY := window.ClampInt(baseY+wantOff, primary.Y, primary.Y+primary.Height-ch)
		if x != wantX || y != wantY {
			t.Errorf("cascade %d: got %d,%d, want %d,%d", cascade, x, y, wantX, wantY)
		}
		if x+cw > primary.X+primary.Width || y+ch > primary.Y+primary.Height {
			t.Errorf("cascade %d: window out of work area", cascade)
		}
	}
}

// 记忆几何在原工作区内保留原坐标；原屏拔掉后居中到主屏。
func TestInitialVideoGeometryRestoreDisplay(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea

	// 副屏（负坐标）仍连接：原位保留。
	x, y, w, h, needPos := initialWindowGeometry(
		nil, 0, 0, 1280, 800, 0,
		restoreAt(-1500, 120, 900, 600), ds, primary)
	if !needPos || x != -1500 || y != 120 || w != 900 || h != 600 {
		t.Errorf("secondary display restore = %d,%d %dx%d needPos=%v", x, y, w, h, needPos)
	}

	// 副屏已拔掉：回落主屏并居中（不受负坐标影响）。
	x, y, w, h, needPos = initialWindowGeometry(
		nil, 0, 0, 1280, 800, 0,
		restoreAt(-1500, 120, 900, 600), ds[:1], primary)
	if !needPos {
		t.Fatal("fallback restore should set explicit position")
	}
	if x != (primary.Width-w)/2 || y != (primary.Height-h)/2 {
		t.Errorf("unplugged display should center on primary, got %d,%d", x, y)
	}
}

// 偏好里记忆的窗口尺寸在无单文件几何时仍生效。
func TestInitialVideoGeometryPrefsSize(t *testing.T) {
	ds := testDisplays()
	_, _, w, h, needPos := initialWindowGeometry(
		[]float64{1100, 700}, 400, 300, 1280, 800, 0,
		restoreNone, ds, ds[0].WorkArea)
	if needPos {
		t.Error("no restore geometry and no cascade should center via MyGo")
	}
	if w != 1100 || h != 700 {
		t.Errorf("prefs size = %dx%d, want 1100x700", w, h)
	}
}

// 无显示器信息（MyGo 未启动）：退回默认兜底尺寸，不产生负坐标。
func TestInitialVideoGeometryNoDisplay(t *testing.T) {
	x, y, w, h, needPos := initialWindowGeometry(
		nil, 1920, 1080, domain.FallbackWidth, domain.FallbackHeight, 0,
		restoreNone, nil, mygo.Rectangle{})
	if needPos || x != 0 || y != 0 {
		t.Errorf("no display should center via MyGo, got %d,%d needPos=%v", x, y, needPos)
	}
	if w <= 0 || h <= 0 {
		t.Errorf("no display fallback size = %dx%d", w, h)
	}
}
