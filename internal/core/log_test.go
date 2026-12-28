// 文件日志回归：单文件、增量追加、超限清理，且始终只有一个日志文件。
package core

import (
	"os"
	"strings"
	"testing"
)

func TestFileLogAppendAndRotate(t *testing.T) {
	dir := t.TempDir()
	path := LogPath(dir)

	// 隔离全局状态，测试后恢复。
	oldMax, oldF, oldN := maxLogBytes, logF, logN
	defer func() { maxLogBytes, logF, logN = oldMax, oldF, oldN }()
	maxLogBytes = 128 // 临时改小，触发清理
	logF, logN = nil, 0

	if err := InitLog(dir); err != nil {
		t.Fatal(err)
	}
	Info("第一条")
	Info("第二条")
	CloseLog()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "第一条") || !strings.Contains(text, "第二条") {
		t.Errorf("增量追加应保留两条: %q", text)
	}
	if strings.Count(text, "INFO") != 2 {
		t.Errorf("应有两条 INFO: %q", text)
	}

	// 再打开：文件已存在但小于上限，继续追加（不清空）。
	if err := InitLog(dir); err != nil {
		t.Fatal(err)
	}
	Warn("第三条")
	CloseLog()
	data, _ = os.ReadFile(path)
	text = string(data)
	if !strings.Contains(text, "第二条") || !strings.Contains(text, "第三条") {
		t.Errorf("重开后应继续追加: %q", text)
	}

	// 写一条超长日志触发超限清理：文件应被截断，只保留新行。
	if err := InitLog(dir); err != nil {
		t.Fatal(err)
	}
	Error("%s", strings.Repeat("X", 200))
	CloseLog()
	data, _ = os.ReadFile(path)
	text = string(data)
	if strings.Contains(text, "第一条") {
		t.Errorf("超限后应清理旧内容: %q", text)
	}
	if !strings.Contains(text, "XXX") || !strings.Contains(text, "ERROR") {
		t.Errorf("超限后应保留最新行: %q", text)
	}

	// 始终只有一个日志文件：目录里除 vlite.log 外不应有 .log.1 之类备份。
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "vlite.log" {
			t.Errorf("不应产生额外日志/备份文件: %s", e.Name())
		}
	}
}

func TestInitLogOverlimitTruncates(t *testing.T) {
	dir := t.TempDir()
	path := LogPath(dir)
	// 预置一个超过上限的旧日志。
	if err := os.WriteFile(path, []byte(strings.Repeat("old", 100)), 0644); err != nil {
		t.Fatal(err)
	}
	oldMax, oldF, oldN := maxLogBytes, logF, logN
	defer func() { maxLogBytes, logF, logN = oldMax, oldF, oldN }()
	maxLogBytes = 64
	logF, logN = nil, 0

	if err := InitLog(dir); err != nil {
		t.Fatal(err)
	}
	Info("新日志")
	CloseLog()
	data, _ := os.ReadFile(path)
	text := string(data)
	if strings.Contains(text, "old") {
		t.Errorf("启动时超限应清空旧日志: %q", text)
	}
	if !strings.Contains(text, "新日志") {
		t.Errorf("应写入新日志: %q", text)
	}
}
