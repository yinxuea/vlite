// WebP 动图逐帧解码：x/image/webp 只解首帧，这里按 WebP 容器规范解析 ANMF 子帧。
// VP8X(10) 给画布尺寸；ANIM(6) 给背景色；ANMF(16 + 子帧数据) 给帧偏移/尺寸/
// 时长(24bit ms)/处置与混合方式，子帧数据是 ALPH? + VP8 或 VP8L 块。
package viewerui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"os"
	"time"

	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

var (
	fccWEBP = riff.FourCC{'W', 'E', 'B', 'P'}
	fccVP8X = riff.FourCC{'V', 'P', '8', 'X'}
	fccANIM = riff.FourCC{'A', 'N', 'I', 'M'}
	fccANMF = riff.FourCC{'A', 'N', 'M', 'F'}
	fccALPH = riff.FourCC{'A', 'L', 'P', 'H'}
	fccVP8  = riff.FourCC{'V', 'P', '8', ' '}
	fccVP8L = riff.FourCC{'V', 'P', '8', 'L'}
)

var errNotAnimatedWebP = errors.New("not an animated WebP")

type webpFrame struct {
	img     *image.RGBA
	delay   time.Duration
	dispose int
}

// decodeAnimatedWebP 逐帧解码动画 WebP，返回至少 2 帧的 RGBA 序列与延迟。
func decodeAnimatedWebP(path string) ([]webpFrame, error) {
	return decodeAnimatedWebPScaled(path, 0, 0)
}

// decodeAnimatedWebPScaled 在解码过程中把每帧合成结果按 outW/outH 收敛（不放大）。
// outW/outH <= 0 时保持画布原尺寸。
func decodeAnimatedWebPScaled(path string, outW, outH int) ([]webpFrame, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	form, rr, err := riff.NewReader(f)
	if err != nil || form != fccWEBP {
		return nil, errNotAnimatedWebP
	}
	var canvasW, canvasH int
	var bg color.RGBA
	var frames []webpFrame
	canvas := image.NewRGBA(image.Rect(0, 0, 1, 1))
	dispose := 0
	for {
		id, n, data, err := rr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch id {
		case fccVP8X:
			if n != 10 {
				return nil, errNotAnimatedWebP
			}
			var buf [10]byte
			if _, err := io.ReadFull(data, buf[:]); err != nil {
				return nil, err
			}
			canvasW = 1 + int(buf[4]) | int(buf[5])<<8 | int(buf[6])<<16
			canvasH = 1 + int(buf[7]) | int(buf[8])<<8 | int(buf[9])<<16
			if canvasW <= 0 || canvasH <= 0 || canvasW > 16384 || canvasH > 16384 {
				return nil, errors.New("invalid WebP canvas size")
			}
			canvas = image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
			draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
		case fccANIM:
			if n != 6 {
				return nil, errNotAnimatedWebP
			}
			var buf [6]byte
			if _, err := io.ReadFull(data, buf[:]); err != nil {
				return nil, err
			}
			// 背景色是 BGRA 顺序（WebP 规范 ANIM 背景色字段）。
			bg = color.RGBA{R: buf[2], G: buf[1], B: buf[0], A: buf[3]}
			if canvas.Bounds().Dx() > 0 {
				draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
			}
		case fccANMF:
			if canvasW == 0 || canvasH == 0 || n < 16 {
				continue
			}
			frame, err := readWebPFrameScaled(data, n-16, canvas, bg, canvasW, canvasH, dispose, outW, outH)
			if err != nil {
				return nil, err
			}
			frames = append(frames, frame)
			dispose = frame.dispose
		}
	}
	if len(frames) < 2 {
		return nil, errNotAnimatedWebP
	}
	return frames, nil
}

// parseWebPFrameFlags 解析 ANMF 标志字节：bit0 保留，bits1-2 处置方式，
// bit3 blending（0=alpha 混合，1=不混合直接覆盖）。
func parseWebPFrameFlags(flags byte) (dispose int, blend bool) {
	return int((flags >> 1) & 3), (flags & 0x08) == 0
}

// readWebPFrame 读一个 ANMF 块，解码子帧并合成进画布，返回当前帧的快照（原尺寸）。
func readWebPFrame(r io.Reader, payloadLen uint32, canvas *image.RGBA, bg color.RGBA,
	canvasW, canvasH, prevDispose int) (webpFrame, error) {
	return readWebPFrameScaled(r, payloadLen, canvas, bg, canvasW, canvasH, prevDispose, 0, 0)
}

// readWebPFrameScaled 在 readWebPFrame 基础上把快照按 outW/outH 收敛（不放大）。
// 画布仍按原始分辨率合成以保留处置语义。
func readWebPFrameScaled(r io.Reader, payloadLen uint32, canvas *image.RGBA, bg color.RGBA,
	canvasW, canvasH, prevDispose int, outW, outH int) (webpFrame, error) {
	var out webpFrame
	var hdr [16]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return out, err
	}
	x := uint32(hdr[0]) | uint32(hdr[1])<<8 | uint32(hdr[2])<<16
	y := uint32(hdr[3]) | uint32(hdr[4])<<8 | uint32(hdr[5])<<16
	w := uint32(1 + (uint32(hdr[6]) | uint32(hdr[7])<<8 | uint32(hdr[8])<<16))
	h := uint32(1 + (uint32(hdr[9]) | uint32(hdr[10])<<8 | uint32(hdr[11])<<16))
	delay := time.Duration(uint32(hdr[12])|uint32(hdr[13])<<8|uint32(hdr[14])<<16) * time.Millisecond
	dispose, blend := parseWebPFrameFlags(hdr[15])
	out.dispose = dispose

	// 按上一帧的处置方式处理画布：dispose=2 恢复背景。
	if prevDispose == 2 {
		draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(payloadLen)))
	if err != nil {
		return out, err
	}
	// 子帧数据是直接的块序列（ALPH? + VP8 / VP8L），没有 RIFF 外壳；
	// 补一个 RIFF/WEBP 头后交给 riff 解析器逐块读（含偶数字节对齐）。
	var riffData []byte
	riffData = append(riffData, []byte("RIFF")...)
	var total [4]byte
	total[0] = byte(len(data) + 4)
	total[1] = byte((len(data) + 4) >> 8)
	total[2] = byte((len(data) + 4) >> 16)
	total[3] = byte((len(data) + 4) >> 24)
	riffData = append(riffData, total[:]...)
	riffData = append(riffData, []byte("WEBP")...)
	riffData = append(riffData, data...)
	subForm, sub, err := riff.NewReader(bytes.NewReader(riffData))
	if err != nil || subForm != fccWEBP {
		return out, errNotAnimatedWebP
	}
	var alpha []byte
	var alphaStride int
	var img image.Image
	for {
		cid, _, cd, err := sub.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		switch cid {
		case fccALPH:
			alpha, alphaStride, err = readWebPAlpha(cd, w, h)
			if err != nil {
				return out, err
			}
		case fccVP8:
			buf, err := io.ReadAll(cd)
			if err != nil {
				return out, err
			}
			d := vp8.NewDecoder()
			d.Init(bytes.NewReader(buf), len(buf))
			if _, err := d.DecodeFrameHeader(); err != nil {
				return out, err
			}
			ycc, err := d.DecodeFrame()
			if err != nil {
				return out, err
			}
			if alpha != nil && len(alpha) == int(w*h) {
				img = attachAlpha(ycc, alpha, alphaStride)
			} else {
				img = ycc
			}
		case fccVP8L:
			img, err = vp8l.Decode(cd)
			if err != nil {
				return out, err
			}
		}
	}
	if img == nil {
		return out, errNotAnimatedWebP
	}
	iw, ih := img.Bounds().Dx(), img.Bounds().Dy()
	if x+uint32(iw) > uint32(canvasW) || y+uint32(ih) > uint32(canvasH) {
		return out, errors.New("WebP frame exceeds canvas")
	}
	rect := image.Rect(int(x), int(y), int(x)+iw, int(y)+ih)
	if blend {
		draw.Draw(canvas, rect, img, img.Bounds().Min, draw.Over)
	} else {
		draw.Draw(canvas, rect, img, img.Bounds().Min, draw.Src)
	}
	out.img = scaleAnimationFrame(cloneRGBA(canvas), outW, outH)
	out.delay = domain.FrameDelay(delay)
	return out, nil
}

// readWebPAlpha 解析 ALPH 块（压缩方式 0 原始 / 1 VP8L）。
func readWebPAlpha(r io.Reader, w, h uint32) ([]byte, int, error) {
	var head [1]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, 0, err
	}
	compression := head[0] & 0x03
	stride := int(w)
	if compression == 0 {
		buf := make([]byte, stride*int(h))
		_, err := io.ReadFull(r, buf)
		return buf, stride, err
	}
	rest, err := io.ReadAll(r)
	if err != nil {
		return nil, 0, err
	}
	// 压缩 alpha：合成 5 字节 VP8L 头（宽/高/alphaIsUsed=0/version=0）后交给 vp8l.Decode，
	// 与 x/image/webp decode.go 的 readAlpha 一致；再应用 ALPH 的 row filter。
	if w > 0x4000 || h > 0x4000 {
		return nil, 0, errors.New("webp: invalid alpha size")
	}
	wm, hm := w-1, h-1
	img, err := vp8l.Decode(bytes.NewReader(append([]byte{
		0x2f,
		byte(wm),
		byte(wm>>8) | byte(hm<<6),
		byte(hm >> 2),
		byte(hm >> 10),
	}, rest...)))
	if err != nil {
		return nil, 0, err
	}
	pix := img.(*image.NRGBA).Pix
	buf := make([]byte, stride*int(h))
	for i := range buf {
		buf[i] = pix[4*i+1] // 绿色通道即 alpha
	}
	unfilterWebPAlpha(buf, stride, (head[0]>>2)&0x03)
	return buf, stride, nil
}

// unfilterWebPAlpha 应用 ALPH 块的行预测滤波（0=无，1=水平，2=垂直，3=梯度），
// 与 x/image/webp unfilterAlpha 一致。
func unfilterWebPAlpha(alpha []byte, stride int, filter byte) {
	if stride <= 0 || len(alpha) == 0 {
		return
	}
	switch filter {
	case 1: // 水平
		for i := 1; i < stride; i++ {
			alpha[i] += alpha[i-1]
		}
		for i := stride; i < len(alpha); i += stride {
			alpha[i] += alpha[i-stride]
			for j := 1; j < stride; j++ {
				alpha[i+j] += alpha[i+j-1]
			}
		}
	case 2: // 垂直：首行等价于水平滤波
		for i := 1; i < stride; i++ {
			alpha[i] += alpha[i-1]
		}
		for i := stride; i < len(alpha); i++ {
			alpha[i] += alpha[i-stride]
		}
	case 3: // 梯度：首行水平，首列垂直，内部三点预测
		for i := 1; i < stride; i++ {
			alpha[i] += alpha[i-1]
		}
		for i := stride; i < len(alpha); i += stride {
			alpha[i] += alpha[i-stride]
			for j := 1; j < stride; j++ {
				c := int(alpha[i+j-stride-1])
				b := int(alpha[i+j-stride])
				a := int(alpha[i+j-1])
				x := a + b - c
				alpha[i+j] += uint8(clampByte(x))
			}
		}
	}
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// attachAlpha 把 ALPH 的 alpha 通道附加到 VP8 的 YCbCr 帧上。
func attachAlpha(ycc *image.YCbCr, alpha []byte, stride int) image.Image {
	b := ycc.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			r, g, bl := color.YCbCrToRGB(ycc.Y[ycc.YOffset(xx+b.Min.X, yy+b.Min.Y)],
				ycc.Cb[ycc.COffset(xx+b.Min.X, yy+b.Min.Y)],
				ycc.Cr[ycc.COffset(xx+b.Min.X, yy+b.Min.Y)])
			idx := yy*stride + xx
			a := uint8(255)
			if idx < len(alpha) {
				a = alpha[idx]
			}
			out.SetNRGBA(xx, yy, color.NRGBA{R: r, G: g, B: bl, A: a})
		}
	}
	return out
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func startWebPAnimation(path string, runOnUI func(func()), onFrame func(*domain.RGBAStore, int, int), outW, outH int) *Animation {
	a := &Animation{stop: make(chan struct{}), onFrame: onFrame, runOnUI: runOnUI}
	go func() {
		frames, err := decodeAnimatedWebPScaled(path, outW, outH)
		if err != nil || len(frames) < 2 || stopped(a.stop) {
			return
		}
		rgba := make([]*image.RGBA, len(frames))
		delays := make([]int, len(frames))
		for i, f := range frames {
			if stopped(a.stop) {
				return
			}
			rgba[i] = f.img
			delays[i] = int(f.delay / time.Millisecond)
		}
		if stopped(a.stop) {
			return
		}
		a.run(rgba, delays)
	}()
	return a
}
