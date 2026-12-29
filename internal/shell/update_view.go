package shell

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
)

// updateSection 渲染设置页的「更新」分区：版本状态、检查更新、下载更新、重启并安装，
// 以及启动时自动检查更新的开关（只提示，不自动下载或安装）。
func (a *AppState) updateSection() {
	progressStyle := s.Of(s.Width(s.Fill), s.Height(4), s.Radius(2), s.Background(cSubtle), s.TextColor(cAccent))
	actionRowStyle := s.Of(s.Gap(8), s.Align(s.Center), s.Wrap(true), s.NoShrink(true))
	ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
		ui.Text("更新").Style(sectionTitleStyle)
		ui.Column().Style(settingsCardStyle).Children(func() {
			ui.Row().Style(settingRowStyle).Children(func() {
				ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(4))).Children(func() {
					ui.Row().Style(s.Of(s.Wrap(true), s.Align(s.Center), s.Gap(8))).Children(func() {
						ui.Text("软件更新").Style(settingTitle)
						ui.Text(core.DisplayVersion()).Style(chipStyle).Label("当前版本")
						ui.DynamicOn(func() UpdatePhase { return a.Update.Get().Phase }, func(phase UpdatePhase) {
							if phase == UpdateAvailable || phase == UpdateDownloading || phase == UpdateDownloaded {
								ui.Text(a.Update.Get().Info.Tag).Style(chipStyle).Label("最新版本")
							}
						})
					})
					ui.Text(func() string { return UpdateStatusText(a.Update.Get()) }).Style(settingDesc).Label("更新状态")
					ui.DynamicOn(func() UpdatePhase { return a.Update.Get().Phase }, func(phase UpdatePhase) {
						if phase == UpdateDownloading || phase == UpdateDownloaded {
							ui.ProgressBar(func() float64 { return UpdateProgress(a.Update.Get()) }).
								Label("更新下载进度").Style(progressStyle)
						}
					})
				})
				ui.Row().Style(actionRowStyle).Children(func() {
					busy := func() bool {
						st := a.Update.Get()
						if st.Staged != "" {
							return true // 已有待安装的更新，不允许再检查/下载把它冲掉
						}
						switch st.Phase {
						case UpdateChecking, UpdateDownloading, UpdateDownloaded, UpdateInstalling:
							return true
						}
						return false
					}
					ui.Button(func() string {
						if a.Update.Get().Phase == UpdateChecking {
							return "检查中…"
						}
						return "检查更新"
					}).Label("检查更新").Disabled(busy).OnClick(func() {
						if a.onUpdateCheck != nil {
							a.onUpdateCheck()
						}
					})
					// 动作按钮的 key 必须含「是否有暂存包」与「远端是否可用」：
					// 从「下载失败」切到「安装失败（有暂存包）」时阶段同为 error，只按阶段不会重建按钮。
					actionKey := func() updateActionKey {
						st := a.Update.Get()
						return updateActionKey{Phase: st.Phase, Staged: st.Staged != "", Available: st.Info.Available}
					}
					ui.DynamicOn(actionKey, func(k updateActionKey) {
						installBtn := func() {
							ui.Button("重启并安装").Label("重启并安装更新").OnClick(func() {
								st := a.Update.Get()
								if st.Staged != "" && a.onUpdateInstall != nil {
									a.onUpdateInstall(st.Staged)
								}
							})
						}
						retryDownloadBtn := func() {
							ui.Button("重试下载").Label("重试下载更新").OnClick(func() {
								if a.onUpdateDownload != nil {
									a.onUpdateDownload()
								}
							})
						}
						switch {
						case k.Phase == UpdateAvailable:
							ui.Button("下载更新").Label("下载更新").OnClick(func() {
								if a.onUpdateDownload != nil {
									a.onUpdateDownload()
								}
							})
						case k.Phase == UpdateDownloaded:
							installBtn()
						case k.Phase == UpdateError && k.Staged:
							// 安装失败（如目录不可写）：保留重试安装，同时给出重新下载的出口。
							installBtn()
							retryDownloadBtn()
						case k.Phase == UpdateError && k.Available:
							retryDownloadBtn()
						}
					})
				})
			})
			ui.Divider()
			a.switchRow("check_updates", "启动时自动检查更新", "打开应用时在后台向 GitHub 查询最新版本；只提示，不自动下载或安装。", a.cfg.CheckUpdates)
		})
	})
}
