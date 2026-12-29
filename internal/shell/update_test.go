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
	if tt.HasText("下载更新") {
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
