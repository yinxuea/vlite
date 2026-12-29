package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/shell"
	"github.com/yinxuea/vlite-go/internal/ui/dialog"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
	"github.com/yinxuea/vlite-go/internal/update"
)

const (
	// updateCheckTimeout 是查询 GitHub Releases API 的超时。
	updateCheckTimeout = 20 * time.Second
	// updateDownloadTimeout 是下载更新包的整体超时（约 10 MB，留足慢网余量）。
	updateDownloadTimeout = 15 * time.Minute
	// updateProgressInterval 是下载进度回传 UI 的最小间隔（避免每 64KB 重建一次界面）。
	updateProgressInterval = 150 * time.Millisecond
)

// pendingRelease 是「检查到新版本」到「开始下载」之间共享的远端信息。
type pendingRelease struct {
	release update.Release
	asset   update.Asset
}

var (
	// updateMu 保护 pendingRelease。
	updateMu      sync.Mutex
	pendingUpdate *pendingRelease
	// updateBusy 表示有检查/下载/安装正在进行，防止并发触发。
	updateBusy atomic.Bool
)

// runUpdateHelper 是 `vlite.exe --apply-update=<target>` 更新助手进程的入口。
// 由 main 在单实例锁与正常启动流程之前调用；替换完成后本进程直接退出。
func runUpdateHelper(req update.HelperRequest) int {
	_ = core.InitLog(shell.DataDir())
	defer core.CloseLog()
	core.Info("更新助手启动：目标=%s 等待进程=%d", req.Target, req.WaitPID)
	if err := update.RunApplyHelper(req); err != nil {
		core.Error("自动更新失败: %v", err)
		update.ShowError("VLite 更新失败", "自动安装没有完成：\n"+err.Error()+
			"\n\n可以从 GitHub Releases 手动下载最新版本，或重新打开 VLite 后在设置页检查并下载。")
		return 1
	}
	core.Info("自动更新完成，新版本已启动")
	return 0
}

// startUpdateCheck 查询 GitHub 最新 Release。manual=false 为启动时的静默检查：
// 失败或无更新只记日志/不打扰，有新版本才提示；manual=true 时把结果写进设置页与 toast。
// 必须在 UI 主线程调用（写 Update 信号与 toast）。
func startUpdateCheck(manual bool) {
	if shellState == nil {
		return
	}
	if !manual && !shellState.Config().CheckUpdates {
		return
	}
	if manual {
		// 已下载好更新（含安装失败待重试）时不应再检查：否则会把暂存路径冲掉。
		cur := shellState.CurrentUpdate()
		if cur.Staged != "" {
			return
		}
		switch cur.Phase {
		case shell.UpdateDownloaded, shell.UpdateInstalling:
			return
		}
	}
	if !updateBusy.CompareAndSwap(false, true) {
		return
	}
	shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateChecking})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		rel, asset, newer, err := fetchLatestRelease(ctx)
		if err != nil {
			core.Warn("检查更新失败: %v", err)
			msg := updateErrorText(err)
			updateBusy.Store(false)
			mygo.RunOnMain(func() {
				if shellState == nil {
					return
				}
				if manual {
					shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateError, Err: msg})
					shellState.Toasts.Push("检查更新失败："+msg, toast.WithDuration(toast.ActionDuration))
					return
				}
				// 静默检查失败不打扰：回到初始状态，用户仍可手动检查。
				shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateIdle})
			})
			return
		}
		info := updateInfoFromRelease(rel, asset, newer)
		// 先释放 busy 再投递结果，避免用户看到「发现新版本」后立刻点「检查更新」被并发保护吞掉。
		updateBusy.Store(false)
		mygo.RunOnMain(func() {
			if shellState == nil {
				return
			}
			if newer {
				updateMu.Lock()
				pendingUpdate = &pendingRelease{release: rel, asset: asset}
				updateMu.Unlock()
				shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateAvailable, Info: info})
				shellState.Toasts.Push("发现新版本 "+info.Tag, toast.WithDuration(toast.ActionDuration), toast.WithActions(toast.Action{
					Label: "查看更新",
					OnClick: func() error {
						showShellPage(shell.PageSettings)
						return nil
					},
				}))
				return
			}
			updateMu.Lock()
			pendingUpdate = nil
			updateMu.Unlock()
			shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateUpToDate, Info: info})
			if manual {
				shellState.Toasts.Push("已是最新版本（"+core.DisplayVersion()+"）", toast.WithDuration(toast.DefaultDuration))
			}
		})
	}()
}

// fetchLatestRelease 读取最新 Release，比较版本并选择当前平台资产。
// 没有新版本时 asset 为零值且不报错；有新版本但缺资产时报错。
func fetchLatestRelease(ctx context.Context) (update.Release, update.Asset, bool, error) {
	// 走 GitHub 网页通道（releases/latest 跳转 → releases.atom 回退），不消耗匿名 REST API 的
	// 60 次/小时/IP 额度；资产与 SHA256SUMS.txt 按发布约定从 Release 下载地址取。
	rel, err := update.NewClient(core.Version).LatestWeb(ctx)
	if err != nil {
		return update.Release{}, update.Asset{}, false, err
	}
	newer, err := update.IsNewer(rel.Tag, core.Version)
	if err != nil {
		return update.Release{}, update.Asset{}, false, err
	}
	if !newer {
		return rel, update.Asset{}, false, nil
	}
	asset, err := update.SelectAsset(rel)
	if err != nil {
		return rel, update.Asset{}, false, err
	}
	return rel, asset, true, nil
}

// updateInfoFromRelease 把 Release 转成界面展示用的信息；Tag 统一带 v 前缀。
func updateInfoFromRelease(rel update.Release, asset update.Asset, newer bool) shell.UpdateInfo {
	tag := strings.TrimSpace(rel.Tag)
	if tag != "" && !strings.HasPrefix(strings.ToLower(tag), "v") {
		tag = "v" + tag
	}
	return shell.UpdateInfo{
		Tag:       tag,
		Name:      rel.Name,
		Notes:     rel.Body,
		URL:       rel.HTMLURL,
		AssetName: asset.Name,
		AssetSize: asset.Size,
		Available: newer,
	}
}

// triggerUpdateDownload 是设置页「下载更新」按钮的宿主实现（主线程调用）。
func triggerUpdateDownload() {
	if shellState == nil {
		return
	}
	updateMu.Lock()
	pending := pendingUpdate
	updateMu.Unlock()
	if pending == nil {
		shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateError, Err: "还没有发现可下载的新版本，请先检查更新。"})
		return
	}
	if !updateBusy.CompareAndSwap(false, true) {
		return
	}
	info := updateInfoFromRelease(pending.release, pending.asset, true)
	shellState.SetUpdateState(shell.UpdateState{
		Phase: shell.UpdateDownloading, Info: info, Done: 0, Total: pending.asset.Size,
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateDownloadTimeout)
		defer cancel()

		var lastReport time.Time
		lastPercent := int64(-1)
		var lastDone, lastTotal int64
		progress := func(done, total int64) {
			lastDone, lastTotal = done, total
			pct := int64(-1)
			if total > 0 {
				pct = done * 100 / total
			}
			now := time.Now()
			if done != total && pct == lastPercent && now.Sub(lastReport) < updateProgressInterval {
				return
			}
			lastReport, lastPercent = now, pct
			if total <= 0 {
				total = pending.asset.Size
			}
			mygo.RunOnMain(func() {
				if shellState == nil {
					return
				}
				shellState.SetUpdateState(shell.UpdateState{
					Phase: shell.UpdateDownloading, Info: info, Done: done, Total: total,
				})
			})
		}

		staged, err := downloadAndStage(ctx, pending, progress)
		if err != nil {
			core.Warn("下载更新失败: %v", err)
			msg := updateErrorText(err)
			updateBusy.Store(false)
			mygo.RunOnMain(func() {
				if shellState == nil {
					return
				}
				shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateError, Info: info, Err: msg})
				shellState.Toasts.Push("下载更新失败："+msg, toast.WithDuration(toast.ActionDuration))
			})
			return
		}
		core.Info("更新包已下载并校验完成: %s", staged)
		// 先释放 busy 再投递「已下载」，保证「重启并安装」第一次点击就能生效。
		updateBusy.Store(false)
		mygo.RunOnMain(func() {
			if shellState == nil {
				return
			}
			done, total := lastDone, lastTotal
			if total <= 0 {
				total = pending.asset.Size
			}
			if total <= 0 {
				total = done
			}
			shellState.SetUpdateState(shell.UpdateState{
				Phase: shell.UpdateDownloaded, Info: info, Staged: staged,
				Done: total, Total: total,
			})
			shellState.Toasts.Push(info.Tag+" 已下载并校验完成，点击「立即安装」重启并更新。",
				toast.WithDuration(toast.ActionDuration),
				toast.WithActions(toast.Action{
					Label: "立即安装",
					OnClick: func() error {
						triggerUpdateInstall(staged)
						return nil
					},
				}))
		})
	}()
}

// downloadAndStage 解析校验值、下载 zip 到 updates/<version>/ 并解压暂存 vlite.exe。
// 文件名只取 basename 并校验后缀，版本目录只保留安全字符，避免路径穿越。
func downloadAndStage(ctx context.Context, pending *pendingRelease, progress func(done, total int64)) (string, error) {
	client := update.NewClient(core.Version)
	digest, err := update.ResolveDigest(ctx, client, pending.release, pending.asset)
	if err != nil {
		return "", err
	}
	assetName, err := safeReleaseFileName(pending.asset.Name)
	if err != nil {
		return "", err
	}
	// 下载与暂存放在系统临时目录（%TEMP%\VLite-updates），不再写进应用数据目录。
	dir := filepath.Join(update.UpdatesDir(), safeVersionDir(pending.release.Tag))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建更新目录失败: %w", err)
	}
	zipPath := filepath.Join(dir, assetName)
	dlClient := &http.Client{}
	if err := update.DownloadFile(ctx, dlClient, pending.asset.DownloadURL, zipPath, digest, pending.asset.Size, progress); err != nil {
		return "", err
	}
	staged := filepath.Join(dir, "vlite.exe")
	if err := update.StageZip(zipPath, staged); err != nil {
		return "", err
	}
	_ = os.Remove(zipPath)
	return staged, nil
}

// safeReleaseFileName 只接受发布流水线命名的 zip 资产（不带任何目录）。
func safeReleaseFileName(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\:`) ||
		!strings.HasSuffix(strings.ToLower(name), update.AssetSuffix) {
		return "", fmt.Errorf("更新资产文件名不合法: %q", name)
	}
	return name, nil
}

// safeVersionDir 把版本 tag 变成只含安全字符的单层目录名。
func safeVersionDir(tag string) string {
	t := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	var b strings.Builder
	for _, r := range t {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "latest"
	}
	out := b.String()
	if strings.Trim(out, ".") == "" {
		return "latest" // "." / ".." / 纯点号不是安全目录名
	}
	return out
}

// triggerUpdateInstall 是设置页「重启并安装」的宿主实现（主线程调用）：
// 启动更新助手后退出当前进程，由助手等待退出、替换 exe 并启动新版本。
func triggerUpdateInstall(staged string) {
	if shellState == nil {
		return
	}
	cur := shellState.CurrentUpdate()
	if devBuild {
		dialog.Show(dialog.Message{
			Title:  "开发构建不支持自动安装",
			Detail: "当前是开发热重载构建，程序位于临时目录且会被覆盖，不能自动替换自身。\n请使用正式构建验证自动安装；检查与下载功能仍可正常使用。",
			Kind:   dialog.Warning,
		})
		return
	}
	if !updateBusy.CompareAndSwap(false, true) {
		return
	}
	fail := func(err error, dropStaged bool) {
		updateBusy.Store(false)
		core.Error("安装更新失败: %v", err)
		msg := updateErrorText(err)
		nextStaged := cur.Staged
		if dropStaged {
			nextStaged = ""
		}
		shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateError, Info: cur.Info, Staged: nextStaged, Err: msg})
		dialog.Show(dialog.Message{Title: "无法安装更新", Detail: err.Error(), Kind: dialog.Error})
	}

	exe, err := os.Executable()
	if err != nil {
		fail(fmt.Errorf("无法定位当前程序: %w", err), false)
		return
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		fail(fmt.Errorf("无法定位当前程序: %w", err), false)
		return
	}
	stagedAbs, err := filepath.Abs(staged)
	if err != nil {
		fail(fmt.Errorf("无法定位更新包: %w", err), true)
		return
	}
	// 只允许替换从本程序临时更新目录暂存的文件，避免异常状态替换任意 exe。
	if !insideDir(stagedAbs, update.UpdatesDir()) {
		fail(errors.New("更新包不在 VLite 临时更新目录中，已拒绝安装"), true)
		return
	}
	if info, statErr := os.Stat(stagedAbs); statErr != nil || !info.Mode().IsRegular() {
		// 暂存 exe 已被外部清理：清掉 Staged，让界面回到可重新下载的状态。
		fail(errors.New("更新包不存在或已被清理，请重新下载"), true)
		return
	}
	if err := update.LaunchApply(stagedAbs, exe, os.Getpid()); err != nil {
		drop := false
		if _, statErr := os.Stat(stagedAbs); statErr != nil {
			drop = true
		}
		fail(err, drop)
		return
	}
	core.Info("更新助手已启动，退出并重启到 %s", cur.Info.Tag)
	shellState.SetUpdateState(shell.UpdateState{Phase: shell.UpdateInstalling, Info: cur.Info, Staged: stagedAbs})
	mygo.App.Quit()
}

// cancelPendingUpdateInstall 在退出被取消时复位安装态，避免「正在安装」永久占住按钮。
// 已启动的助手若等不到旧进程退出会自行超时放弃，不会替换文件。
func cancelPendingUpdateInstall() {
	if shellState == nil || shellState.CurrentUpdate().Phase != shell.UpdateInstalling {
		return
	}
	updateBusy.Store(false)
	cur := shellState.CurrentUpdate()
	shellState.SetUpdateState(shell.UpdateState{
		Phase: shell.UpdateError, Info: cur.Info, Staged: cur.Staged, Err: "退出已取消，可重新点击「重启并安装」",
	})
}

// insideDir 报告 path 是否位于 dir 之内（不含 dir 本身）。
func insideDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// updateErrorText 把更新错误转成适合界面/toast 的简短中文说明。
func updateErrorText(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "连接 GitHub 超时，请检查网络后重试"
	case errors.Is(err, update.ErrRateLimited):
		return "GitHub API 请求过于频繁，请稍后再试"
	case errors.Is(err, update.ErrNoRelease):
		return "仓库还没有发布正式版本"
	case errors.Is(err, update.ErrNoAsset):
		return "最新版本没有提供 Windows x64 安装包"
	case errors.Is(err, update.ErrNoChecksum):
		return "发布资产缺少 SHA-256 校验值，已停止自动更新"
	}
	msg := err.Error()
	if r := []rune(msg); len(r) > 160 {
		msg = string(r[:160]) + "…"
	}
	return msg
}
