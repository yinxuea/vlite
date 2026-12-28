// 查看器初始几何的纯逻辑测试：图片比例、工作区夹取、多开级联与记忆几何。
package viewer

import (
	"testing"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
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

// 默认视口 1040×720：宽图/高图/小图都不超边界，保持图片比例，
// 且不低于 640×480；无记忆位置时首开交给 MyGo 居中。
func TestInitialViewerGeometryImageRatio(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea
	cases := []struct {
		name       string
		imgW, imgH int
	}{
		{"wide", 1600, 1000},
		{"tall", 800, 850},
		{"small", 200, 150},
		{"square", 1200, 1200},
		{"unknown", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x, y, w, h, needPos := initialViewerGeometry(
				domain.DefaultPrefs(), tc.imgW, tc.imgH, 1040, 720, 0,
				restoreNone, ds, primary)
			if needPos {
				t.Errorf("first open should let MyGo center (x=%d,y=%d)", x, y)
			}
			if w < viewerMinW || w > 1040 || h < viewerMinH || h > 720 {
				t.Errorf("size %dx%d out of [640..1040]x[480..720]", w, h)
			}
			if tc.imgW > 0 && tc.imgH > 0 {
				want := float64(tc.imgW) / float64(tc.imgH)
				got := float64(w) / float64(h)
				if diff := want - got; diff < -0.01*want || diff > 0.01*want {
					t.Errorf("ratio = %.4f, want %.4f (%dx%d)", got, want, w, h)
				}
			}
			if tc.name == "wide" && w != 1040 {
				t.Errorf("wide image should fill default width, got %d", w)
			}
			if tc.name == "tall" && h != 720 {
				t.Errorf("tall image should fill default height, got %d", h)
			}
		})
	}
}

// 工作区夹取：超过工作区 90% 的尺寸被压回，且窗口完整落在工作区内。
func TestInitialViewerGeometryWorkAreaClamp(t *testing.T) {
	ds := testDisplays()
	primary := mygo.Rectangle{X: 0, Y: 0, Width: 1000, Height: 700}
	_, _, w, h, _ := initialViewerGeometry(
		domain.DefaultPrefs(), 1000, 700, 1400, 1000, 0,
		restoreNone, ds, primary)
	if w > 900 || h > 630 {
		t.Errorf("size %dx%d exceeds 90%% of work area (900x630)", w, h)
	}
	if w < viewerMinW || h < viewerMinH {
		t.Errorf("size %dx%d below minimum", w, h)
	}

	// 记忆几何超出原工作区：坐标与尺寸被夹回，标题栏与按钮可见。
	x, y, rw, rh, needPos := initialViewerGeometry(
		domain.DefaultPrefs(), 0, 0, 1040, 720, 0,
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
func TestInitialViewerGeometryCascade(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea
	w, h := 800, 600
	baseX := primary.X + (primary.Width-w)/2
	baseY := primary.Y + (primary.Height-h)/2

	x0, y0, _, _, needPos := initialViewerGeometry(
		domain.DefaultPrefs(), 0, 0, 1040, 720, 0,
		restoreAt(baseX, baseY, w, h), ds, primary)
	if !needPos {
		t.Fatal("restored geometry should set explicit position")
	}
	for _, cascade := range []int{1, 2, 7, 8, 9} {
		x, y, cw, ch, needPos := initialViewerGeometry(
			domain.DefaultPrefs(), 0, 0, 1040, 720, cascade,
			restoreAt(baseX, baseY, w, h), ds, primary)
		if !needPos {
			t.Fatalf("cascade %d: should set explicit position", cascade)
		}
		wantOff := window.CascadeOffset(cascade)
		if wantOff >= 8*window.CascadeStep {
			t.Fatalf("cascade offset unbounded: %d", wantOff)
		}
		if x != window.ClampInt(baseX+wantOff, primary.X, primary.X+primary.Width-cw) ||
			y != window.ClampInt(baseY+wantOff, primary.Y, primary.Y+primary.Height-ch) {
			t.Errorf("cascade %d: got %d,%d (want base %d,%d + %d, clamped)",
				cascade, x, y, x0, y0, wantOff)
		}
		if x+cw > primary.X+primary.Width || y+ch > primary.Y+primary.Height {
			t.Errorf("cascade %d: window out of work area", cascade)
		}
	}
}

// 记忆几何在原工作区内保留原坐标；原屏拔掉后居中到主屏。
func TestInitialViewerGeometryRestoreDisplay(t *testing.T) {
	ds := testDisplays()
	primary := ds[0].WorkArea

	// 副屏（负坐标）仍连接：原位保留。
	x, y, w, h, needPos := initialViewerGeometry(
		domain.DefaultPrefs(), 0, 0, 1040, 720, 0,
		restoreAt(-1500, 120, 900, 600), ds, primary)
	if !needPos || x != -1500 || y != 120 || w != 900 || h != 600 {
		t.Errorf("secondary display restore = %d,%d %dx%d needPos=%v", x, y, w, h, needPos)
	}

	// 副屏已拔掉：回落主屏并居中（不受负坐标影响）。
	x, y, w, h, needPos = initialViewerGeometry(
		domain.DefaultPrefs(), 0, 0, 1040, 720, 0,
		restoreAt(-1500, 120, 900, 600), ds[:1], primary)
	if !needPos {
		t.Fatal("fallback restore should set explicit position")
	}
	if x != (primary.Width-w)/2 || y != (primary.Height-h)/2 {
		t.Errorf("unplugged display should center on primary, got %d,%d", x, y)
	}
}

// 查看器偏好里记忆的窗口尺寸在无单文件几何时仍生效。
func TestInitialViewerGeometryPrefsSize(t *testing.T) {
	p := domain.DefaultPrefs()
	p.Size = []float64{1200, 800}
	ds := testDisplays()
	_, _, w, h, needPos := initialViewerGeometry(
		p, 400, 300, 1040, 720, 0, restoreNone, ds, ds[0].WorkArea)
	if needPos {
		t.Error("no restore geometry and no cascade should center via MyGo")
	}
	if w != 1200 || h != 800 {
		t.Errorf("prefs size = %dx%d, want 1200x800", w, h)
	}
}
