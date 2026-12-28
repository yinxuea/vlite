//go:build windows

package ui

import (
	"go/build"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	videoreader "github.com/egoist/mygo/ui/video"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 视频链路性能基准（YUV 转换 / 紧凑拷贝 / MF 解码 / 关键帧缓存）。
// 合成 YUV 帧在内存构造，不依赖外部 ffmpeg；Reader 相关基准按需找视频素材，找不到则 skip。
// go test ./internal/tools/video/ui -run '^$' -bench . -benchtime=1x -benchmem

var (
	benchRGBASink *image.RGBA
	benchYUVSink  *ui.YUVImage
)

// benchYUV 构造带 stride padding 的合成 4:2:0 帧，模拟解码器输出（pad 为填充字节数）。
func benchYUV(format ui.YUVFormat, w, h, pad int) *ui.YUVImage {
	cw, ch := (w+1)/2, (h+1)/2
	ys, cs := w+pad, cw+pad
	if format == ui.NV12 {
		cs = 2*cw + ((pad + 1) &^ 1)
	}
	yPlane := make([]byte, ys*h)
	uPlane := make([]byte, cs*ch)
	for row := range h {
		line := yPlane[row*ys : row*ys+w]
		for x := range line {
			line[x] = byte((x + row*3) & 0xff)
		}
	}
	var vPlane []byte
	if format == ui.NV12 {
		for row := range ch {
			line := uPlane[row*cs : row*cs+2*cw]
			for x := range line {
				line[x] = byte((x + row*5) & 0xff)
			}
		}
		vPlane = uPlane
	} else {
		vPlane = make([]byte, cs*ch)
		for row := range ch {
			uLine := uPlane[row*cs : row*cs+cw]
			vLine := vPlane[row*cs : row*cs+cw]
			for x := range uLine {
				uLine[x] = byte((x + row*5) & 0xff)
				vLine[x] = byte((x*2 + row*7) & 0xff)
			}
		}
	}
	return &ui.YUVImage{
		Format: format, Width: w, Height: h, Matrix: ui.BT709, FullRange: false,
		Planes:  [3][]byte{yPlane, uPlane, vPlane},
		Strides: [3]int{ys, cs, cs},
	}
}

// BenchmarkYUVToRGBANV12_1080p 测 1920×1080 NV12 解码帧转 RGBA 的耗时与分配
// （截图链路 decodeCapturePNG 的核心成本，SetBytes 按输出 RGBA 字节数计）。
func BenchmarkYUVToRGBANV12_1080p(b *testing.B) {
	const w, h = 1920, 1080
	src := benchYUV(ui.NV12, w, h, 128)
	b.ReportAllocs()
	b.SetBytes(int64(w * h * 4))
	for i := 0; i < b.N; i++ {
		benchRGBASink = yuvToRGBA(src)
	}
}

// BenchmarkYUVToRGBAI420_1080p 测 1920×1080 I420 转 RGBA（独立 U/V 平面）。
func BenchmarkYUVToRGBAI420_1080p(b *testing.B) {
	const w, h = 1920, 1080
	src := benchYUV(ui.I420, w, h, 128)
	b.ReportAllocs()
	b.SetBytes(int64(w * h * 4))
	for i := 0; i < b.N; i++ {
		benchRGBASink = yuvToRGBA(src)
	}
}

// BenchmarkCloneNV12_320x180 测关键帧缓存的 NV12 紧凑拷贝（去掉 padding，1.5 B/px）。
func BenchmarkCloneNV12_320x180(b *testing.B) {
	const w, h = domain.KeyframeMaxW, domain.KeyframeMaxH
	src := benchYUV(ui.NV12, w, h, 64)
	b.ReportAllocs()
	b.SetBytes(int64(domain.NV12Bytes(w, h)))
	for i := 0; i < b.N; i++ {
		benchYUVSink = cloneNV12(src)
	}
}

// BenchmarkCloneNV12FromI420_320x180 测 I420 输入时交错色度平面的紧凑拷贝成本。
func BenchmarkCloneNV12FromI420_320x180(b *testing.B) {
	const w, h = domain.KeyframeMaxW, domain.KeyframeMaxH
	src := benchYUV(ui.I420, w, h, 64)
	b.ReportAllocs()
	b.SetBytes(int64(domain.NV12Bytes(w, h)))
	for i := 0; i < b.N; i++ {
		benchYUVSink = cloneNV12(src)
	}
}

// benchVideoPath 查找可选的真实视频素材：
// 1) 环境变量 VLITE_BENCH_VIDEO；2) .perfimg/bench.mp4 等本地素材；
// 3) MyGo 模块缓存自带的短样本（保证无外部素材时也能跑通解码链路）。
// 全都没有则跳过；真实性能对比建议提供 1080p H.264 MP4，不强依赖外部 ffmpeg。
func benchVideoPath(b *testing.B) string {
	if p := os.Getenv("VLITE_BENCH_VIDEO"); p != "" {
		if _, err := os.Stat(p); err != nil {
			b.Skipf("VLITE_BENCH_VIDEO 指向的视频不存在：%v", err)
		}
		return p
	}
	for _, name := range []string{"bench.mp4", "sample.mp4", "video.mp4"} {
		p := filepath.Join("..", "..", "..", "..", ".perfimg", name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	modCache := os.Getenv("GOMODCACHE")
	if modCache == "" {
		modCache = filepath.Join(build.Default.GOPATH, "pkg", "mod")
	}
	matches, _ := filepath.Glob(filepath.Join(modCache, "github.com", "egoist", "mygo@v*",
		"ui", "video", "testdata", "frames.mp4"))
	if len(matches) > 0 {
		return matches[len(matches)-1]
	}
	b.Skip("未找到测试视频：可设置 VLITE_BENCH_VIDEO 或放置 .perfimg/bench.mp4")
	return ""
}

// benchReaderOptions 与 keyframeCache.build 保持一致的输出尺寸（320×180）。
func benchReaderOptions() videoreader.ReaderOptions {
	return videoreader.ReaderOptions{
		MaxWidth: domain.KeyframeMaxW, MaxHeight: domain.KeyframeMaxH,
	}
}

// benchKeyframeTimes 预扫描关键帧时间戳，供顺序/随机基准在同一视频上对比。
func benchKeyframeTimes(b *testing.B, path string, limit int) (w, h int, dur time.Duration, ats []time.Duration) {
	r, err := videoreader.NewReader(path, benchReaderOptions())
	if err != nil {
		b.Skipf("媒体框架无法打开测试视频 %s：%v", path, err)
	}
	defer r.Close()
	w, h = r.Size()
	dur = r.Duration()
	if err := r.Keyframes(func(_ *ui.YUVImage, at time.Duration) bool {
		ats = append(ats, at)
		return len(ats) < limit
	}); err != nil {
		b.Skipf("媒体框架无法扫描关键帧：%v", err)
	}
	if len(ats) < 4 {
		b.Skipf("测试视频关键帧太少（%d），不足以对比随机 Seek", len(ats))
	}
	return w, h, dur, ats
}

// benchMidGOPFrames 取每段 GOP 中间时刻（拖动/悬停实际落点），
// 随机访问这些时刻需回溯到前一关键帧再向前解码，而非恰好停在关键帧上。
func benchMidGOPFrames(ats []time.Duration, dur time.Duration) []time.Duration {
	out := make([]time.Duration, 0, len(ats))
	for i, at := range ats {
		end := dur
		if i+1 < len(ats) {
			end = ats[i+1]
		}
		if end <= at {
			continue
		}
		mid := at + (end-at)/2
		if dur > 0 && mid >= dur {
			mid = dur - time.Millisecond
		}
		if mid > at {
			out = append(out, mid)
		}
	}
	return out
}

// benchSeekOrder 生成跨越全片的确定性跳转顺序（与帧数互质的步长，保证每帧只访问一次）。
func benchSeekOrder(n int) []int {
	stride := 3
	for stride < n {
		coprime := true
		for d := 2; d*d <= stride; d++ {
			if stride%d == 0 && n%d == 0 {
				coprime = false
				break
			}
		}
		if stride%n != 0 && coprime {
			break
		}
		stride += 2
	}
	order := make([]int, n)
	for i := range order {
		order[i] = (i * stride) % n
	}
	return order
}

// BenchmarkReaderKeyframesSequential 顺序解关键帧（keyframeCache.build 的解码路径）：
// 只解 GOP 关键帧、无随机 Seek，作为随机 Frame(at) 的基线。
func BenchmarkReaderKeyframesSequential(b *testing.B) {
	path := benchVideoPath(b)
	_, _, _, ats := benchKeyframeTimes(b, path, 24)
	opts := benchReaderOptions()
	probe, err := videoreader.NewReader(path, opts)
	if err != nil {
		b.Fatal(err)
	}
	w, h := probe.Size()
	probe.Close()

	b.ReportAllocs()
	b.SetBytes(int64(len(ats) * domain.NV12Bytes(w, h)))
	for i := 0; i < b.N; i++ {
		r, err := videoreader.NewReader(path, opts)
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		err = r.Keyframes(func(_ *ui.YUVImage, _ time.Duration) bool {
			n++
			return n < len(ats)
		})
		_ = r.Close()
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkReaderSequentialFrame 单调向前约 0.9s 一帧（落在 MyGo farAhead 内，不触发 Seek）：
// 纯顺序解码的对照基线。
func BenchmarkReaderSequentialFrame(b *testing.B) {
	path := benchVideoPath(b)
	_, _, dur, _ := benchKeyframeTimes(b, path, 24)
	opts := benchReaderOptions()
	probe, err := videoreader.NewReader(path, opts)
	if err != nil {
		b.Fatal(err)
	}
	w, h := probe.Size()
	probe.Close()

	const step = 900 * time.Millisecond
	n := min(24, int(dur/step))
	if n < 4 {
		n = 4
	}
	times := make([]time.Duration, n)
	span := dur / time.Duration(n+1)
	for i := range times {
		times[i] = min(time.Duration(i+1)*span, time.Duration(i+1)*step)
	}

	b.ReportAllocs()
	b.SetBytes(int64(n * domain.NV12Bytes(w, h)))
	for i := 0; i < b.N; i++ {
		r, err := videoreader.NewReader(path, opts)
		if err != nil {
			b.Fatal(err)
		}
		for _, at := range times {
			yuv, _, err := r.Frame(at)
			if err != nil || yuv == nil {
				_ = r.Close()
				b.Fatalf("Frame(%v) 失败：%v", at, err)
			}
		}
		_ = r.Close()
	}
}

// BenchmarkReaderRandomFrame 随机 Frame(at) 访问各 GOP 中间时刻：
// MF 需回溯到目标关键帧再向前解码，用于验证随机 Seek 是拖动瓶颈。
func BenchmarkReaderRandomFrame(b *testing.B) {
	path := benchVideoPath(b)
	_, _, dur, ats := benchKeyframeTimes(b, path, 24)
	opts := benchReaderOptions()
	probe, err := videoreader.NewReader(path, opts)
	if err != nil {
		b.Fatal(err)
	}
	w, h := probe.Size()
	probe.Close()
	targets := benchMidGOPFrames(ats, dur)
	if len(targets) < 4 {
		b.Skipf("GOP 中间时刻太少（%d），不足以对比随机 Seek", len(targets))
	}
	order := benchSeekOrder(len(targets))

	b.ReportAllocs()
	b.SetBytes(int64(len(targets) * domain.NV12Bytes(w, h)))
	for i := 0; i < b.N; i++ {
		r, err := videoreader.NewReader(path, opts)
		if err != nil {
			b.Fatal(err)
		}
		for _, idx := range order {
			at := targets[idx]
			yuv, _, err := r.Frame(at)
			if err != nil || yuv == nil {
				_ = r.Close()
				b.Fatalf("Frame(%v) 失败：%v", at, err)
			}
		}
		_ = r.Close()
	}
}

// BenchmarkKeyframeCacheBuild 测后台顺序预缓存关键帧的总耗时与紧凑 NV12 驻留内存。
// cache-MiB / frames 为每次 build 后缓存实际占用的预算指标。
func BenchmarkKeyframeCacheBuild(b *testing.B) {
	path := benchVideoPath(b)
	_, _, _, ats := benchKeyframeTimes(b, path, domain.KeyframeLimit)
	probe, err := videoreader.NewReader(path, benchReaderOptions())
	if err != nil {
		b.Fatal(err)
	}
	w, h := probe.Size()
	probe.Close()
	frameBytes := domain.NV12Bytes(w, h)
	budget := min(domain.KeyframeBudgetFrames(domain.KeyframeBudget, frameBytes), domain.KeyframeLimit)
	expect := min(len(ats), budget)

	b.ReportAllocs()
	b.SetBytes(int64(expect * frameBytes))
	var lastFrames int
	for i := 0; i < b.N; i++ {
		var cache keyframeCache
		cache.build(path, nil)
		lastFrames = len(cache.frames)
		cache.clear()
	}
	b.ReportMetric(float64(lastFrames), "frames")
	b.ReportMetric(float64(lastFrames*frameBytes)/(1<<20), "cache-MiB")
}
