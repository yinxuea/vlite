package shell

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

func TestUpdateStatusText(t *testing.T) {
	info := UpdateInfo{Tag: "v0.2.0", Available: true}
	cases := []struct {
		name string
		st   UpdateState
		want string
	}{
		{"idle", UpdateState{Phase: UpdateIdle}, "通过 GitHub 公开仓库检查新版本"},
		{"checking", UpdateState{Phase: UpdateChecking}, "正在向 GitHub 查询最新版本…"},
		{"up to date", UpdateState{Phase: UpdateUpToDate, Info: UpdateInfo{Tag: "v0.1.4"}}, "已是最新版本（" + core.DisplayVersion() + "）。"},
		{"available", UpdateState{Phase: UpdateAvailable, Info: info}, "发现新版本 v0.2.0（当前 " + core.DisplayVersion() + "）。"},
		{"downloading", UpdateState{Phase: UpdateDownloading, Info: info, Done: 5 << 20, Total: 10 << 20}, "正在下载 v0.2.0… 50%（5.0 MB / 10.0 MB）"},
		{"downloading small", UpdateState{Phase: UpdateDownloading, Info: info, Done: 512 << 10, Total: 1 << 20}, "正在下载 v0.2.0… 50%（512 KB / 1.0 MB）"},
		{"downloading unknown total", UpdateState{Phase: UpdateDownloading, Info: info, Done: 5 << 20}, "正在下载 v0.2.0… 已下载 5.0 MB"},
		{"downloaded", UpdateState{Phase: UpdateDownloaded, Info: info}, "v0.2.0 已下载并通过 SHA-256 校验，点击「重启并安装」完成更新。"},
		{"installing", UpdateState{Phase: UpdateInstalling}, "正在重启并安装更新…"},
		{"error with reason", UpdateState{Phase: UpdateError, Err: "下载更新失败：HTTP 500"}, "更新失败：下载更新失败：HTTP 500"},
		{"error without reason", UpdateState{Phase: UpdateError}, "更新失败，请稍后重试。"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := UpdateStatusText(tc.st)
			if !strings.Contains(got, tc.want) {
				t.Errorf("UpdateStatusText = %q, want containing %q", got, tc.want)
			}
		})
	}
}

func TestUpdateProgress(t *testing.T) {
	cases := []struct {
		done, total int64
		want        float64
	}{
		{0, 0, 0},
		{5, 0, 0},
		{0, 10, 0},
		{5, 10, 0.5},
		{10, 10, 1},
		{20, 10, 1},
		{-1, 10, 0},
	}
	for _, c := range cases {
		if got := UpdateProgress(UpdateState{Done: c.done, Total: c.total}); got != c.want {
			t.Errorf("UpdateProgress(%d,%d) = %v, want %v", c.done, c.total, got, c.want)
		}
	}
	// 下载完成即 100%，不依赖总字节数（网页通道不会预先知道资产大小）。
	if got := UpdateProgress(UpdateState{Phase: UpdateDownloaded}); got != 1 {
		t.Errorf("UpdateProgress(downloaded) = %v, want 1", got)
	}
}

func TestSidebarUpdateLabel(t *testing.T) {
	info := UpdateInfo{Tag: "v0.2.0", Available: true}
	cases := []struct {
		name string
		st   UpdateState
		want string
	}{
		{"idle", UpdateState{Phase: UpdateIdle}, "尚未检查更新"},
		{"checking", UpdateState{Phase: UpdateChecking}, "正在检查更新…"},
		{"up to date", UpdateState{Phase: UpdateUpToDate}, "已是最新版本"},
		{"available", UpdateState{Phase: UpdateAvailable, Info: info}, "发现新版本 v0.2.0"},
		{"available without tag", UpdateState{Phase: UpdateAvailable}, "发现新版本"},
		{"downloading known total", UpdateState{Phase: UpdateDownloading, Info: info, Done: 5, Total: 10}, "正在下载更新 50%"},
		{"downloading unknown total", UpdateState{Phase: UpdateDownloading, Info: info}, "正在下载更新…"},
		{"downloaded", UpdateState{Phase: UpdateDownloaded, Info: info, Staged: "x"}, "更新已就绪"},
		{"installing", UpdateState{Phase: UpdateInstalling, Info: info}, "正在重启更新…"},
		{"error", UpdateState{Phase: UpdateError, Info: info}, "更新失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sidebarUpdateLabel(tc.st); got != tc.want {
				t.Errorf("sidebarUpdateLabel = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSidebarUpdateToneAndInstallable(t *testing.T) {
	toneCases := []struct {
		st   UpdateState
		want updateTone
	}{
		{UpdateState{Phase: UpdateIdle}, updateToneNeutral},
		{UpdateState{Phase: UpdateChecking}, updateToneNeutral},
		{UpdateState{Phase: UpdateUpToDate}, updateToneSuccess},
		{UpdateState{Phase: UpdateAvailable}, updateToneAccent},
		{UpdateState{Phase: UpdateDownloading}, updateToneAccent},
		{UpdateState{Phase: UpdateDownloaded}, updateToneAccent},
		{UpdateState{Phase: UpdateInstalling}, updateToneAccent},
		{UpdateState{Phase: UpdateError}, updateToneDanger},
	}
	for _, c := range toneCases {
		if got := sidebarUpdateTone(c.st); got != c.want {
			t.Errorf("sidebarUpdateTone(%s) = %v, want %v", c.st.Phase, got, c.want)
		}
	}
	installable := []struct {
		st   UpdateState
		want bool
	}{
		{UpdateState{Phase: UpdateIdle}, false},
		{UpdateState{Phase: UpdateAvailable}, false},
		{UpdateState{Phase: UpdateDownloading, Staged: "x"}, false},
		{UpdateState{Phase: UpdateDownloaded}, false}, // 没有暂存路径不算就绪
		{UpdateState{Phase: UpdateDownloaded, Staged: "x"}, true},
		{UpdateState{Phase: UpdateError, Staged: "x"}, true},
		{UpdateState{Phase: UpdateError}, false},
		{UpdateState{Phase: UpdateInstalling, Staged: "x"}, false},
	}
	for _, c := range installable {
		if got := updateInstallable(c.st); got != c.want {
			t.Errorf("updateInstallable(%s, staged=%q) = %v, want %v", c.st.Phase, c.st.Staged, got, c.want)
		}
	}
}

func TestSidebarUpdateAction(t *testing.T) {
	info := UpdateInfo{Tag: "v0.2.0", Available: true}
	cases := []struct {
		name string
		st   UpdateState
		want updateFooterAction
	}{
		{"idle", UpdateState{Phase: UpdateIdle}, footerActionNone},
		{"checking", UpdateState{Phase: UpdateChecking}, footerActionNone},
		{"up to date", UpdateState{Phase: UpdateUpToDate}, footerActionNone},
		{"available", UpdateState{Phase: UpdateAvailable, Info: info}, footerActionDownload},
		{"downloading", UpdateState{Phase: UpdateDownloading, Info: info}, footerActionNone},
		{"downloaded", UpdateState{Phase: UpdateDownloaded, Info: info, Staged: "x"}, footerActionInstall},
		{"downloaded without staged", UpdateState{Phase: UpdateDownloaded, Info: info}, footerActionNone},
		{"install failed with staged", UpdateState{Phase: UpdateError, Info: info, Staged: "x"}, footerActionInstall},
		{"download failed without staged", UpdateState{Phase: UpdateError, Info: info}, footerActionRetryDownload},
		{"check failed", UpdateState{Phase: UpdateError}, footerActionNone},
		{"installing", UpdateState{Phase: UpdateInstalling, Info: info, Staged: "x"}, footerActionNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sidebarUpdateAction(c.st); got != c.want {
				t.Errorf("sidebarUpdateAction = %v, want %v", got, c.want)
			}
		})
	}
}

// 侧栏左下角：状态文案/按钮随更新状态变化；整卡点击进入设置页更新分区；
// 下载完成后可直接从侧栏点「重启更新」。
func TestSidebarUpdateFooter(t *testing.T) {
	var checked, downloaded, installed int
	var installedPath string
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	a.SetUpdateHandler(
		func() { checked++ },
		func() { downloaded++ },
		func(staged string) { installed++; installedPath = staged },
	)
	tt := ui.NewTester(View(a), 1040, 720)

	if !tt.HasText("尚未检查更新") {
		t.Errorf("idle footer status missing: %q", tt.Texts())
	}
	if !tt.HasText(core.DisplayVersion()) {
		t.Errorf("footer version missing: %q", tt.Texts())
	}
	// 点击整张卡片：从工作台跳到设置页（更新分区在页面上部）。
	if err := tt.Click("查看更新"); err != nil {
		t.Fatalf("click footer card: %v", err)
	}
	if a.Page.Get() != PageSettings {
		t.Fatalf("page = %v, want settings", a.Page.Get())
	}

	info := UpdateInfo{Tag: "v0.2.0", Available: true}
	a.SetPage(PageDashboard)
	a.SetUpdateState(UpdateState{Phase: UpdateAvailable, Info: info})
	tt.Frame()
	if !tt.HasText("发现新版本 v0.2.0") {
		t.Errorf("available footer status missing: %q", tt.Texts())
	}
	if !tt.HasExactText("下载更新") {
		t.Errorf("download shortcut should appear in footer when update is available: %q", tt.Texts())
	}
	if err := tt.Click("下载更新"); err != nil {
		t.Fatalf("click footer download: %v", err)
	}
	if downloaded != 1 {
		t.Errorf("footer download = %d, want 1", downloaded)
	}
	if tt.HasExactText("重启更新") {
		t.Errorf("restart button should not appear before download completes: %q", tt.Texts())
	}

	a.SetUpdateState(UpdateState{Phase: UpdateDownloading, Info: info, Done: 5 << 20, Total: 10 << 20})
	tt.Frame()
	if !tt.HasText("正在下载更新 50%") {
		t.Errorf("downloading footer status missing: %q", tt.Texts())
	}

	staged := `C:\Users\me\AppData\Local\Temp\VLite-updates\v0.2.0\vlite.exe`
	a.SetUpdateState(UpdateState{Phase: UpdateDownloaded, Info: info, Staged: staged, Done: 10 << 20, Total: 10 << 20})
	tt.Frame()
	if !tt.HasExactText("更新已就绪") || !tt.HasExactText("重启更新") {
		t.Errorf("ready footer state missing: %q", tt.Texts())
	}
	if err := tt.Click("重启更新"); err != nil {
		t.Fatalf("click footer restart: %v", err)
	}
	if installed != 1 || installedPath != staged {
		t.Errorf("footer restart = %d, path %q; want 1, %q", installed, installedPath, staged)
	}

	// 安装失败但暂存包还在：侧栏仍给「重启更新」，状态是失败。
	a.SetUpdateState(UpdateState{Phase: UpdateError, Info: info, Staged: staged, Err: "当前程序所在目录不可写"})
	tt.Frame()
	if !tt.HasExactText("更新失败") || !tt.HasExactText("重启更新") {
		t.Errorf("failed install footer state missing: %q", tt.Texts())
	}
	// 下载失败且无暂存包：额度/网络问题后可直接重试下载。
	a.SetUpdateState(UpdateState{Phase: UpdateError, Info: info, Err: "下载更新失败：HTTP 500"})
	tt.Frame()
	if !tt.HasExactText("更新失败") || !tt.HasExactText("重试下载") {
		t.Errorf("failed download footer state missing: %q", tt.Texts())
	}
	if err := tt.Click("重试下载"); err != nil {
		t.Fatalf("click footer retry download: %v", err)
	}
	if downloaded != 2 {
		t.Errorf("footer retry download = %d, want 2", downloaded)
	}
	// 安装中不再显示重启按钮，避免重复触发。
	a.SetUpdateState(UpdateState{Phase: UpdateInstalling, Info: info, Staged: staged})
	tt.Frame()
	if tt.HasExactText("重启更新") {
		t.Errorf("restart button should be hidden while installing: %q", tt.Texts())
	}
	// 最新版本：显示已是最新，无重启按钮。
	a.SetUpdateState(UpdateState{Phase: UpdateUpToDate})
	tt.Frame()
	if !tt.HasExactText("已是最新版本") || tt.HasExactText("重启更新") {
		t.Errorf("up-to-date footer state wrong: %q", tt.Texts())
	}
	_ = checked
}

// 200px 侧栏内：状态文案与「重启更新」按钮不能溢出侧栏，也不能互相重叠。
func TestSidebarUpdateFooterFits(t *testing.T) {
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	info := UpdateInfo{Tag: "v0.2.0", Available: true}
	tt := ui.NewTester(View(a), 1040, 720)

	a.SetUpdateState(UpdateState{Phase: UpdateAvailable, Info: info})
	tt.Frame()
	status, ok := tt.Find("发现新版本 v0.2.0")
	if !ok {
		t.Fatal("available footer status not laid out")
	}
	if status.X < 0 || status.X+status.W > 200.5 {
		t.Errorf("footer status overflows sidebar: %+v", status)
	}
	download, ok := tt.Find("下载更新")
	if !ok {
		t.Fatal("footer download button not laid out")
	}
	if download.X < 0 || download.X+download.W > 200.5 {
		t.Errorf("footer download button overflows sidebar: %+v", download)
	}
	if status.X < download.X+download.W && download.X < status.X+status.W &&
		status.Y < download.Y+download.H && download.Y < status.Y+status.H {
		t.Errorf("footer status and download button overlap: status=%+v download=%+v", status, download)
	}
	version, ok := tt.Find(core.DisplayVersion())
	if !ok {
		t.Fatal("footer version not laid out")
	}
	if version.X < 0 || version.X+version.W > 200.5 {
		t.Errorf("footer version overflows sidebar: %+v", version)
	}

	a.SetUpdateState(UpdateState{Phase: UpdateDownloaded, Info: info, Staged: `C:\x\vlite.exe`})
	tt.Frame()
	ready, ok := tt.Find("更新已就绪")
	if !ok {
		t.Fatal("ready footer status not laid out")
	}
	restart, ok := tt.Find("重启更新")
	if !ok {
		t.Fatal("footer restart button not laid out")
	}
	for name, r := range map[string]ui.Rect{"ready": ready, "restart": restart} {
		if r.X < 0 || r.X+r.W > 200.5 {
			t.Errorf("%s overflows sidebar: %+v", name, r)
		}
	}
	if ready.X < restart.X+restart.W && restart.X < ready.X+ready.W &&
		ready.Y < restart.Y+restart.H && restart.Y < ready.Y+ready.H {
		t.Errorf("footer status and restart button overlap: ready=%+v restart=%+v", ready, restart)
	}
}

// 设置页「窗口」分区：默认关闭主窗口隐藏到托盘；点开关可改为直接退出并立即落盘。
func TestSettingsCloseToTraySwitch(t *testing.T) {
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	tt := ui.NewTester(View(a), 1040, 1000)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("关闭主窗口时隐藏到托盘") {
		t.Fatalf("close-to-tray setting missing: %q", tt.Texts())
	}
	if !a.Config().CloseToTray {
		t.Fatal("close_to_tray should default to true (hide to tray)")
	}
	if err := tt.Click("关闭主窗口时隐藏到托盘"); err != nil {
		t.Fatalf("click close-to-tray switch: %v", err)
	}
	if a.Config().CloseToTray {
		t.Error("clicking the switch should turn close_to_tray off (direct close)")
	}
}

// 设置页更新分区：按钮随状态机切换，回调接到宿主；进度/状态文本随信号刷新。
func TestSettingsUpdateSection(t *testing.T) {
	var checked, downloaded, installed int
	var installedPath string
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	a.SetUpdateHandler(
		func() { checked++ },
		func() { downloaded++ },
		func(staged string) { installed++; installedPath = staged },
	)
	tt := ui.NewTester(View(a), 1040, 1100)

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"更新", "软件更新", "检查更新", "启动时自动检查更新", core.DisplayVersion()} {
		if !tt.HasText(want) {
			t.Errorf("settings missing %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if checked != 1 {
		t.Fatalf("check callback count = %d, want 1", checked)
	}

	info := UpdateInfo{Tag: "v0.2.0", AssetName: "vlite-v0.2.0-x86_64-windows.zip", AssetSize: 10 << 20, Available: true}
	a.SetUpdateState(UpdateState{Phase: UpdateAvailable, Info: info})
	tt.Frame()
	if !tt.HasText("发现新版本 v0.2.0（当前 " + core.DisplayVersion() + "）。") {
		t.Errorf("available status missing: %q", tt.Texts())
	}
	if err := tt.Click("下载更新"); err != nil {
		t.Fatal(err)
	}
	if downloaded != 1 {
		t.Fatalf("download callback count = %d, want 1", downloaded)
	}

	a.SetUpdateState(UpdateState{Phase: UpdateDownloading, Info: info, Done: 5 << 20, Total: 10 << 20})
	tt.Frame()
	if !tt.HasText("正在下载 v0.2.0… 50%（5.0 MB / 10.0 MB）") {
		t.Errorf("downloading status missing: %q", tt.Texts())
	}
	if tt.HasExactText("下载更新") {
		t.Errorf("download button should be gone while downloading: %q", tt.Texts())
	}

	a.SetUpdateState(UpdateState{Phase: UpdateDownloaded, Info: info, Staged: `C:\Users\me\AppData\Local\Temp\VLite-updates\v0.2.0\vlite.exe`, Done: 10 << 20, Total: 10 << 20})
	tt.Frame()
	if !tt.HasText("重启并安装") {
		t.Errorf("install button missing: %q", tt.Texts())
	}
	if err := tt.Click("重启并安装"); err != nil {
		t.Fatal(err)
	}
	if installed != 1 || !strings.HasSuffix(installedPath, `vlite.exe`) {
		t.Errorf("install callback = %d, path %q", installed, installedPath)
	}

	a.SetUpdateState(UpdateState{Phase: UpdateError, Info: info, Err: "下载更新失败：HTTP 500"})
	tt.Frame()
	if !tt.HasText("更新失败：下载更新失败：HTTP 500") {
		t.Errorf("error status missing: %q", tt.Texts())
	}
	if !tt.HasText("重试下载") {
		t.Errorf("retry button missing: %q", tt.Texts())
	}

	// 安装失败但暂存文件仍在：应提供重试安装，而不是让用户重新下载。
	a.SetUpdateState(UpdateState{Phase: UpdateError, Info: info, Staged: `C:\Users\me\AppData\Local\Temp\VLite-updates\v0.2.0\vlite.exe`, Err: "当前程序所在目录不可写"})
	tt.Frame()
	if !tt.HasText("重启并安装") {
		t.Errorf("retry install button missing: %q", tt.Texts())
	}
	if !tt.HasText("重试下载") {
		t.Errorf("download retry should remain available when an install fails: %q", tt.Texts())
	}
}

// 窄窗（最小宽度 840）下更新分区的状态文本与动作按钮必须留在窗口内且互不重叠。
func TestUpdateSectionLayoutFits(t *testing.T) {
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	a.SetPage(PageSettings)
	info := UpdateInfo{Tag: "v0.2.0", AssetName: "vlite-v0.2.0-x86_64-windows.zip", AssetSize: 10 << 20, Available: true}
	tt := ui.NewTester(View(a), 840, 720)

	phases := []UpdateState{
		{Phase: UpdateAvailable, Info: info},
		{Phase: UpdateDownloading, Info: info, Done: 5 << 20, Total: 10 << 20},
		{Phase: UpdateDownloaded, Info: info, Staged: `C:\x\vlite.exe`, Done: 10 << 20, Total: 10 << 20},
		{Phase: UpdateError, Info: info, Staged: `C:\x\vlite.exe`, Err: "当前程序所在目录不可写"},
	}
	for _, st := range phases {
		a.SetUpdateState(st)
		tt.Frame()
		check, ok := tt.Find("检查更新")
		if !ok {
			t.Fatalf("phase %s: check button not laid out", st.Phase)
		}
		if check.X < 0 || check.X+check.W > 840 {
			t.Errorf("phase %s: check button overflows window: %+v", st.Phase, check)
		}
		var secondary ui.Rect
		var secondaryText string
		switch st.Phase {
		case UpdateAvailable:
			secondaryText = "下载更新"
		case UpdateDownloaded, UpdateError:
			secondaryText = "重启并安装"
		}
		if secondaryText == "" {
			continue
		}
		secondary, ok = tt.Find(secondaryText)
		if !ok {
			t.Fatalf("phase %s: %q button not laid out", st.Phase, secondaryText)
		}
		if secondary.X < 0 || secondary.X+secondary.W > 840 {
			t.Errorf("phase %s: %q overflows window: %+v", st.Phase, secondaryText, secondary)
		}
		if check.X < secondary.X+secondary.W && secondary.X < check.X+check.W &&
			check.Y < secondary.Y+secondary.H && secondary.Y < check.Y+check.H {
			t.Errorf("phase %s: buttons overlap: check=%+v secondary=%+v", st.Phase, check, secondary)
		}
		if st.Phase == UpdateError && st.Staged != "" {
			retry, ok := tt.Find("重试下载")
			if !ok {
				t.Fatalf("phase %s: retry download button not laid out", st.Phase)
			}
			if retry.X < 0 || retry.X+retry.W > 840 {
				t.Errorf("phase %s: retry download overflows window: %+v", st.Phase, retry)
			}
		}
	}
}
