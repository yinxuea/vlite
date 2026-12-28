package viewerui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

func writeNamedPNG(t *testing.T, dir, name string, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// 载入当前图后应预取前后邻居；翻页时先立刻显示预取预览，完整底图随后替换。
func TestPrefetchShowsNeighborPreview(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	a := writeNamedPNG(t, dir, "a.png", 16, 16, red)
	b := writeNamedPNG(t, dir, "b.png", 16, 16, green)
	cPath := writeNamedPNG(t, dir, "c.png", 16, 16, blue)

	loaded, err := LoadForDisplay(a, 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, a, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	c.LoadDecoded(a, loaded)

	// 只预取紧邻的一张（index 0 只有 B），不会把远处的 C 也解了。
	waitROI(t, q, func() bool { return c.previews[b] != nil && !c.previewLoading[b] })
	if c.previews[cPath] != nil {
		t.Error("only immediate neighbors should be prefetched; c.png should not be cached")
	}

	// Step(1)：不 flush 队列，后台完整解码尚未装配；此时必须已经显示 B 的预览。
	c.Step(1)
	if c.Path != b {
		t.Fatalf("path = %q, want %q", c.Path, b)
	}
	if c.AppState.rgba == nil {
		t.Fatal("prefetched preview should be shown immediately")
	}
	if p, ok := c.AppState.pickSource(8, 8); !ok || p.Hex() != "#00FF00" {
		t.Fatalf("preview pixel = %+v ok=%v, want #00FF00", p, ok)
	}
	if c.previews[b] != nil {
		t.Error("consumed preview should be removed from cache")
	}
	previewStore := c.AppState.rgba

	// 完整底图完成后替换预览 store，画面仍是 B。
	waitROI(t, q, func() bool {
		return c.Path == b && c.AppState.rgba != nil && c.AppState.rgba != previewStore
	})
	if p, ok := c.AppState.pickSource(8, 8); !ok || p.Hex() != "#00FF00" {
		t.Errorf("final pixel = %+v ok=%v, want #00FF00", p, ok)
	}
}

// 预览缓存只保留当前前后两张；当前 index 变化后远处缓存要释放。
func TestPrunePreviewsKeepsWindow(t *testing.T) {
	c := NewControllerForTest(200, 100)
	files := []string{"0.png", "1.png", "2.png", "3.png", "4.png", "5.png"}
	c.Coll = domain.Collection{Dir: "d", Files: files, Index: 2}
	store := solidStore(1, 1, color.RGBA{255, 0, 0, 255})
	c.previews = map[string]*domain.RGBAStore{}
	for _, f := range files {
		c.previews[f] = store
	}
	c.previews["elsewhere.png"] = store
	c.prunePreviews()
	// index 2 → 保留 [0..4]（index-2 .. index+2）。
	for i := 0; i <= 4; i++ {
		if c.previews[files[i]] == nil {
			t.Errorf("preview %s should be kept", files[i])
		}
	}
	if c.previews[files[5]] != nil {
		t.Error("far preview 5.png should be pruned")
	}
	if c.previews["elsewhere.png"] != nil {
		t.Error("preview outside collection should be pruned")
	}
}

// Dispose 与 OpenPath 换目录必须释放旧预览缓存。
func TestClearPreviewsOnDisposeAndOpenPath(t *testing.T) {
	dir := t.TempDir()
	a := writeNamedPNG(t, dir, "a.png", 8, 8, color.RGBA{255, 0, 0, 255})
	b := writeNamedPNG(t, dir, "b.png", 8, 8, color.RGBA{0, 255, 0, 255})

	c := NewControllerForTest(200, 100)
	c.previews[a] = solidStore(1, 1, color.RGBA{255, 0, 0, 255})
	c.previewLoading[a] = true
	c.Dispose()
	if c.previews != nil || c.previewLoading != nil {
		t.Error("Dispose should release preview caches")
	}

	c2 := NewControllerForTest(200, 100)
	c2.SetPostUpdate(func(func()) {})
	c2.previews[a] = solidStore(1, 1, color.RGBA{255, 0, 0, 255})
	c2.previewLoading[a] = true
	if err := c2.OpenPath(b); err != nil {
		t.Fatal(err)
	}
	if len(c2.previews) != 0 || len(c2.previewLoading) != 0 {
		t.Errorf("OpenPath should clear old previews, got %d/%d", len(c2.previews), len(c2.previewLoading))
	}
	c2.Dispose()
}
