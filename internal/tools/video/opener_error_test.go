// 视频打开失败日志与续播位置校验：不涉及 MyGo 弹窗，直接检查 vlite.log 落盘内容。
package video

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
)

// initVideoTestLog 把 core 日志重定向到临时目录，保证测试不污染真实 vlite.log。
func initVideoTestLog(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	core.CloseLog()
	if err := core.InitLog(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(core.CloseLog)
	return core.LogPath(dir)
}

func TestRecordOpenErrorWritesLogAndDialogText(t *testing.T) {
	logPath := initVideoTestLog(t)
	const path = `C:\Videos\片源.mkv`
	raw := errors.New("video: cannot open file:///C:/Videos/a.mkv: 0xc00d36c4")

	title, detail := recordOpenError(path, raw)
	if title != "不支持的视频编码或容器" {
		t.Errorf("title = %q", title)
	}
	if !strings.Contains(detail, "解码扩展") || !strings.Contains(detail, "片源.mkv") {
		t.Errorf("detail = %q", detail)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	for _, want := range []string{"ERROR", path, "0xc00d36c4", title} {
		if !strings.Contains(line, want) {
			t.Errorf("vlite.log missing %q: %s", want, line)
		}
	}
}

func TestResumeSeekTarget(t *testing.T) {
	logPath := initVideoTestLog(t)
	const path = `C:\Videos\a.mp4`

	seek, ok := resumeSeekTarget(path, 12.5, 300*time.Second)
	if !ok || seek != 12500*time.Millisecond {
		t.Errorf("valid resume = %v, %v", seek, ok)
	}

	for _, at := range []float64{0, -1, 400, 1e300} {
		if _, ok := resumeSeekTarget(path, at, 300*time.Second); ok {
			t.Errorf("at=%v should be rejected", at)
		}
	}
	if _, ok := resumeSeekTarget(path, 12, 0); !ok {
		t.Error("unknown duration should still allow resume")
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if strings.Contains(line, "ERROR") {
		t.Errorf("resume check should not log ERROR: %s", line)
	}
	if strings.Count(line, "WARN") != 4 {
		t.Errorf("want 4 WARN lines, got: %s", line)
	}
	if !strings.Contains(line, filepath.Base(path)) && !strings.Contains(line, path) {
		t.Errorf("WARN missing path: %s", line)
	}
}
