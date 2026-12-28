package viewerui

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// makeHugeGIFHeader 构造一个逻辑屏幕 >32MP 的 GIF 头：gif.DecodeConfig 只需头与全局色表，
// 不分配像素、不读帧，用来在测试里验证像素预算门禁。
func makeHugeGIFHeader(t *testing.T, path string, w, h int) {
	t.Helper()
	head := []byte{
		'G', 'I', 'F', '8', '9', 'a',
		byte(w), byte(w >> 8), byte(h), byte(h >> 8),
		0x80, // 全局色表标志
		0, 0, // 背景色索引、像素宽高比
	}
	head = append(head, 0, 0, 0, 0, 0, 0) // 2 色全局色表
	if err := os.WriteFile(path, head, 0o644); err != nil {
		t.Fatal(err)
	}
}

// makeHugeAnimWebPHeader 构造 VP8X 画布 >32MP 且带 ANIM/ANMF 标志的 WebP 文件头：
// domain.ImageSize 从 VP8X 读画布尺寸，不解码子帧。
func makeHugeAnimWebPHeader(t *testing.T, path string, w, h int) {
	t.Helper()
	vp8x := []byte{
		'V', 'P', '8', 'X',
		10, 0, 0, 0,
		0x02, // ANIM 标志
		0, 0, 0,
		byte(w - 1), byte((w - 1) >> 8), byte((w - 1) >> 16),
		byte(h - 1), byte((h - 1) >> 8), byte((h - 1) >> 16),
	}
	// RIFF 头 + VP8X + ANIM chunk（6 字节）占位，使 hasWebPAnim 能识别动图。
	size := 4 + len(vp8x) + 8 + 6
	var buf []byte
	buf = append(buf, 'R', 'I', 'F', 'F')
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(size))
	buf = append(buf, sz[:]...)
	buf = append(buf, 'W', 'E', 'B', 'P')
	buf = append(buf, vp8x...)
	buf = append(buf, 'A', 'N', 'I', 'M', 6, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStartAnimationOverPixelBudget(t *testing.T) {
	dir := t.TempDir()
	runOnUI := func(fn func()) { fn() }
	onFrame := func(*domain.RGBAStore, int, int) {}

	gifPath := filepath.Join(dir, "huge.gif")
	makeHugeGIFHeader(t, gifPath, 6000, 6000) // 36MP > 32MP
	if got := domain.AnimatedFormat(gifPath); got != domain.FormatGIF {
		t.Fatalf("AnimatedFormat(huge.gif) = %q, want GIF", got)
	}
	if a := StartAnimationWithOptions(gifPath, runOnUI, onFrame, AnimationOptions{}); a != nil {
		a.Stop()
		t.Error("over-budget GIF should not start animation")
	}

	webpPath := filepath.Join(dir, "huge.webp")
	makeHugeAnimWebPHeader(t, webpPath, 6000, 6000) // 36MP > 32MP
	if got := domain.AnimatedFormat(webpPath); got != domain.FormatWebP {
		t.Fatalf("AnimatedFormat(huge.webp) = %q, want WebP", got)
	}
	if a := StartAnimationWithOptions(webpPath, runOnUI, onFrame, AnimationOptions{}); a != nil {
		a.Stop()
		t.Error("over-budget WebP should not start animation")
	}
}

func TestStartAnimationReduceMotion(t *testing.T) {
	path := filepath.Join("testdata", "anim.webp")
	a := StartAnimationWithOptions(path, func(fn func()) { fn() },
		func(*domain.RGBAStore, int, int) {}, AnimationOptions{ReduceMotion: true})
	if a != nil {
		a.Stop()
		t.Error("ReduceMotion should not start animation")
	}
	// 控制器在窗口上下文里读到 ReduceMotion 时同样不启动播放。
	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	c.SetPostUpdate(func(fn func()) { fn() })
	var ctxReduceMotion, started bool
	tt := ui.NewTester(func() {
		ui.Button("start-decoded").OnClick(func() {
			ctxReduceMotion = reduceMotionEnabled()
			c.LoadDecoded(path, DecodedView{Store: domain.NewRGBAStore(image.NewRGBA(image.Rect(0, 0, 32, 32)))})
			started = true
		})
	}, 800, 600)
	tt.SetReduceMotion(true)
	tt.Frame()
	if err := tt.Click("start-decoded"); err != nil {
		t.Fatalf("trigger LoadDecoded: %v", err)
	}
	if !started {
		t.Fatal("LoadDecoded was not triggered")
	}
	if !ctxReduceMotion {
		t.Fatal("window context should report ReduceMotion")
	}
	if c.anim != nil {
		c.anim.Stop()
		t.Error("controller should not start animation under ReduceMotion")
	}
}

func TestStartAnimationWithOptionsScalesFrames(t *testing.T) {
	dir := t.TempDir()
	pal := color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}}
	f0 := image.NewPaletted(image.Rect(0, 0, 64, 32), pal)
	f1 := image.NewPaletted(image.Rect(0, 0, 64, 32), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1
	}
	g := &gif.GIF{
		Image:    []*image.Paletted{f0, f1},
		Delay:    []int{5, 5},
		Disposal: []byte{gif.DisposalNone, gif.DisposalNone},
		Config:   image.Config{ColorModel: pal, Width: 64, Height: 32},
	}
	gifPath := filepath.Join(dir, "scaled.gif")
	f, err := os.Create(gifPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	frames := make(chan [2]int, 4)
	runOnUI := func(fn func()) { fn() }
	a := StartAnimationWithOptions(gifPath, runOnUI, func(_ *domain.RGBAStore, w, h int) {
		select {
		case frames <- [2]int{w, h}:
		default:
		}
	}, AnimationOptions{OutW: 16, OutH: 16})
	if a == nil {
		t.Fatal("StartAnimationWithOptions returned nil")
	}
	defer a.Stop()
	select {
	case wh := <-frames:
		if wh != [2]int{16, 8} {
			t.Errorf("scaled frame = %dx%d, want 16x8", wh[0], wh[1])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting scaled GIF frame")
	}

	// 目标尺寸大于源尺寸时不得放大。
	frames2 := make(chan [2]int, 4)
	a2 := StartAnimationWithOptions(gifPath, runOnUI, func(_ *domain.RGBAStore, w, h int) {
		select {
		case frames2 <- [2]int{w, h}:
		default:
		}
	}, AnimationOptions{OutW: 256, OutH: 256})
	if a2 == nil {
		t.Fatal("StartAnimationWithOptions returned nil")
	}
	defer a2.Stop()
	select {
	case wh := <-frames2:
		if wh != [2]int{64, 32} {
			t.Errorf("upsized frame = %dx%d, want original 64x32", wh[0], wh[1])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting unscaled GIF frame")
	}
}

func TestOpenPathThumbnailCacheByDirectory(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	a1, a2 := filepath.Join(dirA, "a1.png"), filepath.Join(dirA, "a2.png")
	b1 := filepath.Join(dirB, "b1.png")
	for i, p := range []string{a1, a2, b1} {
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2+i, 2))); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	c.Coll = domain.CollectionFromPath(a1)
	c.thumbs[a1] = nil // 占位即可，测试只检查 map 回收
	c.thumbs[a2] = nil
	c.thumbLoading[a1] = true
	c.thumbFail[a2] = true
	if c.Coll.Dir != filepath.Dir(a1) {
		t.Fatalf("initial Coll.Dir = %q, want %q", c.Coll.Dir, filepath.Dir(a1))
	}

	// 同目录换图：缩略图缓存保留。
	if err := c.OpenPath(a2); err != nil {
		t.Fatal(err)
	}
	if len(c.thumbs) != 2 || len(c.thumbLoading) != 1 || len(c.thumbFail) != 1 {
		t.Errorf("same dir should keep thumb caches: thumbs=%d loading=%d fail=%d",
			len(c.thumbs), len(c.thumbLoading), len(c.thumbFail))
	}

	// 跨目录换图：清空旧目录缓存。
	if err := c.OpenPath(b1); err != nil {
		t.Fatal(err)
	}
	if len(c.thumbs) != 0 || len(c.thumbLoading) != 0 || len(c.thumbFail) != 0 {
		t.Errorf("dir change should clear thumb caches: thumbs=%d loading=%d fail=%d",
			len(c.thumbs), len(c.thumbLoading), len(c.thumbFail))
	}
}
