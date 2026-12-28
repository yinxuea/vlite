// Package hotreload 提供开发期热重载：监听源码变更，重建并重启应用。
// 仅由 cmd/vlite-go 的 dev 构建标签接线；正式构建不包含这条链路。
package hotreload

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// MarkerEnv 标记当前进程是热重载拉起的应用子进程。
// 子进程跳过监督逻辑，直接走正常的 main 流程。
const MarkerEnv = "VLITE_DEV_HOTRELOAD_CHILD"

// ignoredDirs 是不参与变更监听的目录（归档代码与构建产物）。
var ignoredDirs = map[string]bool{
	".git":         true,
	"legacy":       true,
	"dist":         true,
	"vendor":       true,
	"node_modules": true,
}

// Config 描述一次热重载监督的配置。零值字段会被填成默认值。
type Config struct {
	Root      string        // 仓库根（含 go.mod）；为空时从当前目录向上查找
	Package   string        // 被构建的包；默认 ./cmd/vlite-go
	BuildTags string        // 构建标签；默认 dev
	Output    string        // 子进程可执行文件；为空时使用系统临时目录
	Poll      time.Duration // 轮询间隔；默认 400ms
	Debounce  time.Duration // 变更静默期；默认 400ms
}

func (c *Config) defaults() error {
	if c.Root == "" {
		root, err := findRoot(".")
		if err != nil {
			return err
		}
		c.Root = root
	}
	if c.Package == "" {
		c.Package = "./cmd/vlite-go"
	}
	if c.BuildTags == "" {
		c.BuildTags = "dev"
	}
	if c.Output == "" {
		c.Output = filepath.Join(os.TempDir(), "vlite-hotreload", "vlite-dev.exe")
	}
	if c.Poll <= 0 {
		c.Poll = 400 * time.Millisecond
	}
	if c.Debounce <= 0 {
		c.Debounce = 400 * time.Millisecond
	}
	return nil
}

// isSameExecutable 用 Windows 大小写不敏感的方式比较两个可执行文件路径。
func isSameExecutable(exe, out string) bool {
	if exe == "" || out == "" {
		return false
	}
	a, errA := filepath.Abs(exe)
	b, errB := filepath.Abs(out)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(a, b)
}

// IsSupervisorOutput 判断当前可执行文件是否就是热重载监督产出的子进程 exe。
// 文件关联等外部入口直接启动这个 exe 时，若再进入监督循环，首次 build 会试图
// 覆盖正在运行的自身而失败；此时应跳过监督、直接走应用主流程，
// 由单实例锁把打开请求转发给已运行实例。
func IsSupervisorOutput() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	var cfg Config
	if err := cfg.defaults(); err != nil {
		return false
	}
	return isSameExecutable(exe, cfg.Output)
}

// sanitizeArgs 拒绝含 shell 元字符或控制字符的参数。
// 子进程以 argv 形式启动、不经 shell；这里仍做防御性净化，
// 避免把可疑输入转交给子进程（纵深防御）。
func sanitizeArgs(args []string) error {
	const meta = ";|&$`><\n\r\t\x00"
	for _, a := range args {
		if strings.ContainsAny(a, meta) {
			return fmt.Errorf("参数含不允许的字符: %q", a)
		}
	}
	return nil
}

type fileStamp struct {
	modTime int64
	size    int64
}

type childProc struct {
	proc *os.Process
	done chan error
}

type supervisor struct {
	cfg   Config
	args  []string
	base  map[string]fileStamp
	child *childProc
}

// Run 启动监督循环：先构建并拉起应用，随后在源码变更时重建并重启。
// 应用自行退出时 Run 返回；子进程崩溃时返回非 nil 错误。
func Run(cfg Config, args []string) error {
	if err := cfg.defaults(); err != nil {
		return err
	}
	// 转交给子进程的命令行参数先做净化。
	if err := sanitizeArgs(args); err != nil {
		return err
	}
	s := &supervisor{cfg: cfg, args: args}
	base, err := snapshot(cfg.Root)
	if err != nil {
		return fmt.Errorf("扫描源码失败: %w", err)
	}
	s.base = base
	// 首次构建失败直接退出，避免进入“没有子进程可重启”的死角。
	if err := s.build(""); err != nil {
		return err
	}
	if err := s.startChild(); err != nil {
		return err
	}

	ticker := time.NewTicker(cfg.Poll)
	defer ticker.Stop()

	log.Printf("热重载已启动：%s（改动源码后自动重建重启）", cfg.Root)

	// pending 记录首次发现变更的时刻；连续静默一段时间才真正重建，
	// 避免编辑器“临时文件 + 重命名”式保存触发无意义的重启。
	var pending time.Time

	for {
		var childDone <-chan error
		if s.child != nil {
			childDone = s.child.done
		}

		select {
		case <-ticker.C:
			now, err := snapshot(cfg.Root)
			if err != nil {
				log.Printf("热重载扫描失败: %v", err)
				continue
			}
			if !changed(s.base, now) {
				pending = time.Time{}
				continue
			}
			if pending.IsZero() {
				pending = time.Now()
				continue
			}
			if time.Since(pending) < cfg.Debounce {
				continue
			}
			pending = time.Time{}
			s.base = now

			// 先构建到临时文件，成功后再替换，失败时保留当前进程继续跑。
			next := newBuildPath(cfg.Output)
			if err := s.build(next); err != nil {
				log.Printf("热重载构建失败，保留当前进程: %v", err)
				continue
			}
			s.stopChild()
			if err := os.Rename(next, cfg.Output); err != nil {
				return fmt.Errorf("替换可执行文件失败: %w", err)
			}
			log.Print("源码已变更，重启应用…")
			if err := s.startChild(); err != nil {
				return err
			}

		case err := <-childDone:
			s.child = nil
			if err != nil {
				return fmt.Errorf("应用进程退出: %w", err)
			}
			return nil
		}
	}
}

func (s *supervisor) build(out string) error {
	if out == "" {
		out = s.cfg.Output
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}

	// 固定程序 "go" + argv 参数数组：不经 shell，参数逐项传递，无命令注入面。
	args := []string{"build"}
	if s.cfg.BuildTags != "" {
		args = append(args, "-tags", s.cfg.BuildTags)
	}
	// 应用子进程必须链接为 GUI 子系统：否则从资源管理器启动（含文件关联双击）
	// 会闪出控制台窗口。监督者自身仍是普通控制台进程，日志照常可见。
	if runtime.GOOS == "windows" {
		args = append(args, "-ldflags", "-H=windowsgui")
	}
	args = append(args, "-o", out, s.cfg.Package)
	if err := sanitizeArgs(args); err != nil {
		return err
	}

	cmd := exec.Command("go", args...)
	cmd.Dir = s.cfg.Root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go %s 失败: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (s *supervisor) startChild() error {
	// 子进程是本包 build 出的产物，路径固定在临时目录；参数在 Run 入口已净化。
	// os.StartProcess 以 argv 直接 exec、不经 shell，程序与参数各自独立，无注入面。
	exe := s.cfg.Output
	if !filepath.IsAbs(exe) {
		return fmt.Errorf("子进程路径必须是绝对路径: %q", exe)
	}
	childArgs := append([]string(nil), s.args...)
	if err := sanitizeArgs(childArgs); err != nil {
		return err
	}
	argv := append([]string{exe}, childArgs...)
	proc, err := os.StartProcess(exe, argv, &os.ProcAttr{
		Env:   append(os.Environ(), MarkerEnv+"=1"),
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		return fmt.Errorf("启动应用失败: %w", err)
	}

	done := make(chan error, 1)
	go func() {
		st, err := proc.Wait()
		if err != nil {
			done <- err
			return
		}
		if !st.Success() {
			done <- fmt.Errorf("应用退出码 %d", st.ExitCode())
			return
		}
		done <- nil
	}()
	s.child = &childProc{proc: proc, done: done}
	log.Printf("应用已启动 (pid %d)", proc.Pid)
	return nil
}

// shutdownGrace 是优雅退出等待窗口；超时才强杀，避免卡住热重载。
const shutdownGrace = 3 * time.Second

func (s *supervisor) stopChild() {
	if s.child == nil {
		return
	}
	// 先请求优雅退出：WM_CLOSE 会触发 OnClose（记忆窗口几何，如拖动后的位置）
	// 与 OnWillQuit（保存配置 / 工具偏好）；proc.Kill 是 TerminateProcess，
	// 直接强杀会让这些未落盘状态全部丢失，导致"拖动后重建又回到原位"。
	if requestChildShutdown(s.child.proc) {
		select {
		case <-s.child.done:
			log.Print("应用已优雅退出，状态已落盘")
			s.child = nil
			return
		case <-time.After(shutdownGrace):
			log.Printf("应用未在 %.0f 秒内退出，强制结束", shutdownGrace.Seconds())
		}
	}
	_ = s.child.proc.Kill()
	<-s.child.done // 回收，避免残留僵尸进程
	s.child = nil
}

// newBuildPath 返回临时构建路径；保留 .exe 后缀以便 Windows 直接执行。
func newBuildPath(out string) string {
	ext := filepath.Ext(out)
	if strings.EqualFold(ext, ".exe") {
		return strings.TrimSuffix(out, ext) + ".new.exe"
	}
	return out + ".new.exe"
}

// findRoot 从 start 向上查找含 go.mod 的仓库根。
func findRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("从当前目录向上找不到 go.mod")
		}
		dir = parent
	}
}

// snapshot 采集仓库内所有 Go 构建输入的指纹。
func snapshot(root string) (map[string]fileStamp, error) {
	out := make(map[string]fileStamp)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || ignoredDirs[d.Name()]) {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".go" && ext != ".mod" && ext != ".sum" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = fileStamp{modTime: info.ModTime().UnixNano(), size: info.Size()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// changed 比较两次源码指纹是否不同。
func changed(a, b map[string]fileStamp) bool {
	if len(a) != len(b) {
		return true
	}
	for path, stamp := range a {
		if b[path] != stamp {
			return true
		}
	}
	return false
}
