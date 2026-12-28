package domain

import (
	"strings"
	"testing"
)

func TestDetectLogAndParseLogLine(t *testing.T) {
	logText := "[2026-12-28 16:00:00] INFO  VLite 启动\n[2026-12-28 16:00:01] WARN  热键占用\n2026-12-28 16:00:02 ERROR 打开失败\n"
	if got := DetectDocument(logText); got != DocLog {
		t.Fatalf("DetectDocument(log) = %q, want log", got)
	}
	cases := []struct {
		line, time, level, msg string
	}{
		{"[2026-12-28 16:00:00] INFO  VLite 启动", "2026-12-28 16:00:00", "INFO", "VLite 启动"},
		{"[2026-12-28 16:00:01] WARN  热键占用", "2026-12-28 16:00:01", "WARN", "热键占用"},
		{"2026-12-28 16:00:02 ERROR 打开失败", "2026-12-28 16:00:02", "ERROR", "打开失败"},
		{"plain message without level", "", "", "plain message without level"},
	}
	for _, tc := range cases {
		got := ParseLogLine(tc.line)
		if got.Time != tc.time || got.Level != tc.level || got.Message != tc.msg {
			t.Errorf("ParseLogLine(%q) = %+v, want time=%q level=%q msg=%q", tc.line, got, tc.time, tc.level, tc.msg)
		}
	}
	if got, _ := DocumentKindForFile("vlite.log"); got != DocLog {
		t.Errorf("vlite.log kind = %q", got)
	}
}

func TestNewFileFormats(t *testing.T) {
	cases := map[string]DocKind{
		"app.log":             DocLog,
		"trace.out":           DocLog,
		"config.yaml":         DocYAML,
		"config.yml":          DocYAML,
		"Cargo.toml":          DocTOML,
		"app.ini":             DocINI,
		"settings.properties": DocINI,
		"page.svg":            DocXML,
		"data.xml":            DocXML,
		"query.sql":           DocSQL,
		"movie.srt":           DocSubtitle,
		"movie.vtt":           DocSubtitle,
		"movie.ass":           DocSubtitle,
	}
	for path, want := range cases {
		got, known := DocumentKindForFile(path)
		if !known || got != want {
			t.Errorf("%s: kind = %q known=%v, want %q", path, got, known, want)
		}
	}
	// 内容识别
	if got := DetectDocument("server:\n  port: 8080\n  host: localhost\n"); got != DocYAML {
		t.Errorf("YAML detect = %q", got)
	}
	if got := DetectDocument("[section]\nkey1=value1\nkey2=value2\n"); got != DocINI {
		t.Errorf("INI detect = %q", got)
	}
}

func TestParseSubtitles(t *testing.T) {
	srt := "1\n00:00:01,000 --> 00:00:03,500\n你好\n世界\n\n2\n00:00:04,000 --> 00:00:06,000\n第二句\n"
	cues := ParseSubtitles(srt)
	if len(cues) != 2 || cues[0].Start != "00:00:01,000" || cues[0].End != "00:00:03,500" || cues[0].Text != "你好\n世界" {
		t.Fatalf("SRT cues = %+v", cues)
	}
	vtt := "WEBVTT\n\n00:01.000 --> 00:03.000\nHello\n\n00:04.000 --> 00:06.000\nWorld\n"
	cues = ParseSubtitles(vtt)
	if len(cues) != 2 || cues[0].Text != "Hello" {
		t.Fatalf("VTT cues = %+v", cues)
	}
	ass := "[Events]\nDialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\\i1}Hello\\NWorld\n"
	cues = ParseSubtitles(ass)
	if len(cues) != 1 || cues[0].Text != "Hello\nWorld" {
		t.Fatalf("ASS cues = %+v", cues)
	}
	if got := DetectDocument(srt); got != DocSubtitle {
		t.Errorf("SRT detect = %q", got)
	}
}

func TestMoreLogFormats(t *testing.T) {
	cases := []struct {
		name  string
		line  string
		time  string
		level string
		msg   string
	}{
		{"logfmt", `time=2026-12-28T16:00:00Z level=info msg="server started" port=8080`, "2026-12-28T16:00:00Z", "INFO", "server started"},
		{"zap json", `{"level":"error","ts":"2026-12-28T16:00:00Z","msg":"boom","code":500}`, "2026-12-28T16:00:00Z", "ERROR", "boom"},
		{"docker json", `{"log":"hello","stream":"stderr","time":"2026-12-28T16:00:00Z"}`, "2026-12-28T16:00:00Z", "ERROR", "hello"},
		{"logcat", `12-28 16:00:00.123  1234  5678 E Tag: crash`, "12-28 16:00:00.123", "ERROR", "Tag: crash"},
		{"syslog", `Dec 28 16:00:00 host sshd[123]: error: auth failed`, "Dec 28 16:00:00", "ERROR", "error: auth failed"},
		{"cri", `2026-12-28T16:00:00.000Z stdout F hello world`, "2026-12-28T16:00:00.000Z", "INFO", "hello world"},
		{"serilog", `[16:00:00 INF] started`, "16:00:00", "INFO", "started"},
		{"bracket level", `[2026-12-28 16:00:00] [WARNING] disk almost full`, "2026-12-28 16:00:00", "WARN", "disk almost full"},
		{"python", `2026-12-28 16:00:00,123 - DEBUG - module - detail`, "2026-12-28 16:00:00,123", "DEBUG", "module - detail"},
		{"fatal", `2026-12-28 16:00:00 FATAL cannot continue`, "2026-12-28 16:00:00", "FATAL", "cannot continue"},
		{"ansi", "\x1b[31mERROR\x1b[0m colored message", "", "ERROR", "colored message"},
	}
	for _, tc := range cases {
		got := ParseLogLine(tc.line)
		if got.Time != tc.time || got.Level != tc.level || got.Message != tc.msg {
			t.Errorf("%s: ParseLogLine(%q) = time=%q level=%q msg=%q, want time=%q level=%q msg=%q",
				tc.name, tc.line, got.Time, got.Level, got.Message, tc.time, tc.level, tc.msg)
		}
	}
	// logfmt 额外字段。
	if got := ParseLogLine(`level=warn msg="slow" ms=120`); len(got.Fields) != 1 || got.Fields[0].Key != "ms" || got.Fields[0].Value != "120" {
		t.Errorf("logfmt fields = %+v", got.Fields)
	}
	// 访问日志。
	access := `127.0.0.1 - - [28/Dec/2026:16:00:00 +0800] "GET /index.html HTTP/1.1" 404 153 "-" "curl/8.0"`
	got := ParseLogLine(access)
	if got.Access == nil || got.Access.Status != "404" || got.Access.Request != "GET /index.html HTTP/1.1" || got.Level != "WARN" {
		t.Errorf("access log = %+v", got)
	}
	if got := ParseLogLine(`127.0.0.1 - - [28/Dec/2026:16:00:00 +0800] "GET / HTTP/1.1" 500 0`); got.Level != "ERROR" {
		t.Errorf("500 access level = %q", got.Level)
	}
}

func TestParseLogGroupsContinuationsAndIIS(t *testing.T) {
	text := "2026-12-28 16:00:00 ERROR panic occurred\n    at foo.Bar()\n    at main.main()\n2026-12-28 16:00:01 INFO recovered\n"
	entries := ParseLog(text)
	if len(entries) != 2 {
		t.Fatalf("entries = %d: %+v", len(entries), entries)
	}
	if entries[0].Level != "ERROR" || len(entries[0].Detail) != 2 || entries[1].Level != "INFO" {
		t.Errorf("continuation grouping = %+v", entries)
	}
	iis := "#Fields: date time s-ip cs-method cs-uri-stem sc-status time-taken\n" +
		"2026-12-28 16:00:00 127.0.0.1 GET /index.html 200 12\n" +
		"2026-12-28 16:00:01 127.0.0.1 POST /api/login 500 30\n"
	entries = ParseLog(iis)
	if len(entries) != 2 {
		t.Fatalf("IIS entries = %d", len(entries))
	}
	if entries[0].Level != "INFO" || entries[0].Message != "GET /index.html" || entries[1].Level != "ERROR" || entries[0].Time != "2026-12-28 16:00:00" {
		t.Errorf("IIS parse = %+v", entries)
	}
}

func TestMoreLogFileExtensions(t *testing.T) {
	cases := []string{
		"app.log.1", "app.log-2026-12-28", "app.log.2026-12-28", "syslog", "messages", "dmesg",
		"access_log", "error_log", "nginx.access", "events.jsonl", "stream.ndjson", "trace.out", "stderr",
	}
	for _, name := range cases {
		if got, known := DocumentKindForFile(name); !known || got != DocLog {
			t.Errorf("%s: kind = %q known=%v, want log", name, got, known)
		}
	}
}

func TestSpringBootLogLine(t *testing.T) {
	line := "2026-01-02T03:04:05.678+09:00 DEBUG 12345 --- [demo-app] [worker-1] demo.service                   : [42ms] SELECT id, name FROM demo_table WHERE id >= 100 LIMIT 10 SETTINGS max_execution_time = 20"
	got := ParseLogLine(line)
	if got.Time != "2026-01-02T03:04:05.678+09:00" || got.Level != "DEBUG" {
		t.Fatalf("spring time/level = %q / %q", got.Time, got.Level)
	}
	if !strings.HasPrefix(got.Message, "SELECT id, name") {
		t.Errorf("spring message = %q", got.Message)
	}
	fields := map[string]string{}
	for _, f := range got.Fields {
		fields[f.Key] = f.Value
	}
	if fields["pid"] != "12345" || fields["app"] != "demo-app" || fields["thread"] != "worker-1" ||
		fields["logger"] != "demo.service" || fields["duration"] != "42ms" {
		t.Errorf("spring fields = %+v", fields)
	}
	// 单行 Spring Boot 日志也要被识别为日志（而不是代码/纯文本）。
	if kind := DetectDocument(line); kind != DocLog {
		t.Errorf("single spring line detect = %q, want log", kind)
	}
	// 带续行（例如被换行拆开的 SQL 尾部）归到同一条日志。
	entries := ParseLog(line + "\n= 100\n")
	if len(entries) != 1 || len(entries[0].Detail) != 1 || strings.TrimSpace(entries[0].Detail[0]) != "= 100" {
		t.Errorf("spring continuation = %+v", entries)
	}
	// log4j 线程名在级别之前。
	l4j := ParseLogLine("2026-01-02 03:04:05.678 [main] INFO  demo.Service - hello")
	if l4j.Time != "2026-01-02 03:04:05.678" || l4j.Level != "INFO" || l4j.Message != "demo.Service - hello" {
		t.Errorf("log4j = %+v", l4j)
	}
}
