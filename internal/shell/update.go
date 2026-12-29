package shell

import (
	"fmt"

	"github.com/yinxuea/vlite-go/internal/core"
)

// UpdatePhase 是设置页「更新」分区的状态机阶段。
// 状态变化由宿主（cmd/vlite-go）在 UI 主线程写入 AppState.Update。
type UpdatePhase string

const (
	UpdateIdle        UpdatePhase = "idle"
	UpdateChecking    UpdatePhase = "checking"
	UpdateUpToDate    UpdatePhase = "uptodate"
	UpdateAvailable   UpdatePhase = "available"
	UpdateDownloading UpdatePhase = "downloading"
	UpdateDownloaded  UpdatePhase = "downloaded"
	UpdateInstalling  UpdatePhase = "installing"
	UpdateError       UpdatePhase = "error"
)

// UpdateInfo 是 GitHub 最新 Release 的展示信息（由宿主填充）。
type UpdateInfo struct {
	Tag       string // 形如 v0.2.0
	Name      string
	Notes     string
	URL       string // Release 页面
	AssetName string
	AssetSize int64
	Available bool // 远端版本比当前新
}

// UpdateState 是设置页渲染所需的全部更新状态（纯数据，便于无窗口单测）。
type UpdateState struct {
	Phase  UpdatePhase
	Info   UpdateInfo
	Staged string // 已下载并暂存的新版 exe 路径（Phase=downloaded 时非空）
	Done   int64
	Total  int64
	Err    string
}

// updateTone 是侧栏底部更新状态点的语义色调（具体颜色由视图映射到 Fluent 令牌）。
type updateTone int

const (
	updateToneNeutral updateTone = iota
	updateToneAccent
	updateToneSuccess
	updateToneDanger
)

// sidebarUpdateLabel 是左侧栏底部更新入口的短状态文案：始终能一眼看出当前是否最新、
// 有没有发现新版本、是否在下载/可安装/失败。
func sidebarUpdateLabel(st UpdateState) string {
	switch st.Phase {
	case UpdateChecking:
		return "正在检查更新…"
	case UpdateUpToDate:
		return "已是最新版本"
	case UpdateAvailable:
		if st.Info.Tag != "" {
			return "发现新版本 " + st.Info.Tag
		}
		return "发现新版本"
	case UpdateDownloading:
		if st.Total > 0 {
			return fmt.Sprintf("正在下载更新 %s", updatePercentText(UpdateProgress(st)))
		}
		return "正在下载更新…"
	case UpdateDownloaded:
		return "更新已就绪"
	case UpdateInstalling:
		return "正在重启更新…"
	case UpdateError:
		return "更新失败"
	default:
		return "尚未检查更新"
	}
}

func sidebarUpdateTone(st UpdateState) updateTone {
	switch st.Phase {
	case UpdateAvailable, UpdateDownloading, UpdateDownloaded, UpdateInstalling:
		return updateToneAccent
	case UpdateUpToDate:
		return updateToneSuccess
	case UpdateError:
		return updateToneDanger
	default:
		return updateToneNeutral
	}
}

// updateInstallable 报告是否应提供「重启更新」入口：下载完成，或安装失败但仍保留暂存包。
func updateInstallable(st UpdateState) bool {
	if st.Staged == "" {
		return false
	}
	return st.Phase == UpdateDownloaded || st.Phase == UpdateError
}

type updateFooterAction int

const (
	footerActionNone updateFooterAction = iota
	footerActionDownload
	footerActionRetryDownload
	footerActionInstall
)

// sidebarUpdateAction 决定左下角卡片下方显示哪个快捷动作：有暂存包装最新/重试安装；
// 已发现新版本可下载；下载失败（无暂存包）可重试下载；其他状态不给按钮，点击卡片去设置页。
func sidebarUpdateAction(st UpdateState) updateFooterAction {
	switch {
	case updateInstallable(st):
		return footerActionInstall
	case st.Phase == UpdateAvailable:
		return footerActionDownload
	case st.Phase == UpdateError && st.Info.Available:
		return footerActionRetryDownload
	default:
		return footerActionNone
	}
}

// updateActionKey 是更新分区动作按钮的重建 key（阶段 + 是否已有暂存包 + 远端是否可用）。
type updateActionKey struct {
	Phase     UpdatePhase
	Staged    bool
	Available bool
}

// UpdateProgress 返回 0..1 的下载进度；总量未知时返回 0。
func UpdateProgress(st UpdateState) float64 {
	if st.Phase == UpdateDownloaded {
		return 1
	}
	if st.Total <= 0 {
		return 0
	}
	p := float64(st.Done) / float64(st.Total)
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// UpdateStatusText 生成设置页更新分区的状态说明（错误信息只放简短原因，技术细节进日志）。
func UpdateStatusText(st UpdateState) string {
	switch st.Phase {
	case UpdateChecking:
		return "正在向 GitHub 查询最新版本…"
	case UpdateUpToDate:
		return fmt.Sprintf("已是最新版本（%s）。", core.DisplayVersion())
	case UpdateAvailable:
		return fmt.Sprintf("发现新版本 %s（当前 %s）。", st.Info.Tag, core.DisplayVersion())
	case UpdateDownloading:
		if st.Total <= 0 {
			// 网页通道拿不到资产大小，首次进度回来前只有已下载字节数。
			return fmt.Sprintf("正在下载 %s… 已下载 %s", st.Info.Tag, humanBytes(st.Done))
		}
		return fmt.Sprintf("正在下载 %s… %s（%s / %s）", st.Info.Tag, updatePercentText(UpdateProgress(st)), humanBytes(st.Done), humanBytes(st.Total))
	case UpdateDownloaded:
		return fmt.Sprintf("%s 已下载并通过 SHA-256 校验，点击「重启并安装」完成更新。", st.Info.Tag)
	case UpdateInstalling:
		return "正在重启并安装更新…"
	case UpdateError:
		if st.Err != "" {
			return "更新失败：" + st.Err
		}
		return "更新失败，请稍后重试。"
	default:
		return "通过 GitHub 公开仓库检查新版本；下载后校验 SHA-256，再重启替换当前程序。"
	}
}

// SetUpdateHandler 注入更新动作的宿主实现：
// check 触发查询最新版本，download 下载并暂存已发现的新版本，install 用暂存 exe 重启安装。
func (a *AppState) SetUpdateHandler(check, download func(), install func(staged string)) {
	a.onUpdateCheck = check
	a.onUpdateDownload = download
	a.onUpdateInstall = install
}

// SetUpdateState 写入更新状态。必须在 UI 主线程调用（由宿主经 mygo.RunOnMain 投递）。
func (a *AppState) SetUpdateState(st UpdateState) { a.Update.Set(st) }

// CurrentUpdate 返回当前更新状态快照。
func (a *AppState) CurrentUpdate() UpdateState { return a.Update.Get() }

func updatePercentText(p float64) string { return fmt.Sprintf("%.0f%%", p*100) }

func humanBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.0f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
