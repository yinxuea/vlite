package ui

import (
	"bytes"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// withCaptionFontPaths 临时替换字体候选列表，测试结束后恢复。
func withCaptionFontPaths(t *testing.T, paths []string) {
	t.Helper()
	orig := captionFontPaths
	captionFontPaths = paths
	t.Cleanup(func() { captionFontPaths = orig })
}

// uniformRGBA 构造指定尺寸、单一颜色的 RGBA 图片。
func uniformRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// captionBox 用与实现相同的布局逻辑取得底板矩形，便于采样检查。
func captionBox(t *testing.T, img *image.RGBA, text string) image.Rectangle {
	t.Helper()
	fnt, err := loadCaptionFont(captionFontPaths)
	if err != nil {
		t.Fatalf("加载字体失败: %v", err)
	}
	size := max(captionMinSize, min(captionMaxSize, img.Bounds().Dx()/32))
	face, err := opentype.NewFace(fnt, &opentype.FaceOptions{
		Size: float64(size), DPI: 72, Hinting: xfont.HintingFull,
	})
	if err != nil {
		t.Fatalf("创建字体失败: %v", err)
	}
	defer face.Close()
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return computeCaptionLayout(face, lines, img.Bounds(), size).box
}

// TestDrawCaptionOnImageEmptyAndNil 验证空文本与 nil 图片不改动任何像素。
func TestDrawCaptionOnImageEmptyAndNil(t *testing.T) {
	if err := DrawCaptionOnImage(nil, "hello"); err != nil {
		t.Fatalf("nil 图片应返回 nil，实际: %v", err)
	}
	orig := uniformRGBA(320, 180, color.RGBA{R: 120, G: 130, B: 140, A: 255})
	before := bytes.Clone(orig.Pix)
	for _, text := range []string{"", "   ", "\n\t\n"} {
		if err := DrawCaptionOnImage(orig, text); err != nil {
			t.Fatalf("空白文本 %q 应返回 nil，实际: %v", text, err)
		}
		if !bytes.Equal(orig.Pix, before) {
			t.Fatalf("空白文本 %q 改动了像素", text)
		}
	}
}

// TestDrawCaptionOnImageEnglishAndChinese 验证单行英文与多行中文在底部居中绘制，
// 且只影响底部区域、文字确实被光栅化。
func TestDrawCaptionOnImageEnglishAndChinese(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"单行英文", "Hello, vlite!"},
		{"多行中文", "第一句字幕\n第二句含中文与 English\n第三行收尾"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := uniformRGBA(640, 360, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			before := bytes.Clone(img.Pix)
			if err := DrawCaptionOnImage(img, tc.text); err != nil {
				t.Fatalf("绘制字幕失败: %v", err)
			}
			box := captionBox(t, img, tc.text)
			if box.Empty() || box.Dy() <= 0 {
				t.Fatalf("字幕底板为空: %v", box)
			}
			// 顶部区域不应受影响。
			for y := 0; y < box.Min.Y; y++ {
				if !bytes.Equal(img.Pix[y*img.Stride:(y+1)*img.Stride], before[y*img.Stride:(y+1)*img.Stride]) {
					t.Fatalf("字幕绘制影响到了 y=%d 的非底部区域", y)
				}
			}
			// 底板内应出现被压暗的半透明黑底和被绘制的白色文字像素。
			dark, bright := 0, 0
			for y := box.Min.Y; y < box.Max.Y; y++ {
				for x := box.Min.X; x < box.Max.X; x++ {
					r, g, b, a := img.At(x, y).RGBA()
					if a == 0xffff && r>>8 < 120 && g>>8 < 120 && b>>8 < 120 {
						dark++
					}
					if r>>8 > 200 && g>>8 > 200 && b>>8 > 200 {
						bright++
					}
				}
			}
			if dark == 0 {
				t.Fatal("未绘制半透明黑底")
			}
			if bright == 0 {
				t.Fatal("未绘制白色文字像素")
			}
			// 底板应水平居中（允许 1px 取整误差）。
			center := (box.Min.X + box.Max.X) / 2
			if absInt(center-320) > 1 {
				t.Fatalf("字幕底板未居中: center=%d, box=%v", center, box)
			}
		})
	}
}

// TestDrawCaptionOnImageAlphaBlend 验证半透明黑底与已有像素正确 alpha 合成。
func TestDrawCaptionOnImageAlphaBlend(t *testing.T) {
	bg := color.RGBA{R: 240, G: 200, B: 160, A: 255}
	img := uniformRGBA(640, 360, bg)
	text := "Alpha Blend"
	if err := DrawCaptionOnImage(img, text); err != nil {
		t.Fatalf("绘制字幕失败: %v", err)
	}
	box := captionBox(t, img, text)
	// 取底板左上内边距中的像素，避开文字笔画。
	got := img.RGBAAt(box.Min.X+2, box.Min.Y+2)
	wantR := clampCaptionByte(float64(bg.R) * (255 - captionBgAlpha) / 255)
	wantG := clampCaptionByte(float64(bg.G) * (255 - captionBgAlpha) / 255)
	wantB := clampCaptionByte(float64(bg.B) * (255 - captionBgAlpha) / 255)
	if got.A != 255 {
		t.Fatalf("不透明底图合成后 alpha 应仍为 255，实际 %d", got.A)
	}
	if got.R != wantR || got.G != wantG || got.B != wantB {
		t.Fatalf("alpha 混合结果不符: got=%v, want=(%d,%d,%d,255)", got, wantR, wantG, wantB)
	}
	if got.R <= got.G || got.G <= got.B {
		t.Fatalf("混合后应保留原色倾向（R>G>B），实际 %v", got)
	}
	if got.R == 0 && got.G == 0 && got.B == 0 {
		t.Fatal("黑底不应直接覆盖为纯黑")
	}

	// 对半透明像素，source-over 应提高 alpha 且不溢出。
	semi := image.NewRGBA(image.Rect(0, 0, 640, 360))
	semiPixel := color.RGBA{R: 200, G: 100, B: 50, A: 128}
	for y := 0; y < 360; y++ {
		for x := 0; x < 640; x++ {
			semi.SetRGBA(x, y, semiPixel)
		}
	}
	if err := DrawCaptionOnImage(semi, text); err != nil {
		t.Fatalf("绘制字幕失败: %v", err)
	}
	gotSemi := semi.RGBAAt(box.Min.X+2, box.Min.Y+2)
	if gotSemi.A <= semiPixel.A || gotSemi.A > 255 {
		t.Fatalf("半透明底图像素 alpha 合成异常: %v", gotSemi)
	}
	if gotSemi.R >= semiPixel.R || gotSemi.G >= semiPixel.G || gotSemi.B >= semiPixel.B {
		t.Fatalf("半透明底图色值应被压暗: before=%v, after=%v", semiPixel, gotSemi)
	}
}

// TestDrawCaptionOnImageMissingFont 验证字体缺失时返回可读错误且不 panic、不改动图片。
func TestDrawCaptionOnImageMissingFont(t *testing.T) {
	withCaptionFontPaths(t, []string{filepath.Join(t.TempDir(), "no-such-font.ttf")})
	img := uniformRGBA(320, 180, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	before := bytes.Clone(img.Pix)
	err := DrawCaptionOnImage(img, "字幕测试")
	if err == nil {
		t.Fatal("字体缺失时应返回错误")
	}
	if !strings.Contains(err.Error(), "字体") {
		t.Fatalf("错误信息应可读并包含字体提示，实际: %v", err)
	}
	if !bytes.Equal(img.Pix, before) {
		t.Fatal("字体缺失时不应改动图片像素")
	}
}

// TestDrawCaptionOnImageSmallCanvas 验证小画布与超长文本下底板收敛在画面内且不 panic。
func TestDrawCaptionOnImageSmallCanvas(t *testing.T) {
	img := uniformRGBA(48, 32, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	text := "很长的字幕内容\n第二行也很长很长\n第三行"
	if err := DrawCaptionOnImage(img, text); err != nil {
		t.Fatalf("小画布绘制失败: %v", err)
	}
	box := captionBox(t, img, text)
	if !box.In(img.Bounds()) {
		t.Fatalf("字幕底板超出画面: box=%v, bounds=%v", box, img.Bounds())
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
