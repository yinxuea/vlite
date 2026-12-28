// 截图叠加字幕的纯渲染模块：把当前字幕文本绘制到 RGBA 帧底部居中位置，
// 带半透明黑底与白色文字，使用 Windows 系统字体并支持中文。
// 不依赖 MyGo 或平台 API，方便在后台截图 goroutine 中安全调用。
package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// captionFontPaths 按优先级列出 Windows 系统字体；测试可替换该变量模拟字体缺失。
var captionFontPaths = []string{
	`C:\Windows\Fonts\msyh.ttc`,   // 微软雅黑（支持中文）
	`C:\Windows\Fonts\simhei.ttf`, // 黑体（支持中文）
	`C:\Windows\Fonts\arial.ttf`,
	`C:\Windows\Fonts\segoeui.ttf`,
}

// 字幕底板与文字的配色/间距参数。
const (
	captionBgAlpha = 170
	captionPadding = 8
	captionMinSize = 14
	captionMaxSize = 48
)

var (
	captionFontMu    sync.Mutex
	captionFontCache = make(map[string]*opentype.Font)
)

// captionBackground 是半透明黑底，与已有像素按 source-over 规则混合。
var captionBackground = color.RGBA{R: 0, G: 0, B: 0, A: captionBgAlpha}

// captionTextColor 是字幕白字。
var captionTextColor = color.RGBA{R: 255, G: 255, B: 255, A: 255}

// CaptionStyle 是截图叠加字幕的可选样式（颜色/描边/位置/字号）。
// 零值字段沿用默认白字 + 半透明黑底 + 底部居中。
type CaptionStyle struct {
	Color      *color.RGBA // nil 使用白色
	Background color.RGBA  // 零值使用半透明黑底
	Outline    int         // 描边像素，0..2
	Position   string      // "顶部" / "上移避让" / 其它=底部
	FontSize   int         // 0=按画面宽度自适应
}

// captionColorFromHex 把 "#RRGGBB" 转成烧录字幕颜色；非法时返回 nil。
func captionColorFromHex(hex string) *color.RGBA {
	if len(hex) != 7 || hex[0] != '#' {
		return nil
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return nil
	}
	c := color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
	return &c
}

// DrawCaptionOnImage 把 text（可含多行）绘制到 img 字幕位置。
// img 为 nil 或 text 为空白时直接返回 nil 且不改动像素；找不到可用字体时返回错误，
// 调用方可以忽略叠加、保留原截图。可选 style 控制颜色/描边/位置/字号。
func DrawCaptionOnImage(img *image.RGBA, text string, styles ...CaptionStyle) error {
	if img == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	bounds := img.Bounds()
	if bounds.Empty() {
		return nil
	}
	var st CaptionStyle
	if len(styles) > 0 {
		st = styles[0]
	}
	textColor := captionTextColor
	if st.Color != nil {
		textColor = *st.Color
	}
	bg := st.Background
	if bg == (color.RGBA{}) {
		bg = captionBackground
	}

	fnt, err := loadCaptionFont(captionFontPaths)
	if err != nil {
		return err
	}

	// 字号随画面宽度自适应，72 DPI 下点数即像素数。
	size := max(captionMinSize, min(captionMaxSize, bounds.Dx()/32))
	if st.FontSize > 0 {
		size = max(captionMinSize, min(captionMaxSize, st.FontSize))
	}
	face, err := opentype.NewFace(fnt, &opentype.FaceOptions{
		Size:    float64(size),
		DPI:     72,
		Hinting: xfont.HintingFull,
	})
	if err != nil {
		return fmt.Errorf("创建字幕字体失败: %w", err)
	}
	defer face.Close()

	rawLines := strings.Split(text, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		lines = append(lines, strings.TrimSuffix(line, "\r"))
	}
	layout := computeCaptionLayoutWith(face, lines, bounds, size, st.Position)
	if layout.box.Empty() {
		return nil
	}

	// 先与已有像素做 alpha 混合绘制底板，再绘制描边与文字。
	blendCaptionRect(img, layout.box, bg)
	outline := max(0, min(2, st.Outline))
	strokeColor := color.RGBA{R: 0, G: 0, B: 0, A: 230}
	if outline > 0 {
		d := &xfont.Drawer{Dst: img, Src: image.NewUniform(strokeColor), Face: face}
		for _, off := range [][2]int{{-outline, 0}, {outline, 0}, {0, -outline}, {0, outline},
			{-outline, -outline}, {outline, -outline}, {-outline, outline}, {outline, outline}} {
			for i, line := range layout.lines {
				if line == "" {
					continue
				}
				lineW := d.MeasureString(line).Ceil()
				d.Dot = fixed.P(bounds.Min.X+(bounds.Dx()-lineW)/2+off[0], layout.baseline+i*layout.lineHeight+off[1])
				d.DrawString(line)
			}
		}
	}
	d := &xfont.Drawer{
		Dst:  img,
		Src:  image.NewUniform(textColor),
		Face: face,
	}
	for i, line := range layout.lines {
		if line == "" {
			continue
		}
		lineW := d.MeasureString(line).Ceil()
		d.Dot = fixed.P(bounds.Min.X+(bounds.Dx()-lineW)/2, layout.baseline+i*layout.lineHeight)
		d.DrawString(line)
	}
	return nil
}

// captionLayoutInfo 描述字幕底板与每行基线的位置。
type captionLayoutInfo struct {
	box        image.Rectangle
	lines      []string
	baseline   int
	lineHeight int
}

// computeCaptionLayout 按字体度量与图片尺寸计算底部字幕底板和首行基线。
func computeCaptionLayout(face xfont.Face, lines []string, bounds image.Rectangle, size int) captionLayoutInfo {
	return computeCaptionLayoutWith(face, lines, bounds, size, "")
}

// computeCaptionLayoutWith 支持顶部/上移避让位置，保证底板落在画面内。
func computeCaptionLayoutWith(face xfont.Face, lines []string, bounds image.Rectangle, size int, position string) captionLayoutInfo {
	w, h := bounds.Dx(), bounds.Dy()
	d := &xfont.Drawer{Face: face}
	maxLineW := 0
	for _, line := range lines {
		if lw := d.MeasureString(line).Ceil(); lw > maxLineW {
			maxLineW = lw
		}
	}

	m := face.Metrics()
	ascent := float64(m.Ascent) / 64
	descent := float64(m.Descent) / 64
	if ascent <= 0 {
		ascent = float64(size)
	}
	if descent < 0 {
		descent = 0
	}
	lineHeight := int(math.Ceil(float64(size) * 1.25))
	textH := int(math.Ceil(float64(len(lines)-1)*float64(lineHeight) + ascent + descent))
	boxW := maxLineW + 2*captionPadding
	boxH := textH + 2*captionPadding
	if boxH > h {
		boxH = h
	}

	// 底部留白约为画面高度的 6%，至少 12px；空间不足时向上收敛。
	bottomMargin := max(12, int(math.Round(float64(h)*0.06)))
	if position == "上移避让" {
		bottomMargin += max(24, int(math.Round(float64(h)*0.12)))
	}
	bottom := bounds.Min.Y + h - bottomMargin
	if bottom-boxH < bounds.Min.Y {
		bottom = bounds.Min.Y + boxH
	}
	if position == "顶部" {
		bottom = bounds.Min.Y + max(12, int(math.Round(float64(h)*0.04))) + boxH
		if bottom > bounds.Min.Y+h {
			bottom = bounds.Min.Y + h
		}
	}
	left := bounds.Min.X + (w-boxW)/2
	box := image.Rect(left, bottom-boxH, left+boxW, bottom).Intersect(bounds)

	return captionLayoutInfo{
		box:        box,
		lines:      lines,
		baseline:   box.Min.Y + captionPadding + int(math.Ceil(ascent)),
		lineHeight: lineHeight,
	}
}

// loadCaptionFont 依次尝试候选字体路径，返回解析成功的字体。
// .ttc 字体集合由 Parse 解析会失败，此时回退到 ParseCollection 取第一个字体。
func loadCaptionFont(paths []string) (*opentype.Font, error) {
	var attempts []string
	for _, path := range paths {
		if cached, ok := cachedCaptionFont(path); ok {
			return cached, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			attempts = append(attempts, path+"（读取失败）")
			continue
		}
		fnt, parseErr := opentype.Parse(data)
		if parseErr != nil {
			// 微软雅黑等 TTC 集合需要先按集合解析，再取其中的字体。
			if coll, err := opentype.ParseCollection(data); err == nil && coll.NumFonts() > 0 {
				if first, err := coll.Font(0); err == nil {
					cacheCaptionFont(path, first)
					return first, nil
				}
			}
			attempts = append(attempts, path+"（解析失败）")
			continue
		}
		cacheCaptionFont(path, fnt)
		return fnt, nil
	}
	return nil, fmt.Errorf("找不到可用的字幕字体，已尝试：%s", strings.Join(attempts, "; "))
}

func cachedCaptionFont(path string) (*opentype.Font, bool) {
	captionFontMu.Lock()
	defer captionFontMu.Unlock()
	fnt, ok := captionFontCache[path]
	return fnt, ok
}

func cacheCaptionFont(path string, fnt *opentype.Font) {
	captionFontMu.Lock()
	defer captionFontMu.Unlock()
	captionFontCache[path] = fnt
}

// blendCaptionRect 将非预乘 RGBA 颜色 c 按 source-over 混合到 img 的 rect 区域，
// 保留原图已有像素的色相倾向与正确的 alpha 通道。
func blendCaptionRect(img *image.RGBA, rect image.Rectangle, c color.RGBA) {
	r := rect.Intersect(img.Bounds())
	if r.Empty() {
		return
	}
	srcA := float64(c.A) / 255
	inv := 1 - srcA
	sr, sg, sb := float64(c.R), float64(c.G), float64(c.B)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x++ {
			if off < 0 || off+4 > len(img.Pix) {
				break
			}
			dr := float64(img.Pix[off])
			dg := float64(img.Pix[off+1])
			db := float64(img.Pix[off+2])
			dstA := float64(img.Pix[off+3]) / 255
			outA := srcA + dstA*inv
			if outA <= 0 {
				img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = 0, 0, 0, 0
			} else {
				img.Pix[off] = clampCaptionByte((sr*srcA + dr*dstA*inv) / outA)
				img.Pix[off+1] = clampCaptionByte((sg*srcA + dg*dstA*inv) / outA)
				img.Pix[off+2] = clampCaptionByte((sb*srcA + db*dstA*inv) / outA)
				img.Pix[off+3] = clampCaptionByte(outA * 255)
			}
			off += 4
		}
	}
}

func clampCaptionByte(v float64) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v + 0.5)
}
