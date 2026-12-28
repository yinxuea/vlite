package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 右键/溢出菜单提供「音轨」与「字幕轨道」子菜单，字幕轨道可直接选中切换。
func TestTrackSubmenus(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "Movie.zh.srt")
	if err := os.WriteFile(sub, []byte("1\n00:00:00,000 --> 00:00:02,000\n你好\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newViewTestController()
	c.Path = filepath.Join(dir, "Movie.mp4")
	c.SetSubtitleCandidates([]string{sub})
	c.audioTracks = []platform.AudioTrack{
		{Index: 0, Language: "eng", Selected: true},
		{Index: 1, Language: "zho", Selected: false},
	}
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	tt.RightClickAt(ui.Point{X: 300, Y: 250})

	menu := tt.SystemMenu()
	if menu == nil {
		t.Fatal("右键菜单未显示")
	}
	foundAudio := false
	for _, it := range menu.Items {
		if it.Label == "音轨" && it.Submenu != nil {
			foundAudio = true
			var labels []string
			for _, subItem := range it.Submenu.Items {
				labels = append(labels, subItem.Label)
			}
			// 无真实 Player 时 RefreshAudioTracks 会清空列表，显示禁用说明。
			if len(labels) == 0 {
				t.Error("音轨子菜单应至少有一条说明或音轨项")
			}
		}
	}
	if !foundAudio {
		t.Error("右键菜单缺少「音轨」子菜单")
	}
	if err := tt.ChooseMenuItem("字幕轨道", "Movie.zh"); err != nil {
		t.Fatalf("选择字幕轨道失败: %v", err)
	}
	if c.subtitlePath != sub || !c.subtitleOn.Get() {
		t.Errorf("字幕轨道未切换: path=%q on=%v", c.subtitlePath, c.subtitleOn.Get())
	}
	// 无音轨时子菜单显示禁用说明，不报错。
	c2 := newViewTestController()
	tt2 := ui.NewTester(c2.View(), 960, 600)
	tt2.Frame()
	tt2.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt2.ChooseMenuItem("音轨", "当前视频没有可切换的音轨"); err == nil {
		t.Error("无音轨说明项应为禁用状态")
	}
}

// 右键「倍速…」应是可用的子菜单，点选具体档位立即生效。
func TestRateSubmenu(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("倍速…", "倍速 1.5×"); err != nil {
		t.Fatalf("右键倍速子菜单点选失败: %v", err)
	}
	if c.speed != domain.SpeedFromValue(1.5) || c.prefs.Rate != 1.5 || c.speedLbl.Peek() != "1.5×" {
		t.Errorf("倍速未生效: speed=%d rate=%v label=%q", c.speed, c.prefs.Rate, c.speedLbl.Peek())
	}
}

// 内嵌字幕轨的菜单文案明确标注系统渲染（不进截图烧录）。
func TestEmbeddedSubtitleTrackLabel(t *testing.T) {
	if got := domain.EmbeddedSubtitleTrackLabel("简体中文", "zho", 4); got != "内嵌 简体中文（系统渲染） · 5" {
		t.Errorf("内嵌字幕轨文案 = %q", got)
	}
	if got := domain.EmbeddedSubtitleTrackLabel("", "eng", 0); got != "内嵌 英语（系统渲染） · 1" {
		t.Errorf("内嵌字幕轨文案（无名称） = %q", got)
	}
}

// 内嵌字幕轨加载后进入同一套字幕查询/偏移/渲染链路。
func TestLoadEmbeddedSubtitle(t *testing.T) {
	c := newViewTestController()
	c.Path = filepath.Join(t.TempDir(), "movie.mkv")
	c.embeddedTracks = []domain.EmbeddedSubtitleTrack{
		{Index: 0, Codec: "S_TEXT/UTF8", Language: "zho", Name: "简体中文", Cues: []domain.SubtitleCue{
			{Start: 500 * time.Millisecond, End: 2 * time.Second, Text: "内嵌字幕一"},
		}},
	}
	c.embeddedTrackPath = c.Path
	c.LoadEmbeddedSubtitle(0)
	if !c.subtitleOn.Get() || c.subtitlePath != "" || c.embeddedTrackIndex != 0 {
		t.Errorf("内嵌字幕未启用: on=%v path=%q idx=%d", c.subtitleOn.Get(), c.subtitlePath, c.embeddedTrackIndex)
	}
	// 直接把 cues 接入 SubtitleAt，验证 0.5 秒偏移与富文本同步。
	if got := domain.SubtitleAt(c.subtitleCues, time.Second); got != "内嵌字幕一" {
		t.Errorf("SubtitleAt = %q", got)
	}
	// 外挂字幕加载后应清除内嵌轨选中状态。
	sub := filepath.Join(filepath.Dir(c.Path), "movie.srt")
	if err := os.WriteFile(sub, []byte("1\n00:00:00,000 --> 00:00:02,000\n外挂\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.LoadSubtitle(sub)
	if c.embeddedTrackIndex != -1 || c.subtitlePath != sub {
		t.Errorf("外挂字幕未接管: idx=%d path=%q", c.embeddedTrackIndex, c.subtitlePath)
	}
}

// 右键「字幕轨道」子菜单列出容器提取的内嵌字幕轨，点选后进入同一套渲染链路。
func TestChooseEmbeddedSubtitleMenuItem(t *testing.T) {
	// 最小 MKV：一条 S_TEXT/UTF8 字幕轨 + 一个 Cluster 字幕块。
	el := func(id uint32, data []byte) []byte {
		var out []byte
		switch {
		case id <= 0xFF:
			out = []byte{byte(id)}
		case id <= 0xFFFF:
			out = []byte{byte(id >> 8), byte(id)}
		default:
			out = []byte{byte(id >> 16), byte(id >> 8), byte(id)}
		}
		out = append(out, byte(0x80|len(data)))
		return append(out, data...)
	}
	entry := append(el(0xD7, []byte{1}), el(0x83, []byte{17})...)
	entry = append(entry, el(0x86, []byte("S_TEXT/UTF8"))...)
	entry = append(entry, el(0x22B59C, []byte("zho"))...)
	block := []byte{0x81, 0x00, 0x00, 0x80}
	block = append(block, []byte("内嵌字幕显示")...)
	cluster := append(el(0xE7, []byte{0x00}), el(0xA3, block)...)
	// Tracks(0x1654AE6B) → TrackEntry(0xAE) + Cluster(0x1F43B675)。
	trackEntry := append([]byte{0xAE, byte(0x80 | len(entry))}, entry...)
	tracks := []byte{0x16, 0x54, 0xAE, 0x6B, byte(0x80 | len(trackEntry))}
	tracks = append(tracks, trackEntry...)
	cl := []byte{0x1F, 0x43, 0xB6, 0x75, byte(0x80 | len(cluster))}
	cl = append(cl, cluster...)
	content := append(tracks, cl...)
	mkv := append([]byte{0x18, 0x53, 0x80, 0x67, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, content...)
	path := filepath.Join(t.TempDir(), "embedded.mkv")
	if err := os.WriteFile(path, mkv, 0o644); err != nil {
		t.Fatal(err)
	}

	c := newViewTestController()
	c.Path = path
	if got := domain.ExtractEmbeddedSubtitles(path); len(got) != 1 {
		t.Fatalf("测试前置：应提取出 1 条内嵌字幕轨，实际 %+v", got)
	}
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("字幕轨道", "内嵌 UTF8（中文） · 1"); err != nil {
		t.Fatalf("字幕轨道子菜单缺少或无法点选内嵌轨: %v", err)
	}
	if !c.subtitleOn.Get() || c.embeddedTrackIndex != 0 || len(c.subtitleCues) != 1 {
		t.Fatalf("内嵌字幕未加载: on=%v idx=%d cues=%+v", c.subtitleOn.Get(), c.embeddedTrackIndex, c.subtitleCues)
	}
	if got := domain.SubtitleAt(c.subtitleCues, 500*time.Millisecond); got != "内嵌字幕显示" {
		t.Errorf("字幕文本 = %q", got)
	}
}

// 拖入外挂字幕文件直接加载，不需要先打开文件选择框。
func TestDropSubtitleLoads(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "Movie.zh.ass")
	ass := "[Events]\nFormat: Start, End, Text\nDialogue: 0:00:00.00,0:00:02.00,拖入字幕\n"
	if err := os.WriteFile(sub, []byte(ass), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newViewTestController()
	c.Path = filepath.Join(dir, "Movie.mp4")
	c.handleFileDrop([]string{sub})
	if c.subtitlePath != sub || !c.subtitleOn.Get() || len(c.subtitleCues) != 1 || c.subtitleCues[0].Text != "拖入字幕" {
		t.Errorf("拖入字幕未加载: path=%q on=%v cues=%+v", c.subtitlePath, c.subtitleOn.Get(), c.subtitleCues)
	}
	// 拖入视频仍走换片链路，不被字幕分支抢占。
	c.handleFileDrop([]string{sub, filepath.Join(dir, "Other.mp4")})
	if c.subtitlePath != sub {
		t.Error("视频优先分支不应改动已加载字幕")
	}
}
