package ui

import (
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

func newViewTestController() *Controller {
	return &Controller{
		titleLbl:       ui.NewSignal("demo.mp4"),
		posLbl:         ui.NewSignal("0:00 / 0:00"),
		speedLbl:       ui.NewSignal("1×"),
		loopLbl:        ui.NewSignal("连播 关"),
		volLbl:         ui.NewSignal("100%"),
		osd:            ui.NewSignal(""),
		seekFill:       ui.NewSignal(0.0),
		seekKnob:       ui.NewSignal(0.0),
		hoverRatio:     ui.NewSignal(0.0),
		hoverLabel:     ui.NewSignal(""),
		hoverThumb:     ui.NewSignal[ui.ImageSource](nil),
		scrubFrame:     ui.NewSignal[ui.ImageSource](nil),
		hudOn:          ui.NewSignal(false),
		hudSec:         ui.NewSignal("00:00:00"),
		hudRatio:       ui.NewSignal(0.0),
		hudTicks:       ui.NewSignalFunc[[]int](nil, nil),
		hudCurrent:     ui.NewSignal(-1),
		infoOn:         ui.NewSignal(false),
		infoText:       ui.NewSignal(""),
		controlsOn:     ui.NewSignal(true),
		fullscreenOn:   ui.NewSignal(false),
		miniOn:         ui.NewSignal(false),
		mutedOn:        ui.NewSignal(false),
		loopOn:         ui.NewSignal(false),
		volumeVal:      ui.NewSignal(1.0),
		volume:         1.0,
		helpOn:         ui.NewSignal(false),
		playlistOn:     ui.NewSignal(false),
		playlistWidth:  ui.NewSignal(domain.PlaylistWidthDefault),
		playlistDrag:   ui.NewSignal(false),
		playlistVer:    ui.NewSignal(0),
		playerVer:      ui.NewSignal(0),
		ab:             domain.NewABLoop(),
		abOn:           ui.NewSignal(false),
		bookmarkVer:    ui.NewSignal(0),
		bookmarkSideOn: ui.NewSignal(false),
		subtitleOn:     ui.NewSignal(false),
		subtitleText:   ui.NewSignal(""),
		subtitleVer:    ui.NewSignal(0),
		subtitleFont:   ui.NewSignal(22.0),
		subtitleSize:   2,
		autoHide:       domain.NewAutoHide(time.Now()),
	}
}

// TestVideoThemeFollowsFluent 验证视频窗口共享 internal/fluent 的浅/深主题令牌，
// 不再固定深色：切换系统外观后 Context.Theme 与 Fluent 令牌一致。
func TestVideoThemeFollowsFluent(t *testing.T) {
	for _, dark := range []bool{false, true} {
		tt := ui.NewTesterWith(func() {
			c := ui.Current()
			applyVideoTheme(c)
			prefs := ui.Untrack(func() ui.Preferences { return c.Preferences() })
			light, want := fluent.Themes(prefs)
			got := c.Theme()
			if dark {
				if !got.Dark || got.Background != want.Background || got.Accent != want.Accent {
					t.Errorf("dark theme = %+v, want %+v", got, want)
				}
			} else {
				if got.Dark || got.Background != light.Background || got.Accent != light.Accent {
					t.Errorf("light theme = %+v, want %+v", got, light)
				}
			}
		}, 320, 240, ui.TesterOptions{Dark: dark})
		tt.Frame()
	}
}

// TestVideoViewBuildsWithFluentControls 用无窗口 Tester 验证单行传输控件能完整构建，
// 标题栏、时间轴、按钮与帮助浮层均正常出现。
func TestVideoViewBuildsWithFluentControls(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if !tt.HasText("demo.mp4") || !tt.HasText("0:00 / 0:00") {
		t.Errorf("controls missing expected texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("进度条轨道"); !ok {
		t.Error("timeline track missing")
	}
	if _, ok := tt.Find("音量轨道"); !ok {
		t.Error("volume track missing")
	}
	// 单行布局：所有控件在同一行内（轨道与播放按钮的垂直中心接近）。
	play, ok := tt.Find("播放 / 暂停")
	if !ok {
		t.Fatal("play button missing")
	}
	track, _ := tt.Find("音量轨道")
	if diff := (play.Y + play.H/2) - (track.Y + track.H/2); diff < -8 || diff > 8 {
		t.Errorf("single-row layout broken: play midY %.1f, volume track midY %.1f", play.Y+play.H/2, track.Y+track.H/2)
	}
	// 快捷键帮助浮层由 ⋯ 菜单或直接 dispatch 唤出，Fluent 面板正常出现。
	c.helpOn.Set(true)
	tt.Frame()
	if !tt.HasText("快捷键") {
		t.Errorf("help overlay missing: %q", tt.Texts())
	}
}

// TestSeekKnobAlignsWithTrack 验证滑块中心随进度精确贴合轨道两端与中点，
// 不会掉到控件条下面（0% 时中心在轨道左缘，100% 时中心在轨道右缘）。
func TestSeekKnobAlignsWithTrack(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, ok := tt.Find("进度条轨道")
	if !ok {
		t.Fatal("track missing")
	}
	for _, ratio := range []float64{0, 0.25, 0.5, 1} {
		c.seekKnob.Set(ratio)
		c.seekFill.Set(ratio)
		tt.Frame()
		knob, ok := tt.Find("进度滑块")
		if !ok {
			t.Fatal("knob missing")
		}
		knobCenter := knob.X + knob.W/2
		wantCenter := track.X + float32(ratio)*track.W
		if diff := knobCenter - wantCenter; diff < -2 || diff > 2 {
			t.Errorf("ratio %.2f: knob center %.1f, want %.1f (track %.1f..%.1f)",
				ratio, knobCenter, wantCenter, track.X, track.X+track.W)
		}
		// 滑块垂直中心与轨道中心对齐（轨道与可见 4px 轨共用同一中心，
		// 即命中区 Y+12），不会掉到控件条下面。
		knobMidY := knob.Y + knob.H/2
		trackMidY := track.Y + 12
		if diff := knobMidY - trackMidY; diff < -2 || diff > 2 {
			t.Errorf("ratio %.2f: knob midY %.1f, want %.1f (dropped below?)",
				ratio, knobMidY, trackMidY)
		}
	}
}

// TestTransportBarHidesAsOneUnit 验证控件条与进度条作为一个整体隐藏/出现，
// 不会出现「进度条还在、按钮没了」的割裂。
func TestTransportBarHidesAsOneUnit(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if _, ok := tt.Find("进度条轨道"); !ok {
		t.Fatal("track should be visible initially")
	}
	c.autoHide.Hide()
	c.controlsOn.Set(false)
	tt.Frame()
	if _, ok := tt.Find("进度条轨道"); ok {
		t.Error("seek track must hide with transport bar")
	}
	if tt.HasText("0:00 / 0:00") {
		t.Error("timeline clock must hide with transport bar")
	}
	c.autoHide.Bump(time.Now())
	c.controlsOn.Set(true)
	tt.Frame()
	if _, ok := tt.Find("进度条轨道"); !ok {
		t.Error("seek track should reappear with transport bar")
	}
}

// TestAutoHideAndOSDExpiry 验证控件自动隐藏、悬停/浮层固定与 OSD 3 秒过期。
func TestAutoHideAndOSDExpiry(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	a := domain.NewAutoHide(now)
	if !a.Visible() {
		t.Fatal("initial autohide should be visible")
	}
	if a.Tick(now.Add(domain.AutoHideDelay), false, true) != true || a.Visible() {
		t.Fatal("playing with no activity should hide controls")
	}
	// 浮层/悬停时不隐藏。
	a.Bump(now.Add(domain.AutoHideDelay))
	if a.Tick(now.Add(2*domain.AutoHideDelay), true, true) || !a.Visible() {
		t.Fatal("busy state must keep controls visible")
	}
	// 暂停时永不隐藏。
	if a.Tick(now.Add(10*domain.AutoHideDelay), false, false) || !a.Visible() {
		t.Fatal("paused playback must keep controls visible")
	}
	if !domain.ShouldExpireOSD(now, now.Add(domain.OSDDuration)) {
		t.Fatal("OSD should expire after 3s")
	}
	if domain.ShouldExpireOSD(now, now.Add(domain.OSDDuration-time.Millisecond)) {
		t.Fatal("OSD should still be visible before 3s")
	}
	if domain.ShouldExpireOSD(now, now.Add(domain.OSDActionDuration-time.Millisecond), domain.OSDActionDuration) {
		t.Fatal("capture action OSD should still be visible before 10s")
	}
	if !domain.ShouldExpireOSD(now, now.Add(domain.OSDActionDuration), domain.OSDActionDuration) {
		t.Fatal("capture action OSD should expire after 10s")
	}
	if !domain.IsDoubleClick(now, now.Add(domain.DoubleClickWindow)) ||
		domain.IsDoubleClick(now, now.Add(domain.DoubleClickWindow+time.Millisecond)) {
		t.Fatal("double-click window boundary wrong")
	}
}

// TestContextMenuUsesPlatformCursor 验证右键菜单使用 MyGo 原生 ContextMenu：
// 打开位置由平台传入的真实光标坐标决定，且条目与 domain.MenuItems 同源。
func TestContextMenuUsesPlatformCursor(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	// 在画布中部右击，原生菜单应弹出并包含完整条目。
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	items := tt.Menu()
	want := []string{"播放", "-", "上一个视频", "下一个视频", "倍速…", "-",
		"静音", "开启连播", "截图（PNG）", "复制当前画面", "时间书签",
		"全屏", "置顶窗口", "迷你模式", "-",
		"打开其他视频…", "加载字幕…", "音轨", "字幕轨道", "切换同目录字幕", "字幕提前 0.5 秒", "字幕延后 0.5 秒", "重置字幕延迟",
		"在文件夹中显示", "复制文件路径", "-", "快捷键"}
	if len(items) != len(want) {
		t.Fatalf("menu items = %v, want %v", items, want)
	}
	for i, label := range want {
		if items[i] != label {
			t.Errorf("menu[%d] = %q, want %q", i, items[i], label)
		}
	}
	// 状态变化时信号驱动菜单文案跟随（静音/连播/全屏/置顶/迷你）。
	c.muted = true
	c.loop = true
	c.fullscreen = true
	c.onTop = true
	c.mini = true
	c.mutedOn.Set(true)
	c.loopOn.Set(true)
	c.fullscreenOn.Set(true)
	tt.Frame()
	tt.RightClickAt(ui.Point{X: 400, Y: 300})
	items = tt.Menu()
	if !contains(items, "取消静音") || !contains(items, "关闭连播") ||
		!contains(items, "退出全屏") || !contains(items, "取消置顶") || !contains(items, "退出迷你模式") {
		t.Errorf("menu labels did not follow state: %v", items)
	}
}

// TestHoverPreviewAndInfoCard 验证时间轴悬停气泡位置/文案与媒体信息浮层。
func TestHoverPreviewAndInfoCard(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	c.updateHoverPreview(0.5, 600)
	tt.Frame()
	if c.hoverRatio.Peek() != 0.5 || c.hoverLabel.Peek() != "0:00" {
		t.Errorf("hover preview = %v / %q, want 0.5 / 0:00", c.hoverRatio.Peek(), c.hoverLabel.Peek())
	}
	c.updateHoverPreview(1.0, 600)
	if want := 1 - domain.HoverBubbleMargin(600); c.hoverRatio.Peek() > want+1e-6 {
		t.Errorf("hover bubble not clamped at right edge: %v > %v", c.hoverRatio.Peek(), want)
	}
	// 后台缩略图就位后浮层正常渲染，清空时一并隐藏。
	c.hoverThumb.Set(ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 16, 9))))
	tt.Frame()
	c.clearHoverPreview()
	tt.Frame()
	if c.hoverLabel.Peek() != "" || c.hoverThumb.Peek() != nil {
		t.Errorf("hover preview not cleared: %q / %v", c.hoverLabel.Peek(), c.hoverThumb.Peek())
	}
	c.infoOn.Set(true)
	c.infoText.Set("分辨率    1920 × 1080\n帧率      30.00 fps")
	tt.Frame()
	if !tt.HasText("媒体信息") || !tt.HasText("分辨率    1920 × 1080") {
		t.Errorf("media info overlay missing: %q", tt.Texts())
	}
}

// TestPreviewQueueScheduling 验证实时预览调度：同类只留最新、拖动优先、清除使旧结果作废。
func TestPreviewQueueScheduling(t *testing.T) {
	c := newViewTestController()
	c.Path = "demo.mp4"
	c.previewWake = make(chan struct{}, 1)
	c.previewStop = make(chan struct{})
	c.updateHoverPreview(0.2, 600)
	first := c.hoverGen
	c.updateHoverPreview(0.8, 600)
	if c.hoverGen <= first {
		t.Fatalf("hover generation did not advance: %d -> %d", first, c.hoverGen)
	}
	c.previewMu.Lock()
	hoverReq, hoverOK := c.previewQueue.Take()
	c.previewMu.Unlock()
	if !hoverOK || hoverReq.Kind != domain.PreviewHover || hoverReq.Gen != c.hoverGen {
		t.Fatalf("latest hover request = %+v %v", hoverReq, hoverOK)
	}

	c.seekPreviewAt(0.25, 40, nil)
	c.seekPreviewAt(0.75, 40, nil)
	c.previewMu.Lock()
	scrubReq, scrubOK := c.previewQueue.Take()
	c.previewMu.Unlock()
	if !scrubOK || scrubReq.Kind != domain.PreviewScrub || scrubReq.Gen != c.scrubGen {
		t.Fatalf("latest scrub request = %+v %v", scrubReq, scrubOK)
	}
	if !c.seeking || c.scrubFrame.Peek() != nil {
		t.Errorf("scrubbing state not set: seeking=%v frame=%v", c.seeking, c.scrubFrame.Peek())
	}
	c.cancelSeekPointer()
	if c.seeking || c.scrubGen <= scrubReq.Gen || c.scrubFrame.Peek() != nil {
		t.Errorf("cancel scrub did not invalidate generation: gen=%d", c.scrubGen)
	}
	c.clearHoverPreview()
	if c.hoverGen <= hoverReq.Gen || c.hoverLabel.Peek() != "" {
		t.Errorf("clear hover did not invalidate generation: gen=%d", c.hoverGen)
	}
}

func TestHoverBubbleMargin(t *testing.T) {
	if got := domain.HoverBubbleMargin(600); got <= 0 || got >= 0.5 {
		t.Errorf("margin for 600px track = %v", got)
	}
	if got := domain.HoverBubbleMargin(0); got != 0.5 {
		t.Errorf("margin for zero track = %v, want 0.5", got)
	}
}

// TestPlaylistSidebar 验证侧栏渲染同目录条目、当前文件计数与开关切换。
func TestPlaylistSidebar(t *testing.T) {
	c := newViewTestController()
	c.siblings = []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`, `D:\vids\c.mkv`}
	c.Path = `D:\vids\b.mp4`
	c.playlistOn.Set(true)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if !tt.HasText("播放列表") || !tt.HasText("3") {
		t.Errorf("playlist header missing: %q", tt.Texts())
	}
	if !tt.HasText("a.mp4") || !tt.HasText("b.mp4") || !tt.HasText("c.mkv") {
		t.Errorf("playlist entries missing: %q", tt.Texts())
	}
	c.playlistOn.Set(false)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	// 播放列表改为宽度过渡而非直接卸载：折叠结束后裁剪盒宽度应为 0。
	if r, ok := tt.Find("播放列表侧栏"); !ok || r.W != 0 {
		t.Errorf("playlist sidebar should collapse to zero width: %+v (%v)", r, ok)
	}
}

// TestABLoopAndFrameStep 验证 A/B 点设定、越界拒绝、区间跳转与逐帧步长。
func TestABLoopAndFrameStep(t *testing.T) {
	var l domain.ABLoop
	if l.Active() {
		t.Fatal("new AB loop should be inactive")
	}
	l.SetA(12.5)
	if l.SetB(10, 100) || l.SetB(12.5, 100) {
		t.Fatal("B before or equal A must be rejected")
	}
	if !l.SetB(30, 100) || !l.Active() {
		t.Fatal("valid B must activate loop")
	}
	if at, ok := l.RewindTarget(29); ok || at != 0 {
		t.Errorf("before B should not rewind: %v %v", at, ok)
	}
	if at, ok := l.RewindTarget(30.1); !ok || at != 12.5 {
		t.Errorf("past B should rewind to A: %v %v", at, ok)
	}
	l.Clear()
	if l.Active() {
		t.Error("cleared loop should be inactive")
	}
	if got := domain.FrameStep(1.0, 25, 10); got <= 1.0 || got > 1.05 {
		t.Errorf("frame step = %v, want ~1.04", got)
	}
	if got := domain.FrameStep(9.99, 25, 10); got != 10 {
		t.Errorf("frame step should clamp to duration, got %v", got)
	}
	if got := domain.FrameStepAt(1.0, 25, 10, -1); got < 0.95 || got >= 1.0 {
		t.Errorf("frame step back = %v, want ~0.96", got)
	}
	if got := domain.FrameStepAt(0.01, 25, 10, -1); got != 0 {
		t.Errorf("frame step back should clamp to 0, got %v", got)
	}
	if got := domain.FrameStepAt(1.0, 0, 10, -1); got < 0.96 || got > 0.98 {
		t.Errorf("unknown fps fallback = %v, want ~0.9667", got)
	}
}

// ',' 键逐帧后退、'.' 键逐帧前进，并暂停播放。
func TestFrameStepBackKey(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	c.fps = 25
	c.bookmarkVer = ui.NewSignal(0)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	c.Player.Seek(10 * time.Second)

	tt.Key(0, ui.KeyComma)
	if c.Player.Position() >= 10*time.Second || c.Player.Position() < 9900*time.Millisecond || c.osd.Peek() != "逐帧：0:09" {
		t.Fatalf("frame step back: pos=%v osd=%q", c.Player.Position(), c.osd.Peek())
	}
	back := c.Player.Position()
	tt.Key(0, ui.KeyPeriod)
	if c.Player.Position() <= back || c.Player.Position() > 10*time.Second {
		t.Fatalf("frame step forward: back=%v now=%v", back, c.Player.Position())
	}
}

// TestSubtitleOverlayAndControls 验证外挂字幕加载、开关、字号切换与视图渲染。
func TestSubtitleOverlayAndControls(t *testing.T) {
	c := newViewTestController()
	c.subtitleSize = 2
	c.subtitleFont = ui.NewSignal(22.0)
	dir := t.TempDir()
	sub := filepath.Join(dir, "demo.srt")
	content := "1\n00:00:00,000 --> 00:00:02,000\n你好，字幕\n"
	if err := os.WriteFile(sub, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c.LoadSubtitle(sub)
	if !c.subtitleOn.Peek() || c.subtitlePath != sub {
		t.Fatalf("subtitle not loaded: on=%v path=%q", c.subtitleOn.Peek(), c.subtitlePath)
	}
	// 无真实 Player 时由测试直接推进字幕文本，模拟播放到 0s 的命中结果。
	c.subtitleText.Set("你好，字幕")
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	if !tt.HasText("你好，字幕") {
		t.Errorf("subtitle overlay missing: %q", tt.Texts())
	}
	c.toggleSubtitle()
	tt.Frame()
	if c.subtitleOn.Peek() || tt.HasText("你好，字幕") {
		t.Errorf("subtitle should hide on toggle: %q", tt.Texts())
	}
	c.setSubtitleSize(3)
	if c.subtitleFont.Peek() != 28 || c.prefs.SubtitleSize != 3 {
		t.Errorf("subtitle size = %v / prefs %d, want 28 / 3", c.subtitleFont.Peek(), c.prefs.SubtitleSize)
	}
	c.setSubtitleSize(0)
	if c.subtitleSize != 2 {
		t.Errorf("invalid subtitle size should clamp to 2, got %d", c.subtitleSize)
	}
}

func contains(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}

// playModeTestDecoder 是无窗口测试用解码器：一帧 1 秒后 EOF，并记下 Seek 目标。
type playModeTestDecoder struct {
	seekCalls []time.Duration
	nextLeft  int
}

func (d *playModeTestDecoder) Next() (ui.VideoFrame, error) {
	if d.nextLeft <= 0 {
		return ui.VideoFrame{}, io.EOF
	}
	d.nextLeft--
	return ui.VideoFrame{Image: image.NewRGBA(image.Rect(0, 0, 2, 2)), Duration: time.Second}, nil
}

func (d *playModeTestDecoder) Rewind() error {
	d.seekCalls = append(d.seekCalls, 0)
	d.nextLeft = 1
	return nil
}

func (d *playModeTestDecoder) Seek(at time.Duration) (time.Duration, error) {
	d.seekCalls = append(d.seekCalls, at)
	d.nextLeft = 1
	return 0, nil
}

// newEndedTestController 造一个已播到末尾的无窗口控制器，便于直接测 Ended 分派。
func newEndedTestController(t *testing.T, mode int) (*Controller, *playModeTestDecoder) {
	t.Helper()
	dec := &playModeTestDecoder{nextLeft: 1}
	player, err := ui.NewVideoPlayer(dec)
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	t.Cleanup(func() { player.Close() })
	player.Seek(time.Second) // 到 1 秒末尾进入 Ended
	if !player.Ended() {
		t.Fatal("test player should be ended")
	}
	dec.seekCalls = nil

	c := newViewTestController()
	c.Player = player
	c.Path = `D:\vids\b.mp4`
	c.siblings = []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`}
	c.prefs.PlayMode = mode
	c.prefs.LoopPlay = domain.PlayModeLoopPlay(mode)
	c.loop = c.prefs.LoopPlay
	c.loopOn.Set(c.loop)
	c.loopLbl.Set(domain.PlayModeLabel(mode))
	return c, dec
}

// 心跳 Ended 分派：三种模式分别切文件 / Seek(0) 重播 / 唤出控件并只提示一次。
func TestEndedDispatchByPlayMode(t *testing.T) {
	c, dec := newEndedTestController(t, domain.PlayModeSequential)
	var opened string
	c.onOpenPath = func(p string) { opened = p }
	c.handleEnded()
	if opened != `D:\vids\a.mp4` {
		t.Errorf("sequential ended opened = %q, want a.mp4 (wrap)", opened)
	}
	if len(dec.seekCalls) != 0 {
		t.Errorf("sequential ended should not seek: %v", dec.seekCalls)
	}

	c, dec = newEndedTestController(t, domain.PlayModeRepeatOne)
	c.onOpenPath = func(p string) { t.Errorf("repeat-one should not open %q", p) }
	c.handleEnded()
	if len(dec.seekCalls) != 1 || dec.seekCalls[0] != 0 {
		t.Errorf("repeat-one seek calls = %v, want [0]", dec.seekCalls)
	}
	if c.Player.Ended() {
		t.Error("repeat-one should clear ended state")
	}

	c, dec = newEndedTestController(t, domain.PlayModeStop)
	c.onOpenPath = func(p string) { t.Errorf("stop should not open %q", p) }
	c.autoHide.Hide()
	c.controlsOn.Set(false)
	c.handleEnded()
	if len(dec.seekCalls) != 0 || !c.endedHandled || !c.controlsOn.Peek() {
		t.Errorf("stop ended = seek %v handled %v controls %v", dec.seekCalls, c.endedHandled, c.controlsOn.Peek())
	}
	if msg := c.osd.Peek(); !strings.Contains(msg, "播放结束") {
		t.Errorf("stop OSD = %q", msg)
	}
	c.osd.Set("")
	c.handleEnded()
	if c.osd.Peek() != "" {
		t.Errorf("stop should notify only once, got %q", c.osd.Peek())
	}
}

// L 键与播放模式联动，设置/OSD 同步，且新模式随 Dispose 的 savePrefs 写回。
func TestToggleLoopAndPlayModePersistence(t *testing.T) {
	c, _ := newEndedTestController(t, domain.PlayModeSequential)
	var saved []domain.VideoPrefs
	c.savePrefs = func(p domain.VideoPrefs) { saved = append(saved, p) }

	c.dispatch("toggle-loop")
	if c.prefs.PlayMode != domain.PlayModeStop || c.prefs.LoopPlay || c.loop ||
		c.loopOn.Get() || c.loopLbl.Peek() != "播完停止" || !strings.Contains(c.osd.Peek(), "播完停止") {
		t.Errorf("toggle-loop to stop: prefs=%+v loop=%v lbl=%q osd=%q",
			c.prefs, c.loop, c.loopLbl.Peek(), c.osd.Peek())
	}
	c.dispatch("toggle-loop")
	if c.prefs.PlayMode != domain.PlayModeSequential || !c.prefs.LoopPlay ||
		!c.loop || !c.loopOn.Get() || c.loopLbl.Peek() != "同目录连播" {
		t.Errorf("toggle-loop back: prefs=%+v loop=%v lbl=%q", c.prefs, c.loop, c.loopLbl.Peek())
	}

	c.setPlayMode(domain.PlayModeRepeatOne)
	if c.prefs.PlayMode != domain.PlayModeRepeatOne || c.prefs.LoopPlay || c.loopOn.Get() {
		t.Errorf("repeat-one state not synced: %+v", c.prefs)
	}
	c.dispatch("toggle-loop")
	if c.prefs.PlayMode != domain.PlayModeSequential {
		t.Errorf("L from repeat-one = %d, want sequential", c.prefs.PlayMode)
	}

	c.setPlayMode(domain.PlayModeRepeatOne)
	c.Dispose()
	if len(saved) != 1 || saved[0].PlayMode != domain.PlayModeRepeatOne || saved[0].LoopPlay {
		t.Errorf("Dispose did not persist mode: %+v", saved)
	}
}

// NewController 按传入偏好初始化连播信号与底栏模式文案。
func TestNewControllerInitialPlayMode(t *testing.T) {
	dec := &playModeTestDecoder{nextLeft: 1}
	player, err := ui.NewVideoPlayer(dec)
	if err != nil {
		t.Fatalf("NewVideoPlayer: %v", err)
	}
	defer player.Close()
	prefs := domain.DefaultPrefs()
	prefs.PlayMode = domain.PlayModeRepeatOne
	c := NewController(`D:\vids\a.mp4`, player, domain.KeyMap{}, prefs, nil, nil)
	if c.prefs.PlayMode != domain.PlayModeRepeatOne || c.prefs.LoopPlay ||
		c.loop || c.loopOn.Get() || c.loopLbl.Peek() != "单文件循环" {
		t.Errorf("initial mode not synced: mode=%d loop=%v lbl=%q",
			c.prefs.PlayMode, c.loop, c.loopLbl.Peek())
	}
}
