package domain

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"path/filepath"
	"strings"
)

// DocKind 是剪贴板文本内容的文档类型，用于详情页选择渲染方式。
// 它只描述内容形态，不改写 Entry.Kind（文本 / 链接 / 文件 / 图片）。
type DocKind string

const (
	DocPlain    DocKind = "plain"
	DocMarkdown DocKind = "markdown"
	DocHTML     DocKind = "html"
	DocRTF      DocKind = "rtf"
	DocJSON     DocKind = "json"
	DocCSV      DocKind = "csv"
	DocCode     DocKind = "code"
	DocDOCX     DocKind = "docx"
	DocXLSX     DocKind = "xlsx"
	DocPPTX     DocKind = "pptx"
	DocLog      DocKind = "log"
	DocXML      DocKind = "xml"
	DocYAML     DocKind = "yaml"
	DocTOML     DocKind = "toml"
	DocINI      DocKind = "ini"
	DocSQL      DocKind = "sql"
	DocSubtitle DocKind = "subtitle"
)

// Label 返回文档类型在界面上的名称。
func (d DocKind) Label() string {
	switch d {
	case DocMarkdown:
		return "Markdown"
	case DocHTML:
		return "HTML"
	case DocRTF:
		return "RTF"
	case DocJSON:
		return "JSON"
	case DocCSV:
		return "CSV / 表格"
	case DocCode:
		return "代码"
	case DocDOCX:
		return "Word 文档"
	case DocXLSX:
		return "Excel 表格"
	case DocPPTX:
		return "PowerPoint 幻灯片"
	case DocLog:
		return "日志"
	case DocXML:
		return "XML / SVG"
	case DocYAML:
		return "YAML"
	case DocTOML:
		return "TOML"
	case DocINI:
		return "INI / 配置"
	case DocSQL:
		return "SQL"
	case DocSubtitle:
		return "字幕"
	default:
		return "纯文本"
	}
}

// Renderable 表示该类型有比原始文本更丰富的渲染方式。
func (d DocKind) Renderable() bool {
	switch d {
	case DocMarkdown, DocHTML, DocRTF, DocJSON, DocCSV, DocCode, DocDOCX, DocXLSX, DocPPTX,
		DocLog, DocXML, DocYAML, DocTOML, DocINI, DocSQL, DocSubtitle:
		return true
	default:
		return false
	}
}

// DetectDocument 根据文本内容猜测文档类型。纯文本返回 DocPlain。
func DetectDocument(text string) DocKind {
	s := strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if s == "" {
		return DocPlain
	}
	if strings.HasPrefix(s, `{\rtf`) {
		return DocRTF
	}
	if looksLikeSubtitle(s) {
		return DocSubtitle
	}
	if looksLikeLog(s) {
		return DocLog
	}
	if looksLikeHTML(s) {
		return DocHTML
	}
	if (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && json.Valid([]byte(s)) {
		return DocJSON
	}
	if looksLikeMarkdown(s) {
		return DocMarkdown
	}
	if looksLikeDelimited(s) {
		return DocCSV
	}
	if looksLikeYAML(s) {
		return DocYAML
	}
	if looksLikeINI(s) {
		return DocINI
	}
	if looksLikeCode(s) {
		return DocCode
	}
	return DocPlain
}

// DocumentKindForFile 按扩展名 / 常见文件名判断文档类型；未知返回 ok=false。
func DocumentKindForFile(path string) (DocKind, bool) {
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "dockerfile", "makefile", "cmakelists.txt":
		return DocCode, true
	case "syslog", "messages", "dmesg", "stdout", "stderr", "access_log", "error_log",
		"localhost_access_log", "access.log", "error.log", "auth.log", "secure":
		return DocLog, true
	}
	// 轮转日志：app.log.1 / app.log-2026-12-28 / app.2026-12-28.log。
	if strings.Contains(base, ".log.") || strings.Contains(base, ".log-") ||
		strings.HasSuffix(base, "_log") || strings.HasSuffix(base, "_access") {
		return DocLog, true
	}
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".md", ".markdown", ".mdown", ".mkd":
		return DocMarkdown, true
	case ".html", ".htm", ".xhtml":
		return DocHTML, true
	case ".rtf":
		return DocRTF, true
	case ".json", ".jsonc":
		return DocJSON, true
	case ".csv", ".tsv":
		return DocCSV, true
	case ".docx":
		return DocDOCX, true
	case ".xlsx":
		return DocXLSX, true
	case ".pptx":
		return DocPPTX, true
	case ".log", ".out", ".err", ".trace", ".jsonl", ".ndjson", ".access", ".audit",
		".syslog", ".debug", ".info", ".warn", ".fatal", ".verbose":
		return DocLog, true
	case ".xml", ".xsd", ".xsl", ".xslt", ".svg", ".plist":
		return DocXML, true
	case ".yaml", ".yml":
		return DocYAML, true
	case ".toml":
		return DocTOML, true
	case ".ini", ".cfg", ".conf", ".properties", ".env", ".editorconfig":
		return DocINI, true
	case ".sql":
		return DocSQL, true
	case ".srt", ".vtt", ".ass", ".ssa":
		return DocSubtitle, true
	case ".txt", ".text", ".nfo":
		return DocPlain, true
	case ".css", ".scss", ".less", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx",
		".go", ".py", ".rb", ".rs", ".java", ".kt", ".swift", ".c", ".h", ".cc",
		".cpp", ".hpp", ".cs", ".php", ".sh", ".bash", ".zsh", ".ps1", ".bat",
		".cmd", ".vue", ".svelte", ".lua", ".r", ".dart", ".scala", ".pl",
		".ex", ".exs", ".hs", ".clj", ".proto", ".graphql", ".gql", ".nix", ".zig":
		return DocCode, true
	}
	return DocPlain, false
}

// PrettyJSON 格式化 JSON；不是合法 JSON 时返回原文与 false。
func PrettyJSON(text string) (string, bool) {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(text)), "", "  "); err != nil {
		return text, false
	}
	return out.String(), true
}

// CSVToMarkdown 把 CSV / TSV 转成 Markdown 表格，供统一渲染；
// 最多取前 500 行、前 30 列，避免超宽表格拖慢界面。
func CSVToMarkdown(text string) (string, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if s == "" {
		return "", false
	}
	comma := ','
	if firstLine := s[:strings.IndexByte(s+"\n", '\n')]; strings.Count(firstLine, "\t") > strings.Count(firstLine, ",") {
		comma = '\t'
	}
	r := csv.NewReader(strings.NewReader(s))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return "", false
	}
	md := rowsToMarkdown(rows)
	return md, md != ""
}

// rowsToMarkdown 把二维表格转成 Markdown 表格，最多 500 行、30 列。
func rowsToMarkdown(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	if len(rows) > 500 {
		rows = rows[:500]
	}
	cols := 0
	for _, row := range rows {
		if len(row) > cols {
			cols = len(row)
		}
	}
	if cols == 0 {
		return ""
	}
	if cols > 30 {
		cols = 30
	}
	var b strings.Builder
	writeRow := func(row []string) {
		b.WriteString("|")
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			cell = strings.ReplaceAll(cell, "|", `\|`)
			cell = strings.ReplaceAll(cell, "\r\n", "<br>")
			cell = strings.ReplaceAll(cell, "\n", "<br>")
			cell = strings.ReplaceAll(cell, "\r", "<br>")
			b.WriteString(" ")
			b.WriteString(cell)
			b.WriteString(" |")
		}
		b.WriteString("\n")
	}
	writeRow(rows[0])
	b.WriteString("|")
	for i := 0; i < cols; i++ {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, row := range rows[1:] {
		writeRow(row)
	}
	return b.String()
}

func looksLikeHTML(s string) bool {
	low := strings.ToLower(s)
	for _, prefix := range []string{"<!doctype html", "<html", "<head", "<body", "<div", "<table", "<article", "<section", "<main", "<p>", "<h1", "<h2", "<h3", "<ul", "<ol", "<pre", "<span", "<br", "<img", "<a "} {
		if strings.HasPrefix(low, prefix) {
			return strings.Contains(low, ">") && (strings.Contains(low, "</") || strings.Contains(low, "/>"))
		}
	}
	return false
}

func looksLikeMarkdown(s string) bool {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	score := 0
	nonEmpty := 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		nonEmpty++
		switch {
		case strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~"):
			score += 2
		case strings.HasPrefix(line, "#"):
			hashes := 0
			for hashes < len(line) && line[hashes] == '#' {
				hashes++
			}
			if hashes <= 6 && hashes < len(line) && line[hashes] == ' ' {
				if nonEmpty == 1 {
					score += 2
				} else {
					score++
				}
			}
		case strings.HasPrefix(line, "> "):
			score++
		case strings.HasPrefix(line, "- [ ] ") || strings.HasPrefix(line, "- [x] ") || strings.HasPrefix(line, "- [X] "):
			score += 2
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ "):
			score++
		case isOrderedListLine(line):
			score++
		case strings.Contains(line, "]("):
			score++
		case strings.Contains(line, "**") || strings.Contains(line, "__"):
			score++
		case strings.Contains(line, "`") && !strings.HasPrefix(line, "```"):
			score++
		case isTableSeparator(line):
			score += 2
		case line == "---" || line == "***" || line == "___":
			score++
		}
		if score >= 2 {
			return true
		}
	}
	return score >= 2
}

func isOrderedListLine(line string) bool {
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(line) && line[i] == '.' && line[i+1] == ' '
}

func isTableSeparator(line string) bool {
	if !strings.Contains(line, "|") || !strings.Contains(line, "-") {
		return false
	}
	for _, r := range line {
		if r != '|' && r != '-' && r != ':' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

func looksLikeDelimited(s string) bool {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var sample []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		sample = append(sample, line)
		if len(sample) >= 8 {
			break
		}
	}
	if len(sample) < 2 {
		return false
	}
	for _, comma := range []rune{',', '\t', ';'} {
		r := csv.NewReader(strings.NewReader(strings.Join(sample, "\n")))
		r.Comma = comma
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil || len(rows) < 2 {
			continue
		}
		cols := len(rows[0])
		if cols < 2 || cols > 30 {
			continue
		}
		ok := true
		for _, row := range rows[1:] {
			if len(row) != cols {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func looksLikeCode(s string) bool {
	if strings.HasPrefix(s, "#!") {
		return true
	}
	low := strings.ToLower(s)
	score := 0
	for _, marker := range []string{
		"package ", "func ", "import ", "class ", "def ", "function ",
		"const ", "let ", "var ", "return ", "#include", "public static",
		"<?xml", "select ", "=>", "->", "::", "</", ");", "{\n",
	} {
		if strings.Contains(low, marker) {
			score++
		}
	}
	if strings.Count(s, "\n") >= 2 && strings.ContainsAny(s, "{};=") {
		score++
	}
	return score >= 2
}
