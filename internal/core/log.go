// Package core 的极简文件日志：GUI 程序没有控制台，关键事件必须落盘才能排障。
// 只写数据目录下一个 vlite.log：增量追加、单文件、超过 20MB 就地清理重写。
// 刻意不引日志框架，也不做异步缓冲——调用都在启动/配置/注册表这类低频路径上，
// 同步追加一次系统调用的开销可忽略，且强杀进程不会丢尾行。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// maxLogBytes 是单文件上限（20MB）；写之前检查，超限就清空重写，保证只有一个日志文件。
// 包变量而非 const：测试可临时改小验证清理逻辑，生产始终是 20MB。
var maxLogBytes int64 = 20 * 1024 * 1024

var (
	logMu sync.Mutex
	logF  *os.File
	logN  int64 // 当前文件已写字节数（打开时取实际大小）
)

// LogPath 返回日志文件路径（由调用方注入目录，避免 core 依赖 shell）。
func LogPath(dir string) string { return filepath.Join(dir, "vlite.log") }

// LogFilePath 返回本次进程实际打开的日志文件路径；未初始化时为空。
func LogFilePath() string {
	logMu.Lock()
	defer logMu.Unlock()
	if logF == nil {
		return ""
	}
	return logF.Name()
}

// InitLog 打开日志文件（增量追加）。返回错误时日志静默降级，不影响主流程。
// 超限时清空重写——只保留一个日志文件，不留 .log.1 之类的备份。
func InitLog(dir string) error {
	logMu.Lock()
	defer logMu.Unlock()
	if logF != nil {
		return nil
	}
	path := LogPath(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	size := int64(0)
	if st != nil {
		size = st.Size()
	}
	if size >= maxLogBytes {
		// 超限清理：截断为 0（单文件策略，不产生第二个日志文件）。
		if err := os.Truncate(path, 0); err != nil {
			return err
		}
		size = 0
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	logF, logN = f, size
	return nil
}

// CloseLog 关闭日志文件（进程退出时调用）。
func CloseLog() {
	logMu.Lock()
	defer logMu.Unlock()
	if logF != nil {
		_ = logF.Close()
		logF = nil
	}
}

// Logf 追加一行带本地时间戳的日志。格式：[2026-12-22 15:04:05] INFO 消息。
// 日志不可用时静默丢弃，绝不把排障路径变成新的故障点。
func Logf(level, format string, args ...any) {
	line := fmt.Sprintf("[%s] %-5s %s\n", time.Now().Format("2006-01-02 15:04:05"), level, fmt.Sprintf(format, args...))
	logMu.Lock()
	defer logMu.Unlock()
	if logF == nil {
		return // 未初始化：静默丢弃
	}
	if logN+int64(len(line)) > maxLogBytes {
		// 运行中超限：关闭→截断→重开，始终只有一个文件。
		path := logF.Name()
		_ = logF.Close()
		logF = nil
		if err := os.Truncate(path, 0); err == nil {
			if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				logF, logN = f, 0
			}
		}
	}
	if logF == nil {
		return
	}
	if _, err := logF.WriteString(line); err == nil {
		logN += int64(len(line))
	} else {
		// 句柄失效（文件被删/盘满）：丢掉本行，下次写尝试重建。
		_ = logF.Close()
		logF = nil
	}
}

// Info / Warn / Error 是三个级别的便捷入口。
func Info(format string, args ...any)  { Logf("INFO", format, args...) }
func Warn(format string, args ...any)  { Logf("WARN", format, args...) }
func Error(format string, args ...any) { Logf("ERROR", format, args...) }
