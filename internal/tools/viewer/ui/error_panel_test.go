package viewerui

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// writeCorruptPNG 写一个能通过文件头校验、但解码必败的 PNG：
// 魔数正确所以 ValidateFile 放行，后面只有垃圾数据，解码器必然报错。
func writeCorruptPNG(t *testing.T, dir, name string) string {
	t.Helper()
	data := append([]byte("\x89PNG\r\n\x1a\n"), []byte("not a png")...)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func isRed(r, g, b uint8) bool   { return r > 200 && g < 80 && b < 80 }
func isGreen(r, g, b uint8) bool { return g > 200 && r < 80 && b < 80 }

// 同步 Load 失败：写 LoadErr、清空旧图/高清块/预览/取色/导航图并复位视图，
// 视图显示错误面板；再次加载有效图后错误面板消失、取色与画布恢复。
func TestErrorPanelOnLoadFailureClearsImage(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	valid := writeNamedPNG(t, dir, "ok.png", 16, 16, red)
	bad := writeCorruptPNG(t, dir, "bad.png")
	if err := domain.ValidateFile(bad); err != nil {
		t.Fatalf("corrupt png should pass ValidateFile to test decode failure, got %v", err)
	}

	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()

	if err := c.Load(valid); err != nil {
		t.Fatalf("load valid png: %v", err)
	}
	tt.Frame()
	if c.LoadErr.Peek() != "" {
		t.Fatalf("LoadErr after valid load = %q, want empty", c.LoadErr.Peek())
	}
	if p, ok := c.pickSource(8, 8); !ok || p.Hex() != "#FF0000" {
		t.Fatalf("valid pixel = %+v ok=%v, want #FF0000", p, ok)
	}
	if !hasColor(tt.Image(), isRed) {
		t.Fatal("valid image should be painted red")
	}
	// 预置旧高清块、预览缓存与取色锁定历史，验证失败收尾会释放它们。
	c.AppState.SetTile(solidStore(2, 2, green), domain.Region{X: 0, Y: 0, W: 2, H: 2})
	c.previews[valid] = solidStore(1, 1, green)
	c.locked = []domain.Picked{{R: 255, G: 0, B: 0}}
	c.hasPick = true
	c.HasPick.Set(true)
	vw, vh := c.State.Peek().ViewW, c.State.Peek().ViewH

	if err := c.Load(bad); err == nil {
		t.Fatal("corrupt png should fail to load")
	}
	if c.LoadErr.Peek() == "" {
		t.Fatal("LoadErr should record the failure reason")
	}
	if c.Path != bad {
		t.Errorf("Path after failure = %q, want %q", c.Path, bad)
	}
	if c.FileLbl.Peek() != filepath.Base(bad) {
		t.Errorf("FileLbl after failure = %q, want %q", c.FileLbl.Peek(), filepath.Base(bad))
	}
	if c.rgba != nil || c.baseStore != nil || c.bm != nil || c.baseBmp != nil {
		t.Errorf("old image should be released: rgba=%v base=%v bm=%v baseBmp=%v", c.rgba, c.baseStore, c.bm, c.baseBmp)
	}
	if !c.tileRegion.Empty() || c.tileStore != nil || c.tileBmp != nil || c.tileLoadedPath != "" {
		t.Errorf("old tile should be cleared: region=%+v store=%v bmp=%v path=%q", c.tileRegion, c.tileStore, c.tileBmp, c.tileLoadedPath)
	}
	if len(c.previews) != 0 || len(c.previewLoading) != 0 {
		t.Errorf("old previews should be cleared, got %d/%d", len(c.previews), len(c.previewLoading))
	}
	if c.AppState.minimap != nil || c.minimapPath != "" {
		t.Errorf("minimap should be released: bmp=%v path=%q", c.AppState.minimap, c.minimapPath)
	}
	if c.hasPick || c.HasPick.Peek() || len(c.locked) != 0 {
		t.Errorf("pick state should be cleared: hasPick=%v signal=%v locked=%d", c.hasPick, c.HasPick.Peek(), len(c.locked))
	}
	if _, ok := c.pickAt(10, 10); ok {
		t.Error("pickAt should fail without pixels")
	}
	if _, ok := c.pickSource(8, 8); ok {
		t.Error("pickSource should fail without pixels")
	}
	if st := c.State.Peek(); st.ImgW != vw || st.ImgH != vh {
		t.Errorf("view state should reset to viewport placeholder %vx%v, got %vx%v", vw, vh, st.ImgW, st.ImgH)
	}
	reason := c.LoadErr.Peek()
	if c.NoticeLbl.Peek() != reason {
		t.Errorf("NoticeLbl = %q, want reason %q", c.NoticeLbl.Peek(), reason)
	}
	tt.Frame()
	if !tt.HasText("无法显示这张图片") {
		t.Errorf("error panel title missing, texts=%q", tt.Texts())
	}
	if !tt.HasText(reason) {
		t.Errorf("error panel reason %q missing, texts=%q", reason, tt.Texts())
	}
	if hasColor(tt.Image(), isRed) {
		t.Error("old red image should no longer be painted under the error panel")
	}

	// 恢复：再加载有效 PNG，错误面板消失，像素与取色恢复。
	if err := c.Load(valid); err != nil {
		t.Fatalf("reload valid png: %v", err)
	}
	tt.Frame()
	if c.LoadErr.Peek() != "" {
		t.Errorf("LoadErr after recovery = %q, want empty", c.LoadErr.Peek())
	}
	if tt.HasText("无法显示这张图片") {
		t.Errorf("error panel should disappear after recovery, texts=%q", tt.Texts())
	}
	if !hasColor(tt.Image(), isRed) {
		t.Error("valid image should be painted again after recovery")
	}
	if p, ok := c.pickSource(8, 8); !ok || p.Hex() != "#FF0000" {
		t.Errorf("pick after recovery = %+v ok=%v, want #FF0000", p, ok)
	}
}

// LoadPaged 异步失败：先由预取预览顶上的旧图也会在失败时清掉，
// 之后用 LoadPaged 加载有效图恢复。
func TestErrorPanelOnLoadPagedFailureAndRecovery(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	valid := writeNamedPNG(t, dir, "ok.png", 16, 16, red)
	bad := writeCorruptPNG(t, dir, "bad.png")

	c := NewControllerForTest(400, 300)
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	if err := c.Load(valid); err != nil {
		t.Fatalf("load valid png: %v", err)
	}
	tt.Frame()
	if !hasColor(tt.Image(), isRed) {
		t.Fatal("valid image should be painted red")
	}

	// 给坏路径放一张绿色预览：LoadPaged 先 showPreview 占位，随后解码失败。
	c.previews[bad] = solidStore(2, 2, green)
	c.LoadPaged(bad)
	waitROI(t, q, func() bool { return c.LoadErr.Peek() != "" })

	if c.Path != bad {
		t.Errorf("Path after failed LoadPaged = %q, want %q", c.Path, bad)
	}
	if c.FileLbl.Peek() != filepath.Base(bad) {
		t.Errorf("FileLbl after failed LoadPaged = %q, want %q", c.FileLbl.Peek(), filepath.Base(bad))
	}
	if c.rgba != nil || c.baseStore != nil || c.bm != nil || c.baseBmp != nil {
		t.Error("preview/old image should be released after failed LoadPaged")
	}
	if len(c.previews) != 0 || len(c.previewLoading) != 0 {
		t.Errorf("previews should be cleared after failed LoadPaged, got %d/%d", len(c.previews), len(c.previewLoading))
	}
	if !c.tileRegion.Empty() || c.tileStore != nil || c.tileBmp != nil || c.tileLoadedPath != "" {
		t.Error("tile state should be cleared after failed LoadPaged")
	}
	if _, ok := c.pickSource(0, 0); ok {
		t.Error("pickSource should fail after failed LoadPaged")
	}
	tt.Frame()
	if !tt.HasText("无法显示这张图片") || !tt.HasText(c.LoadErr.Peek()) {
		t.Errorf("error panel texts missing after failed LoadPaged, texts=%q", tt.Texts())
	}
	if hasColor(tt.Image(), isRed) || hasColor(tt.Image(), isGreen) {
		t.Error("old image/preview should not be painted under the error panel")
	}

	// 恢复：LoadPaged 有效图，错误面板消失、画面与取色回来。
	c.LoadPaged(valid)
	waitROI(t, q, func() bool {
		return c.LoadErr.Peek() == "" && c.rgba != nil && !c.Loading.Peek()
	})
	tt.Frame()
	if c.LoadErr.Peek() != "" {
		t.Errorf("LoadErr after LoadPaged recovery = %q, want empty", c.LoadErr.Peek())
	}
	if tt.HasText("无法显示这张图片") {
		t.Errorf("error panel should disappear after LoadPaged recovery, texts=%q", tt.Texts())
	}
	if !hasColor(tt.Image(), isRed) {
		t.Error("valid image should be painted after LoadPaged recovery")
	}
	if p, ok := c.pickSource(8, 8); !ok || p.Hex() != "#FF0000" {
		t.Errorf("pick after LoadPaged recovery = %+v ok=%v, want #FF0000", p, ok)
	}
}

// LoadAsync 异步失败与恢复：错误经 postUpdate 回主线程后走统一收尾。
func TestErrorPanelOnLoadAsyncFailureAndRecovery(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	valid := writeNamedPNG(t, dir, "ok.png", 16, 16, red)
	bad := writeCorruptPNG(t, dir, "bad.png")

	c := NewControllerForTest(400, 300)
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	if err := c.Load(valid); err != nil {
		t.Fatalf("load valid png: %v", err)
	}
	tt.Frame()

	c.LoadAsync(bad)
	waitROI(t, q, func() bool { return c.LoadErr.Peek() != "" })
	if c.Loading.Peek() {
		t.Error("Loading should be false after LoadAsync failure")
	}
	if c.Path != bad {
		t.Errorf("Path after failed LoadAsync = %q, want %q", c.Path, bad)
	}
	if c.FileLbl.Peek() != filepath.Base(bad) {
		t.Errorf("FileLbl after failed LoadAsync = %q, want %q", c.FileLbl.Peek(), filepath.Base(bad))
	}
	if c.rgba != nil || c.baseStore != nil || c.bm != nil || c.baseBmp != nil {
		t.Error("old image should be released after failed LoadAsync")
	}
	tt.Frame()
	if !tt.HasText("无法显示这张图片") || !tt.HasText(c.LoadErr.Peek()) {
		t.Errorf("error panel texts missing after failed LoadAsync, texts=%q", tt.Texts())
	}
	if hasColor(tt.Image(), isRed) {
		t.Error("old image should not be painted after failed LoadAsync")
	}

	// 恢复：LoadAsync 有效图，错误面板消失。
	c.LoadAsync(valid)
	waitROI(t, q, func() bool {
		return c.LoadErr.Peek() == "" && c.rgba != nil && !c.Loading.Peek()
	})
	tt.Frame()
	if tt.HasText("无法显示这张图片") {
		t.Errorf("error panel should disappear after LoadAsync recovery, texts=%q", tt.Texts())
	}
	if p, ok := c.pickSource(8, 8); !ok || p.Hex() != "#FF0000" {
		t.Errorf("pick after LoadAsync recovery = %+v ok=%v, want #FF0000", p, ok)
	}
}
