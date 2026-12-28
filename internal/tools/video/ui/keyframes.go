// 关键帧预缓存：后台顺序解码关键帧，拖动/悬停时先瞬间显示最近关键帧，
// 再由精确帧解码结果替换，避免 MF 随机 Seek 带来的跟手延迟。
// 缓存存紧凑 NV12（1.5 B/px，而非 RGBA 4 B/px），并受内存预算与全片均匀抽样约束。
package ui

import (
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

type cachedKeyframe struct {
	at  time.Duration
	yuv *ui.YUVImage
}

type keyframeCache struct {
	mu     sync.RWMutex
	frames []cachedKeyframe
	ats    []time.Duration
}

// build 在后台顺序解关键帧并紧凑拷贝 NV12 平面；stop 关闭时立刻中止。
// MyGo 的 Keyframes 只解关键帧，随机 Seek 无法比它更快。
func (k *keyframeCache) build(path string, stop <-chan struct{}) {
	if path == "" {
		return
	}
	r, err := video.NewReader(path, video.ReaderOptions{
		MaxWidth: domain.KeyframeMaxW, MaxHeight: domain.KeyframeMaxH,
	})
	if err != nil {
		return
	}
	defer r.Close()
	w, h := r.Size()
	maxFrames := domain.KeyframeBudgetFrames(domain.KeyframeBudget, domain.NV12Bytes(w, h))
	if maxFrames > domain.KeyframeLimit {
		maxFrames = domain.KeyframeLimit
	}
	if maxFrames <= 0 {
		return
	}
	step := domain.KeyframeStep(r.Duration(), maxFrames)
	var frames []cachedKeyframe
	var ats []time.Duration
	var nextAt time.Duration
	_ = r.Keyframes(func(yuv *ui.YUVImage, at time.Duration) bool {
		select {
		case <-stop:
			return false
		default:
		}
		if yuv == nil || len(frames) >= maxFrames {
			return false
		}
		if step > 0 && at < nextAt {
			return true
		}
		nextAt = at + step
		compact := cloneNV12(yuv)
		if compact == nil {
			return true
		}
		frames = append(frames, cachedKeyframe{at: at, yuv: compact})
		ats = append(ats, at)
		return true
	})
	if len(frames) == 0 {
		return
	}
	select {
	case <-stop:
		return
	default:
	}
	k.mu.Lock()
	k.frames, k.ats = frames, ats
	k.mu.Unlock()
}

// reset 清空旧文件的关键帧缓存，避免换片瞬间预览到上一部视频的帧。
func (k *keyframeCache) reset() {
	k.mu.Lock()
	k.frames, k.ats = nil, nil
	k.mu.Unlock()
}

// nearest 返回不晚于 at 的最近关键帧；缓存未就绪时返回 nil。
func (k *keyframeCache) nearest(at time.Duration) *ui.YUVImage {
	k.mu.RLock()
	defer k.mu.RUnlock()
	i := domain.KeyframeIndex(k.ats, at)
	if i < 0 {
		return nil
	}
	return k.frames[i].yuv
}

// clear 释放缓存帧的像素，供关窗时立即回收。
func (k *keyframeCache) clear() {
	k.mu.Lock()
	k.frames, k.ats = nil, nil
	k.mu.Unlock()
}

// cloneNV12 把解码帧平面紧凑拷贝成独立的 NV12（去掉 stride padding，I420 交错 chroma），
// 使缓存帧字节数与 domain.NV12Bytes 一致，且可直接交给 Bitmap.UpdateYUV 显示。
func cloneNV12(src *ui.YUVImage) *ui.YUVImage {
	if src == nil || src.Width <= 0 || src.Height <= 0 {
		return nil
	}
	w, h := src.Width, src.Height
	cw, ch := (w+1)/2, (h+1)/2
	ys := src.Strides[0]
	if ys < w || len(src.Planes[0]) < ys*(h-1)+w {
		return nil
	}
	y := make([]byte, w*h)
	for row := 0; row < h; row++ {
		copy(y[row*w:(row+1)*w], src.Planes[0][row*ys:row*ys+w])
	}
	uv := make([]byte, 2*cw*ch)
	uvs := src.Strides[1]
	switch src.Format {
	case ui.NV12:
		if uvs < 2*cw || len(src.Planes[1]) < uvs*(ch-1)+2*cw {
			return nil
		}
		for row := 0; row < ch; row++ {
			copy(uv[row*2*cw:(row+1)*2*cw], src.Planes[1][row*uvs:row*uvs+2*cw])
		}
	case ui.I420:
		us, vs := src.Strides[1], src.Strides[2]
		if us < cw || vs < cw ||
			len(src.Planes[1]) < us*(ch-1)+cw || len(src.Planes[2]) < vs*(ch-1)+cw {
			return nil
		}
		for row := 0; row < ch; row++ {
			dst := uv[row*2*cw : (row+1)*2*cw]
			u := src.Planes[1][row*us : row*us+cw]
			v := src.Planes[2][row*vs : row*vs+cw]
			for col := 0; col < cw; col++ {
				dst[2*col], dst[2*col+1] = u[col], v[col]
			}
		}
	default:
		return nil
	}
	return &ui.YUVImage{
		Format: ui.NV12, Width: w, Height: h,
		Planes:  [3][]byte{y, uv},
		Strides: [3]int{w, 2 * cw},
		Matrix:  src.Matrix, FullRange: src.FullRange,
	}
}
