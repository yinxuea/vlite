package domain

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// LogEntry 是解析后的一条日志：时间戳（可空）、级别、正文、结构化字段与续行。
type LogEntry struct {
	Time    string
	Level   string // FATAL / ERROR / WARN / NOTICE / INFO / SUCCESS / DEBUG / TRACE
	Message string
	Detail  []string   // 续行（堆栈、异常、多行消息）
	Fields  []LogField // JSON / logfmt / IIS 等结构化字段
	Access  *LogAccess // Apache / Nginx 访问日志
}

// LogField 是结构化日志的一个键值字段。
type LogField struct {
	Key   string
	Value string
}

// LogAccess 是 Apache / Nginx 访问日志解析结果。
type LogAccess struct {
	Remote    string
	Time      string
	Request   string
	Status    string
	Size      string
	Referer   string
	UserAgent string
}

// SubtitleCue 是一条字幕：时间范围与文本。
type SubtitleCue struct {
	Start string
	End   string
	Text  string
}

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

	logLevelRe = regexp.MustCompile(`(?i)\b(FATAL|PANIC|CRITICAL|ASSERT|ERROR|ERR|WARNING|WARN|NOTICE|INFO|DEBUG|DBG|TRACE|VERBOSE|VRB|SUCCESS|FTL|WRN|INF)\b`)

	// 常见时间戳前缀：ISO8601 / 日期时间 / 仅时间 / syslog / Apache 时间。
	timePrefixRe = regexp.MustCompile(`^\[?(` +
		`\d{4}[-/]\d{1,2}[-/]\d{1,2}[T ]\d{1,2}:\d{2}:\d{2}(?:[.,]\d{1,9})?(?:Z|[+-]\d{2}:?\d{2})?` +
		`|\d{1,2}:\d{2}:\d{2}(?:[.,]\d{1,9})?` +
		`|\d{4}[-/]\d{1,2}[-/]\d{1,2}` +
		`|[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}` +
		`|\d{1,2}/[A-Z][a-z]{2}/\d{4}:\d{2}:\d{2}:\d{2}(?:\s+[+-]\d{4})?` +
		`)\]?`)

	serilogRe = regexp.MustCompile(`^\[(\d{2}:\d{2}:\d{2})(?:[.,]\d+)?\s+([A-Z]{3})\]\s*(.*)$`)
	logcatRe  = regexp.MustCompile(`^(\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}\.\d+)\s+\d+\s+\d+\s+([VDIWEFA])\s+(.*)$`)
	// Spring Boot / Logback 默认格式（示例为合成数据）：
	// 2026-01-02T03:04:05.678+09:00 DEBUG 12345 --- [demo-app] [worker-1] demo.service : [42ms] SQL...
	springRe  = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\s+([A-Z]+)\s+(\d+)\s+---\s+\[([^\]]*)\]\s+\[([^\]]*)\]\s+(\S+)\s*:\s*(.*)$`)
	springDur = regexp.MustCompile(`^\[(\d+(?:\.\d+)?\s*(?:ms|s|µs|ns))\]\s*(.*)$`)
	accessRe  = regexp.MustCompile(`^(\S+)\s+\S+\s+\S+\s+\[([^\]]+)\]\s+"([^"]*)"\s+(\d{3})\s+(\S+)(?:\s+"([^"]*)"\s+"([^"]*)")?`)
	criRe     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}))\s+(stdout|stderr)\s+[FP]\s?(.*)$`)
	syslogRe  = regexp.MustCompile(`^([A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(\S+)\s+([^:\[\s]+)(?:\[\d+\])?:\s*(.*)$`)
	rfc5424Re = regexp.MustCompile(`^<\d+>\d?\s*\S*\s*(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?)\s+\S+\s+(\S+)\s+(\S+)\s+(\S+)\s+(.*)$`)

	srtTimeRe = regexp.MustCompile(`^\d{1,2}:\d{2}:\d{2}[.,]\d{1,3}\s*-->\s*\d{1,2}:\d{2}:\d{2}[.,]\d{1,3}`)
	vttTimeRe = regexp.MustCompile(`^\d{1,2}:\d{2}(?::\d{2})?\.\d{1,3}\s*-->\s*\d{1,2}:\d{2}(?::\d{2})?\.\d{1,3}`)
	yamlKeyRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+\s*:\s+\S|^[A-Za-z0-9_.-]+\s*:\s*$`)
	iniKeyRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]+\s*=\s*\S`)
	sectionRe = regexp.MustCompile(`^\[[^\]\r\n]+\]$`)
)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

func normalizeLevel(token string) string {
	switch strings.ToUpper(strings.TrimSpace(token)) {
	case "FATAL", "PANIC", "CRITICAL", "ASSERT", "FTL":
		return "FATAL"
	case "ERROR", "ERR":
		return "ERROR"
	case "WARNING", "WARN", "WRN":
		return "WARN"
	case "NOTICE":
		return "NOTICE"
	case "INFO", "INF":
		return "INFO"
	case "SUCCESS":
		return "SUCCESS"
	case "DEBUG", "DBG":
		return "DEBUG"
	case "TRACE", "VERBOSE", "VRB":
		return "TRACE"
	}
	return ""
}

// ParseLogLine 解析一行日志，支持常见时间戳/级别、logfmt、JSON 日志、
// Android logcat、syslog、Kubernetes CRI、Serilog 与 Apache/Nginx 访问日志。
func ParseLogLine(line string) LogEntry {
	raw := stripANSI(line)
	e := LogEntry{Message: raw}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return e
	}
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		if je, ok := parseJSONLog(trimmed); ok {
			return je
		}
	}
	if strings.Contains(trimmed, "=") {
		if fe, ok := parseLogfmt(trimmed); ok {
			return fe
		}
	}
	if m := serilogRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Level = normalizeLevel(m[2])
		e.Message = strings.TrimSpace(m[3])
		return e
	}
	if m := logcatRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Level = normalizeLogcatLevel(m[2])
		e.Message = strings.TrimSpace(m[3])
		return e
	}
	if m := springRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Level = normalizeLevel(m[2])
		msg := strings.TrimSpace(m[7])
		e.Fields = []LogField{
			{Key: "pid", Value: m[3]},
			{Key: "app", Value: m[4]},
			{Key: "thread", Value: m[5]},
			{Key: "logger", Value: m[6]},
		}
		if dm := springDur.FindStringSubmatch(msg); dm != nil {
			e.Fields = append(e.Fields, LogField{Key: "duration", Value: strings.TrimSpace(dm[1])})
			msg = dm[2]
		}
		e.Message = msg
		return e
	}
	if m := accessRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[2]
		e.Access = &LogAccess{
			Remote: m[1], Time: m[2], Request: m[3], Status: m[4],
			Size: m[5], Referer: m[6], UserAgent: m[7],
		}
		e.Message = m[3]
		e.Level = levelFromStatus(m[4])
		return e
	}
	if m := criRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Message = strings.TrimSpace(m[3])
		if m[2] == "stderr" {
			e.Level = "ERROR"
		} else {
			e.Level = "INFO"
		}
		if inner := ParseLogLine(e.Message); inner.Time != "" || inner.Level != "" {
			if inner.Time != "" {
				e.Time = inner.Time
			}
			if inner.Level != "" {
				e.Level = inner.Level
			}
			if inner.Message != "" {
				e.Message = inner.Message
			}
		}
		return e
	}
	if m := rfc5424Re.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Message = strings.TrimSpace(m[5])
		if lv := normalizeLevel(m[4]); lv != "" {
			e.Level = lv
		} else {
			e.Level = levelFromText(e.Message)
		}
		return e
	}
	if m := syslogRe.FindStringSubmatch(trimmed); m != nil {
		e.Time = m[1]
		e.Message = strings.TrimSpace(m[4])
		e.Level = levelFromText(e.Message)
		return e
	}
	// 通用：时间戳前缀 + 级别标记 + 正文。
	rest := trimmed
	if m := timePrefixRe.FindStringSubmatch(rest); m != nil {
		e.Time = m[1]
		rest = strings.TrimSpace(strings.TrimPrefix(rest, m[0]))
		rest = strings.TrimLeft(rest, " -|:]\t")
	}
	if lv, msg, ok := splitLeadingLevel(rest); ok {
		e.Level = lv
		e.Message = msg
		return e
	}
	// 中间位置的级别标记，例如 "2026-12-28 16:00:00 - INFO - message"。
	if loc := logLevelRe.FindStringSubmatchIndex(rest); loc != nil && loc[0] <= 4 {
		if lv := normalizeLevel(rest[loc[2]:loc[3]]); lv != "" {
			e.Level = lv
			msg := strings.TrimSpace(rest[loc[1]:])
			msg = strings.TrimLeft(msg, " \t:]-|,>")
			if msg != "" {
				e.Message = msg
			}
			return e
		}
	}
	if e.Time != "" {
		e.Message = rest
	}
	return e
}

func normalizeLogcatLevel(letter string) string {
	switch strings.ToUpper(letter) {
	case "V":
		return "TRACE"
	case "D":
		return "DEBUG"
	case "I":
		return "INFO"
	case "W":
		return "WARN"
	case "E":
		return "ERROR"
	case "F", "A":
		return "FATAL"
	}
	return ""
}

// splitLeadingLevel 识别行首的级别标记：[INFO] / <warn> / (error) / INFO: / INFO| / - INFO - 等。
func splitLeadingLevel(rest string) (level, message string, ok bool) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", "", false
	}
	// 先跳过非级别的前导方括号组（如 log4j 的线程名 [main]），再识别级别。
	for strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end <= 1 {
			break
		}
		if lv := normalizeLevel(rest[1:end]); lv != "" {
			return lv, strings.TrimLeft(strings.TrimSpace(rest[end+1:]), " -|:\t"), true
		}
		rest = strings.TrimSpace(rest[end+1:])
	}
	for _, pair := range [][2]string{{"[", "]"}, {"<", ">"}, {"(", ")"}, {"{", "}"}} {
		if strings.HasPrefix(rest, pair[0]) {
			if end := strings.Index(rest, pair[1]); end > 1 {
				if lv := normalizeLevel(rest[1:end]); lv != "" {
					return lv, strings.TrimLeft(strings.TrimSpace(rest[end+1:]), " -|:\t"), true
				}
			}
		}
	}
	// 纯级别 token 开头（INFO ... / ERROR: ... / WARN|...）。
	token := rest
	if i := strings.IndexAny(token, " \t:|]-"); i >= 0 {
		token = token[:i]
	}
	if lv := normalizeLevel(token); lv != "" {
		msg := strings.TrimSpace(rest[len(token):])
		msg = strings.TrimLeft(msg, " \t:]-|,>")
		return lv, msg, true
	}
	return "", "", false
}

func levelFromStatus(status string) string {
	if len(status) == 3 {
		switch status[0] {
		case '5':
			return "ERROR"
		case '4':
			return "WARN"
		case '2', '3':
			return "INFO"
		}
	}
	return ""
}

func levelFromText(text string) string {
	low := strings.ToLower(text)
	for _, kw := range []struct{ word, level string }{
		{"fatal", "FATAL"}, {"panic", "FATAL"}, {"critical", "FATAL"},
		{"error", "ERROR"}, {"failed", "ERROR"}, {"failure", "ERROR"},
		{"warning", "WARN"}, {"warn", "WARN"},
		{"notice", "NOTICE"},
		{"debug", "DEBUG"}, {"trace", "TRACE"},
	} {
		if strings.Contains(low, kw.word) {
			return kw.level
		}
	}
	return ""
}

func parseJSONLog(line string) (LogEntry, bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil || len(obj) == 0 {
		return LogEntry{}, false
	}
	e := LogEntry{}
	used := map[string]bool{}
	pick := func(keys ...string) (string, bool) {
		for _, k := range keys {
			if v, ok := obj[k]; ok {
				used[k] = true
				return formatLogValue(v), true
			}
		}
		return "", false
	}
	levelRaw, hasLevel := pick("level", "Level", "lvl", "severity", "Severity", "SeverityText", "log.level")
	timeRaw, hasTime := pick("time", "Time", "ts", "timestamp", "Timestamp", "@t", "time_local")
	msgRaw, hasMsg := pick("msg", "message", "Message", "log", "body")
	if !hasLevel && !hasTime && !hasMsg {
		return LogEntry{}, false
	}
	e.Level = normalizeLevel(levelRaw)
	e.Time = timeRaw
	if strings.HasPrefix(strings.ToUpper(levelRaw), "WARNING") {
		e.Level = "WARN"
	}
	e.Message = msgRaw
	if stream, ok := obj["stream"]; ok {
		used["stream"] = true
		if s, _ := stream.(string); s == "stderr" && e.Level == "" {
			e.Level = "ERROR"
		}
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		if !used[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		e.Fields = append(e.Fields, LogField{Key: k, Value: formatLogValue(obj[k])})
	}
	return e, true
}

func formatLogValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func parseLogfmt(line string) (LogEntry, bool) {
	pairs := splitLogfmt(line)
	if len(pairs) == 0 {
		return LogEntry{}, false
	}
	e := LogEntry{}
	hasKey := false
	for _, kv := range pairs {
		k := strings.ToLower(kv[0])
		v := kv[1]
		switch k {
		case "level", "lvl", "loglevel", "severity":
			e.Level = normalizeLevel(v)
			hasKey = true
		case "time", "ts", "timestamp", "@t", "t":
			e.Time = v
			hasKey = true
		case "msg", "message":
			e.Message = v
			hasKey = true
		default:
			e.Fields = append(e.Fields, LogField{Key: kv[0], Value: v})
		}
	}
	if !hasKey || (e.Level == "" && e.Time == "" && e.Message == "") {
		return LogEntry{}, false
	}
	return e, true
}

func splitLogfmt(line string) [][2]string {
	var out [][2]string
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		for i < len(line) && line[i] != '=' && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		if i >= len(line) || line[i] != '=' {
			// 跳过非 key=value 的片段。
			for i < len(line) && line[i] != ' ' && line[i] != '\t' {
				i++
			}
			continue
		}
		key := line[start:i]
		i++ // '='
		var val string
		if i < len(line) && (line[i] == '"' || line[i] == '\'') {
			quote := line[i]
			i++
			var b strings.Builder
			for i < len(line) && line[i] != quote {
				if line[i] == '\\' && i+1 < len(line) {
					i++
				}
				b.WriteByte(line[i])
				i++
			}
			if i < len(line) {
				i++
			}
			val = b.String()
		} else {
			vs := i
			for i < len(line) && line[i] != ' ' && line[i] != '\t' {
				i++
			}
			val = line[vs:i]
		}
		out = append(out, [2]string{key, val})
	}
	return out
}

// ParseLog 把整段日志解析成条目列表：自动识别 Apache/Nginx、IIS W3C、
// JSON Lines、logfmt、syslog、logcat、Serilog 与普通行式日志，并把无时间/级别的
// 续行（堆栈、异常、多行消息）挂到上一条日志的 Detail。
func ParseLog(text string) []LogEntry {
	s := strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	if isIISLog(lines) {
		return parseIIS(lines)
	}
	var out []LogEntry
	for _, raw := range lines {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		e := ParseLogLine(raw)
		structured := e.Time != "" || e.Level != "" || e.Access != nil || len(e.Fields) > 0
		if !structured {
			if len(out) > 0 {
				out[len(out)-1].Detail = append(out[len(out)-1].Detail, strings.TrimRight(stripANSI(raw), " \t"))
				continue
			}
			e.Message = stripANSI(raw)
		}
		out = append(out, e)
	}
	return out
}

func isIISLog(lines []string) bool {
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		return strings.HasPrefix(t, "#Fields:")
	}
	return false
}

func parseIIS(lines []string) []LogEntry {
	var fields []string
	var out []LogEntry
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#Fields:") {
			fields = strings.Fields(strings.TrimSpace(strings.TrimPrefix(t, "#Fields:")))
			continue
		}
		if strings.HasPrefix(t, "#") || len(fields) == 0 {
			continue
		}
		vals := strings.Fields(t)
		e := LogEntry{}
		var status, method, uri, timeTaken string
		for i, f := range fields {
			v := ""
			if i < len(vals) {
				v = vals[i]
			}
			lf := strings.ToLower(f)
			switch lf {
			case "date":
				e.Time = v
			case "time":
				if e.Time != "" {
					e.Time += " " + v
				} else {
					e.Time = v
				}
			case "sc-status":
				status = v
			case "cs-method":
				method = v
			case "cs-uri-stem":
				uri = v
			case "time-taken":
				timeTaken = v
			default:
				if v != "" && v != "-" {
					e.Fields = append(e.Fields, LogField{Key: f, Value: v})
				}
			}
		}
		if status != "" {
			e.Fields = append(e.Fields, LogField{Key: "sc-status", Value: status})
		}
		if timeTaken != "" {
			e.Fields = append(e.Fields, LogField{Key: "time-taken", Value: timeTaken})
		}
		e.Level = levelFromStatus(status)
		e.Message = strings.TrimSpace(method + " " + uri)
		if e.Message == "" {
			e.Message = t
		}
		out = append(out, e)
	}
	return out
}

func looksLikeSubtitle(s string) bool {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(s)), "WEBVTT") {
		return true
	}
	lines := strings.SplitN(strings.ReplaceAll(s, "\r\n", "\n"), "\n", 30)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if srtTimeRe.MatchString(line) || vttTimeRe.MatchString(line) {
			return true
		}
		if strings.HasPrefix(line, "Dialogue:") && strings.Count(line, ",") >= 9 {
			return true
		}
	}
	return false
}

func looksLikeLog(s string) bool {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if isIISLog(lines) {
		return true
	}
	matched, considered := 0, 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		considered++
		if considered > 15 {
			break
		}
		e := ParseLogLine(line)
		if e.Time != "" || e.Level != "" || e.Access != nil || len(e.Fields) > 0 {
			matched++
		}
	}
	// 单行带时间戳/级别的日志也按日志渲染；含堆栈续行时允许少量未匹配行。
	return matched >= 2 || (matched >= 1 && matched*2 >= considered)
}

func looksLikeYAML(s string) bool {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	matched, considered := 0, 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "---") {
			continue
		}
		considered++
		if considered > 12 {
			break
		}
		if yamlKeyRe.MatchString(line) || strings.HasPrefix(line, "- ") {
			matched++
		}
	}
	if considered == 0 || matched < 2 {
		return false
	}
	return matched*2 >= considered
}

func looksLikeINI(s string) bool {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	sections, keys := 0, 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if sectionRe.MatchString(line) {
			sections++
			continue
		}
		if iniKeyRe.MatchString(line) {
			keys++
		}
	}
	return keys >= 2 && (sections >= 1 || keys >= 4)
}
