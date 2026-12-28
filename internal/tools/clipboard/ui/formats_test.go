package clipboardui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

func TestLogPreviewRendering(t *testing.T) {
	c, b := newTestController(t)
	logText := "[2026-12-28 16:00:00] INFO  VLite 启动\n[2026-12-28 16:00:01] WARN  热键占用\n2026-12-28 16:00:02 ERROR 打开失败\n"
	b.item = ClipboardItem{Text: logText}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"日志", "查看源码", "INFO", "VLite 启动", "WARN", "ERROR", "打开失败"} {
		if !strings.Contains(joined, want) {
			t.Errorf("log preview missing %q: %v", want, tt.Texts())
		}
	}
	c.ToggleSource()
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "[2026-12-28 16:00:00] INFO") {
		t.Errorf("log source mode missing raw line: %v", tt.Texts())
	}
}

func TestSubtitlePreviewRendering(t *testing.T) {
	c, b := newTestController(t)
	srt := "1\n00:00:01,000 --> 00:00:03,500\n你好世界\n\n2\n00:00:04,000 --> 00:00:06,000\n第二句\n"
	b.item = ClipboardItem{Text: srt}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"字幕", "00:00:01,000 → 00:00:03,500", "你好世界", "第二句"} {
		if !strings.Contains(joined, want) {
			t.Errorf("subtitle preview missing %q: %v", want, tt.Texts())
		}
	}
}

func TestConfigFilePreviews(t *testing.T) {
	c, _ := newTestController(t)
	dir := t.TempDir()
	files := map[string]string{
		"config.yaml": "server:\n  port: 8080\n  host: localhost\n",
		"app.ini":     "[section]\nkey1=value1\nkey2=value2\n",
		"data.xml":    "<root><item>hello</item></root>",
		"query.sql":   "SELECT * FROM users WHERE id = 1;",
	}
	tt := ui.NewTester(c.View(), 960, 640)
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		c.Payload.History.Add(&domain.Entry{Kind: domain.KindFiles, Files: []string{path}, Text: path, At: time.Now()}, 100)
		c.Select(c.Visible()[0].ID)
		tt.Frame()
		joined := strings.Join(tt.Texts(), "|")
		if !strings.Contains(joined, "预览："+name) {
			t.Errorf("%s preview title missing: %v", name, tt.Texts())
		}
	}
}

func TestMoreLogRendering(t *testing.T) {
	c, b := newTestController(t)
	access := "127.0.0.1 - - [28/Dec/2026:16:00:00 +0800] \"GET /index.html HTTP/1.1\" 404 153 \"-\" \"curl/8.0\"\n" +
		"127.0.0.1 - - [28/Dec/2026:16:00:01 +0800] \"GET /ok HTTP/1.1\" 200 10 \"-\" \"curl/8.0\"\n"
	b.item = ClipboardItem{Text: access}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"日志", "404", "GET /index.html HTTP/1.1", "127.0.0.1", "WARN"} {
		if !strings.Contains(joined, want) {
			t.Errorf("access log preview missing %q: %v", want, tt.Texts())
		}
	}

	b.item = ClipboardItem{Text: "{\"level\":\"error\",\"ts\":\"2026-12-28T16:00:00Z\",\"msg\":\"boom\",\"code\":500}\n{\"level\":\"info\",\"msg\":\"ok\"}\n"}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	for _, want := range []string{"ERROR", "boom", "code=500", "INFO", "ok"} {
		if !strings.Contains(joined, want) {
			t.Errorf("json log preview missing %q: %v", want, tt.Texts())
		}
	}

	b.item = ClipboardItem{Text: "2026-12-28 16:00:00 ERROR panic occurred\n    at foo.Bar()\n    at main.main()\n"}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	for _, want := range []string{"ERROR", "panic occurred", "at foo.Bar()", "at main.main()"} {
		if !strings.Contains(joined, want) {
			t.Errorf("stack trace preview missing %q: %v", want, tt.Texts())
		}
	}
}

func TestSpringBootLogRendering(t *testing.T) {
	c, b := newTestController(t)
	line := "2026-01-02T03:04:05.678+09:00 DEBUG 12345 --- [demo-app] [worker-1] demo.service                   : [42ms] SELECT id, name FROM demo_table LIMIT 10"
	b.item = ClipboardItem{Text: line + "\n= 100\n"}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"日志", "DEBUG", "2026-01-02T03:04:05.678+09:00", "SELECT id, name", "pid=12345", "app=demo-app", "thread=worker-1", "logger=demo.service", "duration=42ms", "= 100"} {
		if !strings.Contains(joined, want) {
			t.Errorf("spring log preview missing %q: %v", want, tt.Texts())
		}
	}
}
