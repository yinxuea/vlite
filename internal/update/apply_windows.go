//go:build windows

package update

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yinxuea/vlite-go/internal/core"
)

const (
	// waitParentTimeout 是更新助手等待旧版本进程退出的上限。
	waitParentTimeout = 30 * time.Second
	// swapRetryWindow 是替换文件时遇到短暂占用（杀软扫描等）的重试窗口。
	swapRetryWindow  = 15 * time.Second
	waitTimeoutEvent = 0x102 // WAIT_TIMEOUT
)

// LaunchApply 为「重启并安装」做准备：校验暂存的更新包与目标目录可写，
// 然后启动更新助手（就是暂存的新版 exe 自身，位于 updates 目录）并立即返回。
// 调用方随后应退出当前进程；助手会等待本进程退出后再替换 target 并启动新版本。
func LaunchApply(staged, target string, waitPID int) error {
	stagedAbs, err := filepath.Abs(staged)
	if err != nil {
		return fmt.Errorf("无法定位更新包: %w", err)
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("无法定位当前程序: %w", err)
	}
	if !strings.EqualFold(filepath.Ext(stagedAbs), ".exe") || !strings.EqualFold(filepath.Ext(targetAbs), ".exe") {
		return errors.New("自动更新只支持 exe 程序")
	}
	info, err := os.Stat(stagedAbs)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("更新包不存在或不可用: %w", err)
	}
	if samePath(stagedAbs, targetAbs) {
		return errors.New("更新包与当前程序是同一个文件")
	}
	if err := checkDirWritable(filepath.Dir(targetAbs)); err != nil {
		return fmt.Errorf("当前程序所在目录不可写（%s），无法自动替换；请手动下载新版本，或把 VLite 放到有写入权限的目录", filepath.Dir(targetAbs))
	}
	// 一次性令牌写在新版 exe 旁边：助手必须持有令牌且令牌内容与目标路径一致才执行替换。
	// 这能挡住手工/误触发的 `vlite.exe --apply-update=<任意 exe>`，避免变成任意文件覆盖原语。
	token, err := newApplyToken()
	if err != nil {
		return fmt.Errorf("生成更新令牌失败: %w", err)
	}
	tokenFile := filepath.Join(filepath.Dir(stagedAbs), ".apply-"+token)
	if err := os.WriteFile(tokenFile, []byte(targetAbs), 0o600); err != nil {
		return fmt.Errorf("写入更新令牌失败: %w", err)
	}
	args := []string{
		stagedAbs,
		HelperFlag + "=" + targetAbs,
		fmt.Sprintf("--update-wait-pid=%d", waitPID),
		"--update-token=" + token,
	}
	proc, err := os.StartProcess(stagedAbs, args, &os.ProcAttr{
		Dir: filepath.Dir(stagedAbs),
		Env: os.Environ(),
		// Windows 上 os.StartProcess 要求恰好 3 个文件句柄，传 nil/空切片会得到 invalid argument。
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		_ = os.Remove(tokenFile)
		return fmt.Errorf("启动更新助手失败: %w", err)
	}
	_ = proc.Release()
	return nil
}

// RunApplyHelper 在更新助手进程里执行替换流程：
// 等旧进程退出 → 旧 exe 改名为 .old → 把助手自身复制成目标 exe → 启动新版本。
// 新版本启动失败时回滚到旧版本；成功或失败都不在这里弹窗，由调用方决定如何报告。
func RunApplyHelper(req HelperRequest) error {
	if strings.TrimSpace(req.Target) == "" {
		return errors.New("缺少更新目标路径")
	}
	if !filepath.IsAbs(req.Target) {
		return errors.New("更新目标必须是绝对路径")
	}
	if !strings.EqualFold(filepath.Ext(req.Target), ".exe") {
		return errors.New("更新目标不是 exe 文件")
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法定位更新助手: %w", err)
	}
	self, err = filepath.Abs(self)
	if err != nil {
		return fmt.Errorf("无法定位更新助手: %w", err)
	}
	target := filepath.Clean(req.Target)
	if samePath(self, target) {
		return errors.New("更新助手不能替换自身")
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("更新目标不存在或不是普通文件")
	}
	// 校验并消费 LaunchApply 写下的一次性令牌（与助手 exe 同目录）。
	if !validApplyToken(req.Token) {
		return errors.New("缺少或非法的更新令牌，拒绝执行更新助手")
	}
	tokenFile := filepath.Join(filepath.Dir(self), ".apply-"+req.Token)
	tokenTarget, err := os.ReadFile(tokenFile)
	_ = os.Remove(tokenFile)
	if err != nil {
		return errors.New("更新令牌无效或已使用，拒绝执行更新助手")
	}
	if !samePath(strings.TrimSpace(string(tokenTarget)), target) {
		return errors.New("更新令牌与更新目标不匹配")
	}
	if req.WaitPID > 0 {
		if err := waitForPIDExit(req.WaitPID, waitParentTimeout); err != nil {
			return err
		}
	}
	if err := checkDirWritable(filepath.Dir(target)); err != nil {
		return fmt.Errorf("程序目录不可写: %w", err)
	}
	old, err := installFromSelf(target, self)
	if err != nil {
		return err
	}
	if err := startExe(target); err != nil {
		// 新版本起不来：把旧版本换回去并尝试重新启动，避免用户失去程序。
		if rbErr := rollbackExecutable(target, old); rbErr == nil {
			if restartErr := startExe(target); restartErr != nil {
				core.Error("回滚后重新启动旧版本失败: %v", restartErr)
			}
		} else {
			core.Error("回滚旧版本失败: %v", rbErr)
		}
		return fmt.Errorf("新版本启动失败: %w", err)
	}
	return nil
}

// startExe 启动 path（不等待退出）。
func startExe(path string) error {
	proc, err := os.StartProcess(path, []string{path}, &os.ProcAttr{
		Dir: filepath.Dir(path),
		Env: os.Environ(),
		// 同上：GUI 进程的标准句柄可能是 0（无效），syscall 会跳过复制，但切片长度必须是 3。
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		return err
	}
	_ = proc.Release()
	return nil
}

// waitForPIDExit 等待 pid 对应进程退出；进程已不存在视为已退出。
func waitForPIDExit(pid int, timeout time.Duration) error {
	if pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil // 进程已经退出
		}
		return fmt.Errorf("无法等待旧版本退出: %w", err)
	}
	defer windows.CloseHandle(h)
	event, err := windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return fmt.Errorf("等待旧版本退出失败: %w", err)
	}
	switch event {
	case windows.WAIT_OBJECT_0:
		return nil
	case waitTimeoutEvent:
		return fmt.Errorf("等待旧版本退出超时（%s）", timeout)
	default:
		return fmt.Errorf("等待旧版本退出失败（事件 %d）", event)
	}
}

// checkDirWritable 通过创建并删除临时文件确认目录可写（不触碰正在运行的 exe）。
func checkDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".vlite-update-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// installFromSelf 先把 self 完整复制到 target.new（含 Sync），再把 target 备份为 target.old、
// 把 target.new 改名为 target。返回实际使用的备份路径（.old 被占用时会带时间戳）。
// 失败时尽量把备份恢复回 target，不留下半截的目标文件。
func installFromSelf(target, self string) (string, error) {
	tmp := target + ".new"
	_ = os.Remove(tmp)
	if err := copyFile(self, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("复制新版本失败: %w", err)
	}
	old := target + ".old"
	if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
		// 旧备份删不掉（可能被杀软占用）：换一个名字，不阻塞更新。
		old = target + ".old." + time.Now().Format("20060102150405")
		_ = os.Remove(old)
	}
	if _, err := os.Stat(target); err == nil {
		if err := renameWithRetry(target, old, swapRetryWindow); err != nil {
			_ = os.Remove(tmp)
			return "", fmt.Errorf("无法移走旧版本: %w", err)
		}
	} else if !os.IsNotExist(err) {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("检查旧版本失败: %w", err)
	}
	if err := renameWithRetry(tmp, target, swapRetryWindow); err != nil {
		_ = os.Remove(tmp)
		_ = restoreBackup(target, old)
		return "", fmt.Errorf("写入新版本失败: %w", err)
	}
	return old, nil
}

// rollbackExecutable 在新版本启动失败后把 old（installFromSelf 返回的实际备份路径）恢复为 target。
func rollbackExecutable(target, old string) error {
	if _, err := os.Stat(old); err != nil {
		return fmt.Errorf("找不到旧版本备份: %w", err)
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(old, target)
}

// restoreBackup 在 target 不存在时把 old 改回 target。
func restoreBackup(target, old string) error {
	if _, err := os.Stat(old); err != nil {
		return nil
	}
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("目标已存在，无法恢复旧版本")
	}
	return os.Rename(old, target)
}

// renameWithRetry 在窗口期内重试改名，吸收旧进程退出/杀软扫描的短暂占用。
func renameWithRetry(from, to string, window time.Duration) error {
	deadline := time.Now().Add(window)
	for {
		err := os.Rename(from, to)
		if err == nil {
			return nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return err
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// copyFile 把 src 完整复制到 dst（含 Sync），失败时删除 dst。
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	if cpErr == nil {
		cpErr = out.Sync()
	}
	closeErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(dst)
		return cpErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}

// CleanupArtifacts 在正常启动时清理自动更新留下的文件与 updates 目录。
// 最近一次更新的 .old 备份先改名为 .old.prev 保留到下一次启动（新版首启异常时仍可手动恢复），
// 更早的备份、带时间戳的备份与 .new 半成品直接清掉。尽力而为：删不掉的留到下次启动。
func CleanupArtifacts(dataDir, exePath string) {
	if exePath != "" {
		old := exePath + ".old"
		prev := exePath + ".old.prev"
		if _, err := os.Stat(old); err == nil {
			_ = os.Remove(prev)
			if err := os.Rename(old, prev); err == nil {
				core.Info("旧版本备份保留到下次启动: %s", prev)
			} else {
				_ = os.Remove(old)
			}
		} else {
			_ = os.Remove(prev)
		}
		for _, pattern := range []string{exePath + ".old.[0-9]*", exePath + ".new"} {
			matches, _ := filepath.Glob(pattern)
			for _, m := range matches {
				_ = os.Remove(m)
			}
		}
	}
	if dataDir == "" {
		return
	}
	updates := filepath.Join(dataDir, "updates")
	if _, err := os.Stat(updates); err != nil {
		return
	}
	if err := os.RemoveAll(updates); err != nil {
		core.Warn("清理更新缓存失败（下次启动会再试）: %v", err)
	}
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// newApplyToken 生成 32 位小写 hex 随机令牌。
func newApplyToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// validApplyToken 只接受 32 位小写 hex，避免令牌被拼进路径时出现目录分隔符。
func validApplyToken(token string) bool {
	if len(token) != 32 {
		return false
	}
	for _, r := range token {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

var (
	updateUser32         = windows.NewLazySystemDLL("user32.dll")
	procUpdateMessageBox = updateUser32.NewProc("MessageBoxW")
)

// ShowError 在更新助手里用系统消息框报告错误（此时没有 MyGo 事件循环可承载自绘对话框）。
func ShowError(title, text string) {
	t, err1 := windows.UTF16PtrFromString(title)
	m, err2 := windows.UTF16PtrFromString(text)
	if err1 != nil || err2 != nil {
		return
	}
	const (
		mbOK            = 0x0
		mbIconError     = 0x10
		mbSetForeground = 0x10000
		mbTopmost       = 0x40000
	)
	_, _, _ = procUpdateMessageBox.Call(
		0,
		uintptr(unsafe.Pointer(m)),
		uintptr(unsafe.Pointer(t)),
		mbOK|mbIconError|mbSetForeground|mbTopmost,
	)
}
