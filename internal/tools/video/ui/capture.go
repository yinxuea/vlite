// 视频截图：用 MyGo 的 video.Reader 解当前时刻帧，YUV420/NV12 转 RGBA 后按偏好
// 编码 PNG/JPEG 落在指定目录（Ctrl+C 复制画面仍固定 PNG）。解码与写盘都在后台
// goroutine，完成后回主线程提示。
package ui

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	videoreader "github.com/egoist/mygo/ui/video"

	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// captureMaxWidth / captureMaxHeight 限制 Reader 输出的边长，避免 4K 视频截图占用过多内存。
const (
	captureMaxWidth  = 1920
	captureMaxHeight = 1080
)

// captureFrame 截取当前播放位置的帧，按 c.prefs 的保存位置与格式落盘。
// 偏好与字幕样式在主线程取快照后交给后台 goroutine，避免与设置页并发读写。
func (c *Controller) captureFrame() {
	if c.Player == nil || c.Path == "" {
		c.notice("没有可截图的画面")
		return
	}
	at := c.Player.Position()
	if at < 0 {
		at = 0
	}
	path, duration := c.Path, at
	caption := c.captionForCapture(at)
	prefs, style := c.prefs, c.CaptionStyle()
	c.notice("正在截图…")
	go func() {
		saved, err := saveCaptureToFile(path, duration, prefs, caption, style)
		mygo.RunOnMain(func() {
			if c.disposed {
				return
			}
			if err == nil {
				c.noticeCaptureSaved(saved)
			} else {
				c.notice("截图失败：" + err.Error())
			}
		})
	}()
}

// copyFrameToClipboard 解当前播放位置的帧并编码为 PNG 写入系统剪贴板（Ctrl+C）。
func (c *Controller) copyFrameToClipboard() {
	if c.Player == nil || c.Path == "" {
		c.notice("没有可复制的画面")
		return
	}
	at := c.Player.Position()
	if at < 0 {
		at = 0
	}
	path, duration := c.Path, at
	caption := c.captionForCapture(at)
	style := c.CaptionStyle()
	c.notice("正在复制画面…")
	go func() {
		data, err := clipboardCaptureData(path, duration, caption, style)
		msg := "已复制当前画面到剪贴板"
		if err != nil {
			msg = "复制画面失败：" + err.Error()
		}
		mygo.RunOnMain(func() {
			if c.disposed {
				return
			}
			if err == nil {
				err = mygo.Clipboard.Write(clipboardData(data))
				if err != nil {
					msg = "复制画面失败：" + err.Error()
				}
			}
			c.notice(msg)
		})
	}()
}

// captionForCapture 按当前字幕开关、字幕偏移与 BurnSubtitle 偏好计算要叠加到截图的字幕文本。
// 必须在主线程调用（读取字幕信号），随后把纯字符串交给后台解码 goroutine。
func (c *Controller) captionForCapture(at time.Duration) string {
	if !c.prefs.BurnSubtitle || c.subtitleOn == nil || !c.subtitleOn.Get() || len(c.subtitleCues) == 0 {
		return ""
	}
	query := at + c.subtitleOffset
	if query < 0 {
		query = 0
	}
	return domain.SubtitleAt(c.subtitleCues, query)
}

// firstCaption 从可选变参里取出字幕文本；兼容无字幕参数的既有调用点。
func firstCaption(caption []string) string {
	if len(caption) > 0 {
		return caption[0]
	}
	return ""
}

// clipboardCaptureData 固定用 PNG 解码当前帧，不受截图格式设置影响（剪贴板兼容性最好）。
func clipboardCaptureData(path string, at time.Duration, caption string, styles ...CaptionStyle) ([]byte, error) {
	var st CaptionStyle
	if len(styles) > 0 {
		st = styles[0]
	}
	return decodeCaptureStyled(path, at, domain.CaptureFormatPNG, caption, st)
}

// clipboardData 把 PNG 字节包装成系统剪贴板数据。
func clipboardData(data []byte) transfer.Data {
	return transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data)))
}

// decodeCapture 在后台打开 Reader、解 at 时刻的帧并按 format 编码成图片字节。
func decodeCapture(path string, at time.Duration, format int, caption ...string) ([]byte, error) {
	return decodeCaptureStyled(path, at, format, firstCaption(caption), CaptionStyle{})
}

// decodeCaptureStyled 与 decodeCapture 相同，但按 style 叠加字幕颜色/描边/位置。
func decodeCaptureStyled(path string, at time.Duration, format int, caption string, style CaptionStyle) ([]byte, error) {
	r, err := videoreader.NewReader(path, videoreader.ReaderOptions{
		MaxWidth: captureMaxWidth, MaxHeight: captureMaxHeight,
	})
	if err != nil {
		return nil, err
	}
	defer r.Close()

	yuv, _, err := r.Frame(at)
	if err != nil {
		return nil, err
	}
	if yuv == nil {
		return nil, errors.New("解码器没有返回画面帧")
	}
	return encodeCaptureWithCaption(yuvToRGBA(yuv), format, caption, style)
}

// decodeCapturePNG 固定编码 PNG，供剪贴板复用（不受截图格式设置影响）。
func decodeCapturePNG(path string, at time.Duration, caption ...string) ([]byte, error) {
	return decodeCapture(path, at, domain.CaptureFormatPNG, caption...)
}

// encodeCaptureWithCaption 在编码前按样式叠加字幕；字体缺失等异常不阻断截图，保留干净画面。
func encodeCaptureWithCaption(img image.Image, format int, caption string, styles ...CaptionStyle) ([]byte, error) {
	if strings.TrimSpace(caption) != "" {
		rgba, ok := img.(*image.RGBA)
		if !ok {
			b := img.Bounds()
			rgba = image.NewRGBA(b)
			draw.Draw(rgba, b, img, b.Min, draw.Src)
		}
		var st CaptionStyle
		if len(styles) > 0 {
			st = styles[0]
		}
		_ = DrawCaptionOnImage(rgba, caption, st)
		img = rgba
	}
	return encodeCapture(img, format)
}

// encodeCapture 按 format 把 RGBA 帧编码成 PNG 或 JPEG 字节。
func encodeCapture(img image.Image, format int) ([]byte, error) {
	if domain.ClampCaptureFormat(format) == domain.CaptureFormatJPEG {
		return encodeCaptureJPEG(img)
	}
	return encodeCapturePNG(img)
}

// encodeCapturePNG 把 RGBA 帧编码成 PNG 字节，供存盘与剪贴板复用。
func encodeCapturePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeCaptureJPEG 把 RGBA 帧编码成质量 92 的 JPEG 字节。
func encodeCaptureJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: domain.CaptureJPEGQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// saveCapture 按默认偏好（视频目录 / PNG）解帧并落盘，保留既有调用签名。
func saveCapture(path string, at time.Duration) (string, error) {
	return saveCaptureToFile(path, at, domain.DefaultPrefs(), "")
}

// saveCapture 方法读取 c.prefs 的目标目录与格式，解当前帧并落盘，返回最终路径。
func (c *Controller) saveCapture(path string, at time.Duration, caption ...string) (string, error) {
	return saveCaptureToFile(path, at, c.prefs, firstCaption(caption), c.CaptionStyle())
}

// saveCaptureToFile 依据 prefs 的保存位置与格式解帧编码并落盘，自动创建目标目录。
func saveCaptureToFile(path string, at time.Duration, prefs domain.VideoPrefs, caption string, styles ...CaptionStyle) (string, error) {
	var style CaptionStyle
	if len(styles) > 0 {
		style = styles[0]
	}
	data, err := decodeCaptureStyled(path, at, prefs.CaptureFormat, caption, style)
	if err != nil {
		return "", err
	}
	return writeCapture(path, at, data, prefs)
}

// writeCapture 按 prefs 选目录与格式，把已编码图片字节落盘并返回最终路径。
func writeCapture(path string, at time.Duration, data []byte, prefs domain.VideoPrefs) (string, error) {
	dir := domain.CaptureTargetDir(path, prefs.CaptureDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := domain.FrameFileNameTemplate(dir, domain.Stem(path), at.Seconds(),
		prefs.CaptureNameTemplate, prefs.CaptureFormat, fileExists)
	if err := os.WriteFile(name, data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

// encodeFrameTo 按 domain.FrameName 的规则给 img 分配不冲突的文件名并编码为 PNG 落盘。
func encodeFrameTo(dir, stem string, at float64, img image.Image) (string, error) {
	data, err := encodeCapturePNG(img)
	if err != nil {
		return "", err
	}
	name := domain.FrameName(dir, stem, at, fileExists)
	if err := os.WriteFile(name, data, 0o644); err != nil {
		return "", err
	}
	return name, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// yuvCoeff 是 BT.601 / BT.709 / BT.2020 的 Kr、Kb 系数。
var yuvCoeff = [3][2]float64{
	ui.BT601:  {0.299, 0.114},
	ui.BT709:  {0.2126, 0.0722},
	ui.BT2020: {0.2627, 0.0593},
}

// yuvToRGBA 把 MyGo 解码器给出的 NV12 / I420 帧转成 *image.RGBA。
// 色度按 4:2:0 的最近邻采样（每个色度样本对应 2×2 亮度像素），
// 范围与系数与 MyGo 渲染器（scene.YUVMatrix.YUVToRGB）一致。
func yuvToRGBA(img *ui.YUVImage) *image.RGBA {
	if img == nil || img.Width <= 0 || img.Height <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}
	w, h := img.Width, img.Height
	kr, kb := yuvCoeff[ui.BT601][0], yuvCoeff[ui.BT601][1]
	if int(img.Matrix) < len(yuvCoeff) && int(img.Matrix) >= 0 {
		kr, kb = yuvCoeff[img.Matrix][0], yuvCoeff[img.Matrix][1]
	}
	cw, ch := (w+1)/2, (h+1)/2
	yStride := img.Strides[0]
	if yStride < w || len(img.Planes[0]) < yStride*(h-1)+w {
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}
	var uStride, vStride int
	var uPlane, vPlane []byte
	switch img.Format {
	case ui.NV12:
		uStride = img.Strides[1]
		if uStride < 2*cw || len(img.Planes[1]) < uStride*(ch-1)+2*cw {
			return image.NewRGBA(image.Rect(0, 0, 0, 0))
		}
		uPlane, vPlane = img.Planes[1], img.Planes[1]
		vStride = uStride
	case ui.I420:
		uStride, vStride = img.Strides[1], img.Strides[2]
		if uStride < cw || vStride < cw ||
			len(img.Planes[1]) < uStride*(ch-1)+cw ||
			len(img.Planes[2]) < vStride*(ch-1)+cw {
			return image.NewRGBA(image.Rect(0, 0, 0, 0))
		}
		uPlane, vPlane = img.Planes[1], img.Planes[2]
	default:
		return image.NewRGBA(image.Rect(0, 0, 0, 0))
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for cy := range ch {
		uRow := uPlane[cy*uStride:]
		vRow := vPlane[cy*vStride:]
		for cx := range cw {
			var cb, cr float64
			if img.Format == ui.NV12 {
				cb, cr = float64(uRow[2*cx]), float64(uRow[2*cx+1])
			} else {
				cb, cr = float64(uRow[cx]), float64(vRow[cx])
			}
			if img.FullRange {
				cb -= 128
				cr -= 128
			} else {
				cb = (cb - 128) * (255.0 / 224.0)
				cr = (cr - 128) * (255.0 / 224.0)
			}
			crScale := 2 * (1 - kr) * cr
			cbScale := 2 * (1 - kb) * cb
			// 2×2 的亮度块共用该色度样本。
			for dy := range 2 {
				y := cy*2 + dy
				if y >= h {
					break
				}
				yRow := img.Planes[0][y*yStride:]
				for dx := range 2 {
					x := cx*2 + dx
					if x >= w {
						break
					}
					yy := float64(yRow[x])
					if !img.FullRange {
						yy = (yy - 16) * (255.0 / 219.0)
					}
					r := yy + crScale
					b := yy + cbScale
					g := (yy - kr*r - kb*b) / (1 - kr - kb)
					off := dst.PixOffset(x, y)
					dst.Pix[off] = clampByte(r)
					dst.Pix[off+1] = clampByte(g)
					dst.Pix[off+2] = clampByte(b)
					dst.Pix[off+3] = 255
				}
			}
		}
	}
	return dst
}

func clampByte(v float64) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v + 0.5)
}

// openCapturePath 用系统默认程序打开刚保存的截图。
func (c *Controller) openCapturePath(path string) {
	fn := c.openCapture
	if fn == nil {
		fn = platform.OpenWithDefault
	}
	if err := fn(path); err != nil {
		c.notice("无法打开截图：" + err.Error())
	}
}

// openCaptureFolder 在资源管理器中打开截图所在文件夹并选中截图。
// 默认走后台 goroutine，避免 Shell COM 调用重入 MyGo 的消息循环。
func (c *Controller) openCaptureFolder(path string) {
	if fn := c.openCaptureDir; fn != nil {
		if err := fn(path); err != nil {
			c.notice("无法打开截图文件夹：" + err.Error())
		}
		return
	}
	go func() {
		if err := platform.OpenInExplorer(path); err != nil {
			mygo.RunOnMain(func() {
				if !c.disposed {
					c.notice("无法打开截图文件夹：" + err.Error())
				}
			})
		}
	}()
}
