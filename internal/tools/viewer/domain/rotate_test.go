package domain

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func makeBGRAIDStore(grid [][]uint8) (*RGBAStore, []byte) {
	h, w := len(grid), len(grid[0])
	bgra := make([]byte, w*h*4)
	for y := range grid {
		for x := range grid[y] {
			i := (y*w + x) * 4
			bgra[i+0], bgra[i+1], bgra[i+2], bgra[i+3] = 0, 0, grid[y][x], 255
		}
	}
	return NewBGRAStore(bgra, w, h), bgra
}

func makeRGBAIDStore(grid [][]uint8) (*RGBAStore, []byte) {
	h, w := len(grid), len(grid[0])
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range grid {
		for x := range grid[y] {
			img.SetRGBA(x, y, color.RGBA{R: grid[y][x], A: 255})
		}
	}
	return NewRGBAStore(img), append([]byte(nil), img.Pix...)
}

func assertIDGrid(t *testing.T, s *RGBAStore, want [][]uint8) {
	t.Helper()
	h, w := len(want), len(want[0])
	if gw, gh := s.Bounds(); gw != w || gh != h {
		t.Fatalf("Bounds = %dx%d, want %dx%d", gw, gh, w, h)
	}
	rgba := s.RGBAImage()
	if rgba == nil {
		t.Fatal("RGBAImage = nil")
	}
	if rgba.Bounds().Dx() != w || rgba.Bounds().Dy() != h {
		t.Fatalf("RGBAImage bounds = %v, want %dx%d", rgba.Bounds(), w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if got := rgba.RGBAAt(x, y).R; got != want[y][x] {
				t.Errorf("pixel (%d,%d) id = %d, want %d (full grid %v)", x, y, got, want[y][x], want)
			}
		}
	}
}

// 3×2 源图，6 个不同像素 id，精确验证顺时针旋转后的像素顺序、尺寸交换与源不可变。
func TestRotateStoreExactPixels(t *testing.T) {
	grid := [][]uint8{{1, 2, 3}, {4, 5, 6}}
	cases := []struct {
		name string
		turn Turn
		want [][]uint8
	}{
		{"cw90", TurnCw90, [][]uint8{{4, 1}, {5, 2}, {6, 3}}},
		{"cw180", TurnCw180, [][]uint8{{6, 5, 4}, {3, 2, 1}}},
		{"cw270", TurnCw270, [][]uint8{{3, 6}, {2, 5}, {1, 4}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, kind := range []string{"bgra", "rgba"} {
				var src *RGBAStore
				var original []byte
				if kind == "bgra" {
					src, original = makeBGRAIDStore(grid)
				} else {
					src, original = makeRGBAIDStore(grid)
				}
				src.path = "pic.png"
				out := RotateStore(src, c.turn)
				if out == nil || out == src {
					t.Fatalf("%s: RotateStore should return a new store", kind)
				}
				assertIDGrid(t, out, c.want)
				if out.path != src.path {
					t.Errorf("%s: path not preserved: %q", kind, out.path)
				}
				// 源存储字节级不变。
				now := src.bgra
				if kind == "rgba" {
					now = src.img.Pix
				}
				if !bytes.Equal(original, now) {
					t.Errorf("%s: source pixels were modified", kind)
				}
			}
		})
	}
}

// EXIF orientation 2..8 的精确像素映射与宽高交换。
func TestOrientStoreExactPixels(t *testing.T) {
	grid := [][]uint8{{1, 2, 3}, {4, 5, 6}}
	cases := []struct {
		orientation int
		want        [][]uint8
	}{
		{2, [][]uint8{{3, 2, 1}, {6, 5, 4}}},   // 水平镜像
		{3, [][]uint8{{6, 5, 4}, {3, 2, 1}}},   // 180°
		{4, [][]uint8{{4, 5, 6}, {1, 2, 3}}},   // 垂直镜像
		{5, [][]uint8{{1, 4}, {2, 5}, {3, 6}}}, // 转置
		{6, [][]uint8{{4, 1}, {5, 2}, {6, 3}}}, // 顺时针 90°
		{7, [][]uint8{{6, 3}, {5, 2}, {4, 1}}}, // 反转置
		{8, [][]uint8{{3, 6}, {2, 5}, {1, 4}}}, // 逆时针 90°
	}
	for _, c := range cases {
		for _, kind := range []string{"bgra", "rgba"} {
			var src *RGBAStore
			var original []byte
			if kind == "bgra" {
				src, original = makeBGRAIDStore(grid)
			} else {
				src, original = makeRGBAIDStore(grid)
			}
			src.path = "exif.png"
			out := OrientStore(src, c.orientation)
			if out == nil || out == src {
				t.Errorf("orientation %d %s: should return a new store", c.orientation, kind)
				continue
			}
			assertIDGrid(t, out, c.want)
			if out.path != src.path {
				t.Errorf("orientation %d %s: path not preserved", c.orientation, kind)
			}
			now := src.bgra
			if kind == "rgba" {
				now = src.img.Pix
			}
			if !bytes.Equal(original, now) {
				t.Errorf("orientation %d %s: source pixels were modified", c.orientation, kind)
			}
		}
	}
}

func TestRotateOrientNilAndNoOp(t *testing.T) {
	for _, turn := range []Turn{TurnNone, TurnCw90, TurnCw180, TurnCw270} {
		if got := turn.IsRotated(); got != (turn != TurnNone) {
			t.Errorf("Turn(%d).IsRotated() = %v", turn, got)
		}
	}
	if RotateStore(nil, TurnCw90) != nil || OrientStore(nil, 6) != nil {
		t.Error("nil store should stay nil")
	}
	src, _ := makeBGRAIDStore([][]uint8{{1, 2}, {3, 4}})
	if RotateStore(src, TurnNone) != src {
		t.Error("TurnNone should return same pointer")
	}
	for _, orientation := range []int{-1, 0, 1, 9, 99} {
		if got := OrientStore(src, orientation); got != src {
			t.Errorf("OrientStore(orientation=%d) should return same pointer", orientation)
		}
	}
	// 无像素的空存储返回原指针，Bounds/RGBAImage 安全降级。
	empty := &RGBAStore{}
	if RotateStore(empty, TurnCw90) != empty || OrientStore(empty, 6) != empty {
		t.Error("empty store no-op should return same pointer")
	}
	if w, h := empty.Bounds(); w != 0 || h != 0 {
		t.Errorf("empty Bounds = %dx%d", w, h)
	}
	if empty.RGBAImage() != nil {
		t.Error("empty RGBAImage should be nil")
	}
	var nilStore *RGBAStore
	if w, h := nilStore.Bounds(); w != 0 || h != 0 {
		t.Errorf("nil Bounds = %dx%d", w, h)
	}
	if nilStore.RGBAImage() != nil {
		t.Error("nil RGBAImage should be nil")
	}
}
