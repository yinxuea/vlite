package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

// makeYUV 构造 padd 过的 NV12 或 I420 帧，2×2 亮度块按块填常量；
// blocks 是 2×2 的色度样本格（对应 4×4 像素的四个象限）。
func makeYUV(format ui.YUVFormat, matrix ui.YUVMatrix, full bool, w, h int,
	blocks [4][3]byte, pad int) *ui.YUVImage {
	cellAt := func(cx, cy int) [3]byte {
		if cx < 2 && cy < 2 {
			return blocks[cy*2+cx]
		}
		return blocks[0]
	}
	cw, ch := (w+1)/2, (h+1)/2
	yStride, cStride := w+pad, cw+pad
	if format == ui.NV12 {
		cStride = 2*cw + ((pad + 1) &^ 1)
	}
	yPlane := make([]byte, yStride*h)
	cPlane := make([]byte, cStride*ch)
	for i := range yPlane {
		yPlane[i] = 0xAA // 填充区，不能被读到
	}
	for i := range cPlane {
		cPlane[i] = 0xAA
	}
	for by := range ch {
		for bx := range cw {
			blk := cellAt(bx, by)
			for dy := range 2 {
				for dx := range 2 {
					y, x := by*2+dy, bx*2+dx
					if y < h && x < w {
						yPlane[y*yStride+x] = blk[0]
					}
				}
			}
			if format == ui.NV12 {
				cPlane[by*cStride+2*bx] = blk[1]
				cPlane[by*cStride+2*bx+1] = blk[2]
			} else {
				cPlane[by*cStride+bx] = blk[1]
			}
		}
	}
	img := &ui.YUVImage{
		Format: format, Width: w, Height: h, Matrix: matrix, FullRange: full,
		Planes:  [3][]byte{yPlane, cPlane, cPlane},
		Strides: [3]int{yStride, cStride, cStride},
	}
	if format == ui.I420 {
		vPlane := make([]byte, cStride*ch)
		for i := range vPlane {
			vPlane[i] = 0xAA
		}
		for by := range ch {
			for bx := range cw {
				vPlane[by*cStride+bx] = cellAt(bx, by)[2]
			}
		}
		img.Planes[2] = vPlane
	}
	return img
}

func TestYUVToRGBAKnownColors(t *testing.T) {
	// 白、红、绿、蓝在各自矩阵/范围下的 YCbCr 样本（按 YUVToRGB 逆算）。
	limited601 := [4][3]byte{{235, 128, 128}, {81, 90, 240}, {145, 54, 34}, {41, 240, 110}}
	limited709 := [4][3]byte{{235, 128, 128}, {63, 102, 240}, {173, 42, 26}, {32, 240, 118}}
	limited2020 := [4][3]byte{{235, 128, 128}, {74, 97, 240}, {164, 47, 25}, {29, 240, 119}}
	full601 := [4][3]byte{{255, 128, 128}, {76, 85, 255}, {150, 44, 21}, {29, 255, 107}}
	full709 := [4][3]byte{{255, 128, 128}, {54, 99, 255}, {182, 30, 12}, {18, 255, 116}}
	cases := []struct {
		name   string
		format ui.YUVFormat
		matrix ui.YUVMatrix
		full   bool
		blocks [4][3]byte
	}{
		{"NV12/BT601/limited", ui.NV12, ui.BT601, false, limited601},
		{"I420/BT601/limited", ui.I420, ui.BT601, false, limited601},
		{"NV12/BT709/limited", ui.NV12, ui.BT709, false, limited709},
		{"I420/BT709/limited", ui.I420, ui.BT709, false, limited709},
		{"NV12/BT2020/limited", ui.NV12, ui.BT2020, false, limited2020},
		{"NV12/BT601/full", ui.NV12, ui.BT601, true, full601},
		{"I420/BT709/full", ui.I420, ui.BT709, true, full709},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := makeYUV(tc.format, tc.matrix, tc.full, 8, 8, tc.blocks, 6)
			got := yuvToRGBA(img)
			if got.Bounds() != (image.Rect(0, 0, 8, 8)) {
				t.Fatalf("bounds = %v", got.Bounds())
			}
			want := [4]color.RGBA{
				{255, 255, 255, 255},
				{255, 0, 0, 255},
				{0, 255, 0, 255},
				{0, 0, 255, 255},
			}
			for i, w := range want {
				bx, by := (i%2)*2, (i/2)*2
				for dy := range 2 {
					for dx := range 2 {
						c := got.RGBAAt(bx+dx, by+dy)
						// 8bit YUV 量化带来最多 ±2 的舍入误差。
						if diff(c.R, w.R) > 2 || diff(c.G, w.G) > 2 || diff(c.B, w.B) > 2 || c.A != w.A {
							t.Errorf("block %d at (%d,%d): got %v, want %v (±2)", i, bx+dx, by+dy, c, w)
						}
					}
				}
			}
		})
	}
}

func TestYUVToRGBAMatrixDiffers(t *testing.T) {
	// 同一组 BT.601 的红色样本用 BT.709 解应更红、绿更多（Kr 更小）。
	blocks := [4][3]byte{{81, 90, 240}, {81, 90, 240}, {81, 90, 240}, {81, 90, 240}}
	img601 := makeYUV(ui.NV12, ui.BT601, false, 4, 4, blocks, 0)
	img709 := makeYUV(ui.NV12, ui.BT709, false, 4, 4, blocks, 0)
	c601, c709 := yuvToRGBA(img601).RGBAAt(1, 1), yuvToRGBA(img709).RGBAAt(1, 1)
	if c709.G <= c601.G || c709.R < c601.R {
		t.Errorf("BT.601 %v vs BT.709 %v: matrix coefficients not applied", c601, c709)
	}
}

func diff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func TestYUVToRGBAOddSizeAndInvalid(t *testing.T) {
	// 奇数宽高：色度按 ceil(w/2) / ceil(h/2) 计算，不越界。
	blocks := [4][3]byte{{235, 128, 128}, {235, 128, 128}, {235, 128, 128}, {235, 128, 128}}
	for _, format := range []ui.YUVFormat{ui.NV12, ui.I420} {
		img := makeYUV(format, ui.BT709, false, 5, 3, blocks, 3)
		got := yuvToRGBA(img)
		if got.Bounds() != (image.Rect(0, 0, 5, 3)) {
			t.Fatalf("%d: bounds = %v", format, got.Bounds())
		}
		if got.RGBAAt(4, 2) != (color.RGBA{255, 255, 255, 255}) {
			t.Errorf("%d: odd corner = %v", format, got.RGBAAt(4, 2))
		}
	}
	// 非法输入不 panic，返回空图。
	for _, img := range []*ui.YUVImage{
		nil,
		{Format: ui.NV12, Width: 0, Height: 0},
		{Format: ui.YUVFormat(9), Width: 2, Height: 2, Planes: [3][]byte{make([]byte, 16), make([]byte, 16)}, Strides: [3]int{2, 4}},
		{Format: ui.NV12, Width: 4, Height: 4, Planes: [3][]byte{make([]byte, 2), make([]byte, 2)}, Strides: [3]int{4, 4}},
	} {
		if got := yuvToRGBA(img); got.Bounds().Empty() == false {
			t.Errorf("invalid image %+v returned %v", img, got.Bounds())
		}
	}
}

func TestEncodeFrameToPNG(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	wantFirst := domain.FrameName(dir, "demo", 12.5, fileExists)
	first, err := encodeFrameTo(dir, "demo", 12.5, img)
	if err != nil {
		t.Fatal(err)
	}
	if first != wantFirst || filepath.Base(first) != "demo_00-00-12.png" {
		t.Fatalf("first = %s, want %s", first, wantFirst)
	}
	second, err := encodeFrameTo(dir, "demo", 12.5, img)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(second) != "demo_00-00-12-2.png" {
		t.Fatalf("second = %s, want demo_00-00-12-2.png", filepath.Base(second))
	}
	f, err := os.Open(first)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decoded, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := decoded.At(0, 0).RGBA(); r != 0xffff || g != 0 || b != 0 {
		t.Errorf("decoded pixel = %v", decoded.At(0, 0))
	}
}

func TestEncodeCapturePNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, color.RGBA{0, 128, 255, 255})
		}
	}
	data, err := encodeCapturePNG(img)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty PNG bytes")
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := decoded.At(0, 0).RGBA(); r != 0 || g != 0x8080 || b != 0xffff {
		t.Errorf("decoded pixel = %v", decoded.At(0, 0))
	}
	// 不存在的视频路径：decodeCapturePNG 返回可读错误，不 panic。
	if _, err := decodeCapturePNG(filepath.Join(t.TempDir(), "missing.mp4"), 0); err == nil {
		t.Fatal("expected decode error for missing video")
	}
}

// encodeCapture 按格式编码 PNG/JPEG；JPEG 质量 92，越界格式回落 PNG。
func TestEncodeCaptureFormats(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetRGBA(x, y, color.RGBA{200, 100, 50, 255})
		}
	}
	pngData, err := encodeCapture(img, domain.CaptureFormatPNG)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pngData, mustEncodePNG(t, img)) {
		t.Error("PNG encode should match encodeCapturePNG")
	}
	decodedPNG, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := decodedPNG.At(1, 1).RGBA(); r != 0xc8c8 || g != 0x6464 || b != 0x3232 {
		t.Errorf("PNG pixel = %v", decodedPNG.At(1, 1))
	}

	jpgData, err := encodeCapture(img, domain.CaptureFormatJPEG)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(jpgData, []byte{0xff, 0xd8}) {
		t.Error("JPEG bytes missing SOI marker")
	}
	decodedJPG, err := jpeg.Decode(bytes.NewReader(jpgData))
	if err != nil {
		t.Fatal(err)
	}
	if c := color.RGBAModel.Convert(decodedJPG.At(1, 1)).(color.RGBA); diff(c.R, 200) > 12 || diff(c.G, 100) > 12 || diff(c.B, 50) > 12 {
		t.Errorf("JPEG pixel = %v", c)
	}
	if fallback, err := encodeCapture(img, 99); err != nil || !bytes.Equal(fallback, jpgData) {
		t.Errorf("out-of-range format should clamp to JPEG: %v", err)
	}
	if fallback, err := encodeCapture(img, -1); err != nil || !bytes.Equal(fallback, pngData) {
		t.Errorf("negative format should clamp to PNG: %v", err)
	}
}

func mustEncodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	data, err := encodeCapturePNG(img)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 按 c.prefs 的目录与格式写盘：视频目录 / PNG 与 图片文件夹 / JPEG，重名追加 -2。
func TestWriteCaptureRespectsPrefs(t *testing.T) {
	videoDir := t.TempDir()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	video := filepath.Join(videoDir, "demo.mp4")
	at := 12*time.Second + 500*time.Millisecond
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, color.RGBA{10, 20, 30, 255})
		}
	}
	pngData := mustEncodePNG(t, img)

	c := &Controller{prefs: domain.DefaultPrefs()}
	first, err := writeCapture(video, at, pngData, c.prefs)
	if err != nil {
		t.Fatal(err)
	}
	if first != filepath.Join(videoDir, "demo_00-00-12.png") {
		t.Fatalf("first = %s", first)
	}
	second, err := writeCapture(video, at, pngData, c.prefs)
	if err != nil || second != filepath.Join(videoDir, "demo_00-00-12-2.png") {
		t.Fatalf("second = %s, err = %v", second, err)
	}
	if got, err := os.ReadFile(first); err != nil || !bytes.Equal(got, pngData) {
		t.Errorf("saved PNG content mismatch: %v", err)
	}

	c.prefs.CaptureDir = domain.CaptureDirPictures
	c.prefs.CaptureFormat = domain.CaptureFormatJPEG
	jpgData, err := encodeCaptureJPEG(img)
	if err != nil {
		t.Fatal(err)
	}
	name, err := writeCapture(video, at, jpgData, c.prefs)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "Pictures", "VLite", "demo_00-00-12.jpg")
	if name != want {
		t.Fatalf("JPEG path = %s, want %s", name, want)
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, jpgData) {
		t.Errorf("saved JPEG content mismatch: %v", err)
	}
}

// 复制剪贴板固定 PNG：只提供 image/png，且可以被 png.Decode 解码。
func TestClipboardCaptureStaysPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, color.RGBA{0, 128, 255, 255})
		}
	}
	data := mustEncodePNG(t, img)
	clip := clipboardData(data)
	if formats := clip.Formats(); len(formats) != 1 || formats[0] != transfer.PNG {
		t.Fatalf("clipboard formats = %v, want [image/png]", formats)
	}
	raw, err := clip.Read(transfer.PNG)
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("clipboard PNG bytes mismatch: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	// 剪贴板入口与截图格式无关，且对缺失视频返回可读错误。
	if _, err := clipboardCaptureData(filepath.Join(t.TempDir(), "missing.mp4"), 0, ""); err == nil {
		t.Fatal("expected decode error for missing video")
	}
}

func TestSaveCaptureFailure(t *testing.T) {
	// 不存在的视频路径：不 panic，返回可读错误。
	missing := filepath.Join(t.TempDir(), "missing.mp4")
	_, err := saveCapture(missing, 0)
	if err == nil || !strings.Contains(err.Error(), "missing.mp4") {
		t.Fatalf("saveCapture error = %v", err)
	}
	prefs := domain.DefaultPrefs()
	prefs.CaptureDir = domain.CaptureDirPictures
	prefs.CaptureFormat = domain.CaptureFormatJPEG
	if _, err := saveCaptureToFile(missing, 0, prefs, ""); err == nil || !strings.Contains(err.Error(), "missing.mp4") {
		t.Fatalf("saveCaptureToFile error = %v", err)
	}
	if _, err := (&Controller{prefs: prefs}).saveCapture(missing, 0); err == nil || !strings.Contains(err.Error(), "missing.mp4") {
		t.Fatalf("Controller.saveCapture error = %v", err)
	}
	// 编码失败（目标目录不存在）也不 panic。
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	_, err = encodeFrameTo(filepath.Join(t.TempDir(), "no-such-dir"), "clip", 1, img)
	if err == nil {
		t.Fatal("expected write error")
	}
}

// 截图叠加字幕：PNG/JPEG 都带底部字幕，空白字幕与 nil 图片不改动编码结果。
func TestEncodeCaptureWithCaption(t *testing.T) {
	img := uniformRGBA(640, 360, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	clean, err := encodeCaptureWithCaption(img, domain.CaptureFormatPNG, "")
	if err != nil {
		t.Fatal(err)
	}
	withCaption, err := encodeCaptureWithCaption(img, domain.CaptureFormatPNG, "字幕测试 Hello")
	if err != nil {
		t.Fatal(err)
	}
	if len(withCaption) == len(clean) {
		t.Fatal("带字幕的 PNG 字节数应与原图不同")
	}
	decoded, err := png.Decode(bytes.NewReader(withCaption))
	if err != nil {
		t.Fatal(err)
	}
	box := captionBox(t, img, "字幕测试 Hello")
	dark, bright := 0, 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			r, g, b, _ := decoded.At(x, y).RGBA()
			if r>>8 < 120 && g>>8 < 120 && b>>8 < 120 {
				dark++
			}
			if r>>8 > 200 && g>>8 > 200 && b>>8 > 200 {
				bright++
			}
		}
	}
	if dark == 0 || bright == 0 {
		t.Fatalf("截图未包含字幕底板或文字: dark=%d bright=%d", dark, bright)
	}
	if _, err := encodeCaptureWithCaption(img, domain.CaptureFormatJPEG, "字幕"); err != nil {
		t.Fatalf("JPEG 叠加字幕失败: %v", err)
	}
}

// captionForCapture 遵循字幕开关、BurnSubtitle 偏好与字幕偏移；对缺失字幕返回空串。
func TestCaptionForCapture(t *testing.T) {
	c := &Controller{
		prefs:        domain.DefaultPrefs(),
		subtitleOn:   nil,
		subtitleCues: []domain.SubtitleCue{{Start: 2 * time.Second, End: 4 * time.Second, Text: "第一句"}},
	}
	if got := c.captionForCapture(3 * time.Second); got != "" {
		t.Fatalf("nil subtitleOn: %q", got)
	}
	c.subtitleOn = ui.NewSignal(true)
	if got := c.captionForCapture(3 * time.Second); got != "第一句" {
		t.Fatalf("at 3s: %q", got)
	}
	c.subtitleOffset = 2 * time.Second
	if got := c.captionForCapture(1 * time.Second); got != "第一句" {
		t.Fatalf("offset +2s at 1s: %q", got)
	}
	c.subtitleOffset = -2 * time.Second
	if got := c.captionForCapture(3 * time.Second); got != "" {
		t.Fatalf("offset -2s at 3s: %q", got)
	}
	c.prefs.BurnSubtitle = false
	if got := c.captionForCapture(3 * time.Second); got != "" {
		t.Fatalf("BurnSubtitle=false: %q", got)
	}
}

// 截图成功后的提示条尾部提供「打开截图」「打开截图文件夹」两个按钮，
// 并延长停留时间；普通提示不显示按钮。
func TestCaptureOSDActionButtons(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	c.notice("正在截图…")
	tt.Frame()
	if tt.HasText("打开截图") || tt.HasText("打开截图文件夹") {
		t.Fatal("普通提示不应出现截图操作按钮")
	}

	saved := filepath.Join(t.TempDir(), "demo_00-00-01.png")
	var openedFile, openedDir string
	c.openCapture = func(p string) error { openedFile = p; return nil }
	c.openCaptureDir = func(p string) error { openedDir = p; return nil }
	c.noticeCaptureSaved(saved)
	tt.Frame()
	if !tt.HasText("已保存截图：demo_00-00-01.png") ||
		!tt.HasText("打开截图") || !tt.HasText("打开截图文件夹") {
		t.Fatalf("截图操作按钮缺失: osd=%q texts=%v", c.osd.Get(), tt.Texts())
	}
	items := c.Toasts.Items()
	if len(items) != 2 || items[0].Text != "正在截图…" ||
		items[1].Text != "已保存截图：demo_00-00-01.png" ||
		items[1].Duration != toast.ActionDuration || len(items[1].Actions) != 2 {
		t.Fatalf("通知栈未堆叠或按钮信息有误: %+v", items)
	}

	if err := tt.Click("打开截图"); err != nil || openedFile != saved {
		t.Errorf("打开截图按钮: err=%v opened=%q, want %q", err, openedFile, saved)
	}
	if err := tt.Click("打开截图文件夹"); err != nil || openedDir != saved {
		t.Errorf("打开截图文件夹按钮: err=%v opened=%q, want %q", err, openedDir, saved)
	}

	c.openCaptureDir = func(string) error { return errors.New("explorer 不可用") }
	if err := tt.Click("打开截图文件夹"); err != nil {
		t.Fatalf("点击打开截图文件夹失败: %v", err)
	}
	if got := c.osd.Peek(); got != "无法打开截图文件夹：explorer 不可用" {
		t.Errorf("打开失败提示 = %q", got)
	}
	if items := c.Toasts.Items(); len(items) != 3 || items[2].Text != "无法打开截图文件夹：explorer 不可用" {
		t.Errorf("失败提示应追加而非覆盖成功提示: %+v", items)
	}

	// 新提示继续入栈，旧的成功提示与按钮仍在（仅超出容量 3 时丢弃最旧）。
	c.notice("又一次截图")
	tt.Frame()
	if !tt.HasText("已保存截图：demo_00-00-01.png") || !tt.HasText("打开截图") ||
		!tt.HasText("又一次截图") {
		t.Errorf("新提示不应顶掉旧提示: %v", tt.Texts())
	}
}
