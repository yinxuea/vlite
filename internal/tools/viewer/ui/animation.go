// Package viewer 的动图播放：GIF / WebP 逐帧解码后在 UI 线程按帧延迟装配。
// 帧解码与缩放都在后台完成，UI 线程只负责装配；逻辑屏幕 >32MP 或系统要求
// 减少动效时不启动播放，由静态首帧兜底。
package viewerui

import (
	"image"
	"image/gif"
	"math"
	"os"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// Animation 是一次动图播放的句柄。Stop 后再装配的帧会被丢弃。
type Animation struct {
	stop    chan struct{}
	once    sync.Once
	onFrame func(*domain.RGBAStore, int, int) // 帧像素、宽、高
	runOnUI func(func())
}

// AnimationOptions 是 StartAnimationWithOptions 的可选参数。
// OutW/OutH 为帧输出尺寸上限（0 表示不缩放，保持原尺寸）；ReduceMotion 为
// 系统“减少动效”偏好，为真时不播放动图。
type AnimationOptions struct {
	OutW, OutH   int
	ReduceMotion bool
}

// StartAnimation 检查文件是否为可播放动图，是则启动后台帧调度。
// 返回 nil 表示不是动图 / 无帧 / 无法解码 / 超出像素预算（静图交给正常 WIC 路径）。
func StartAnimation(path string, runOnUI func(func()), onFrame func(*domain.RGBAStore, int, int)) *Animation {
	return StartAnimationWithOptions(path, runOnUI, onFrame, AnimationOptions{})
}

// StartAnimationWithOptions 在 StartAnimation 基础上支持输出尺寸收敛与 ReduceMotion 门禁。
// StartAnimation 在测试中可能被非窗口上下文调用，ReduceMotion 由选项传入，
// 窗口上下文可用时也可自动读取 ui.Current().Preferences().ReduceMotion。
func StartAnimationWithOptions(path string, runOnUI func(func()), onFrame func(*domain.RGBAStore, int, int), opts AnimationOptions) *Animation {
	if opts.ReduceMotion || reduceMotionEnabled() {
		return nil
	}
	format := domain.AnimatedFormat(path)
	switch format {
	case domain.FormatGIF:
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		cfg, err := gif.DecodeConfig(f)
		f.Close()
		if err != nil || int64(cfg.Width)*int64(cfg.Height) > MaxFallbackPixels {
			return nil
		}
		return startGIFAnimation(path, runOnUI, onFrame, opts.OutW, opts.OutH)
	case domain.FormatWebP:
		w, h, ok := domain.ImageSize(path)
		if !ok || int64(w)*int64(h) > MaxFallbackPixels {
			return nil
		}
		return startWebPAnimation(path, runOnUI, onFrame, opts.OutW, opts.OutH)
	default:
		return nil
	}
}

// animationOptionsForCurrentView 按当前视口、DPI 与窗口减少动效偏好组装播放选项。
// 无窗口上下文时 reduceMotionEnabled 返回 false，选项仍可用于预览尺寸收敛。
func animationOptionsForCurrentView(path string, v domain.ViewState) AnimationOptions {
	var opts AnimationOptions
	if w, h, ok := domain.ImageSize(path); ok && w > 0 && h > 0 {
		edge := domain.PreviewEdgeFor(v.ViewW, v.ViewH, v.ScaleFactor, w, h)
		opts.OutW, opts.OutH = fitDisplayEdge(w, h, edge)
	}
	if reduceMotionEnabled() {
		opts.ReduceMotion = true
	}
	return opts
}

// reduceMotionEnabled 安全读取当前窗口的减少动效偏好；无窗口上下文时返回 false。
// ui.Current 在窗口上下文之外会 panic，这里显式恢复。
func reduceMotionEnabled() bool {
	defer func() {
		_ = recover()
	}()
	cur := ui.Current()
	if cur == nil {
		return false
	}
	return cur.Preferences().ReduceMotion
}

func startGIFAnimation(path string, runOnUI func(func()), onFrame func(*domain.RGBAStore, int, int), outW, outH int) *Animation {
	a := &Animation{stop: make(chan struct{}), onFrame: onFrame, runOnUI: runOnUI}
	go func() {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		g, err := gif.DecodeAll(f)
		f.Close()
		if err != nil || len(g.Image) < 2 || stopped(a.stop) {
			return
		}
		// 按逻辑屏幕合成完整帧（处理偏移/透明/disposal）：子帧 GIF 才能正确显示。
		frames := domain.ComposeGIFFrames(g)
		if len(frames) != len(g.Image) || stopped(a.stop) {
			return
		}
		rgba := make([]*image.RGBA, len(frames))
		for i, fr := range frames {
			if stopped(a.stop) {
				return
			}
			rgba[i] = scaleAnimationFrame(fr, outW, outH)
		}
		if stopped(a.stop) {
			return
		}
		a.run(rgba, g.Delay)
	}()
	return a
}

// scaleAnimationFrame 把动图帧按 outW/outH 等比缩小（不放大超过源尺寸）；
// 帧本身已不大于目标尺寸时原样返回，避免无谓的拷贝与缩放开销。
func scaleAnimationFrame(fr *image.RGBA, outW, outH int) *image.RGBA {
	if fr == nil || outW <= 0 || outH <= 0 {
		return fr
	}
	w, h := fr.Bounds().Dx(), fr.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return fr
	}
	s := math.Min(math.Min(float64(outW)/float64(w), float64(outH)/float64(h)), 1)
	if s >= 1 {
		return fr
	}
	nw := int(math.Max(1, math.Round(float64(w)*s)))
	nh := int(math.Max(1, math.Round(float64(h)*s)))
	if nw == w && nh == h {
		return fr
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), fr, fr.Bounds(), xdraw.Src, nil)
	return out
}

func stopped(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

// run 按帧延迟循环投递帧装配。单帧已在 StartAnimation 过滤，这里循环播放。
func (a *Animation) run(frames []*image.RGBA, delays []int) {
	stop := a.stop // 捕获到本地，避免与 Stop 写字段形成数据竞争
	for i := 0; ; i = (i + 1) % len(frames) {
		if stopped(stop) {
			return
		}
		delay := domain.FrameDelay(time.Duration(delayAt(delays, i)) * 10 * time.Millisecond)
		store := domain.NewRGBAStore(frames[i])
		w, h := frames[i].Bounds().Dx(), frames[i].Bounds().Dy()
		a.runOnUI(func() {
			if stopped(stop) {
				return
			}
			a.onFrame(store, w, h)
		})
		timer := time.NewTimer(delay)
		select {
		case <-stop:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func delayAt(delays []int, i int) int {
	if i < 0 || i >= len(delays) {
		return 0
	}
	return delays[i]
}

// Stop 停止播放：后台解码结果、后续帧（含已投递但未执行的）都会被丢弃。可重复调用。
func (a *Animation) Stop() {
	if a == nil {
		return
	}
	a.once.Do(func() { close(a.stop) })
}
