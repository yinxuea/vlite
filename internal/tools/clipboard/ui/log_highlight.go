package clipboardui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// sqlKeywords 是日志正文里常见 SQL / 结构化关键字，用于轻量着色。
var sqlKeywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "AND": true, "OR": true, "NOT": true,
	"ORDER": true, "BY": true, "GROUP": true, "HAVING": true, "LIMIT": true, "OFFSET": true,
	"SETTINGS": true, "AS": true, "ON": true, "JOIN": true, "LEFT": true, "RIGHT": true,
	"INNER": true, "OUTER": true, "FULL": true, "CROSS": true, "UNION": true, "ALL": true,
	"INSERT": true, "INTO": true, "VALUES": true, "UPDATE": true, "SET": true, "DELETE": true,
	"CREATE": true, "TABLE": true, "INDEX": true, "VIEW": true, "ALTER": true, "DROP": true,
	"PREWHERE": true, "ASC": true, "DESC": true, "NULL": true, "IS": true, "IN": true,
	"LIKE": true, "BETWEEN": true, "CASE": true, "WHEN": true, "THEN": true, "ELSE": true,
	"END": true, "DISTINCT": true, "PARTITION": true, "OVER": true, "WITH": true,
	"EXISTS": true, "TRUE": true, "FALSE": true, "COUNT": true, "SUM": true, "AVG": true,
	"MIN": true, "MAX": true, "INTERVAL": true, "FORMAT": true, "TOP": true,
}

// highlightLogMessage 把日志正文切成带颜色的 span：SQL 关键字、字符串、数字、
// 注释与 JSON 键都有独立颜色，其余保持正文色。
func highlightLogMessage(msg string) []ui.Span {
	var spans []ui.Span
	lastPlain := false
	plain := func(text string) {
		if text == "" {
			return
		}
		if lastPlain && len(spans) > 0 {
			spans[len(spans)-1].Text += text
			return
		}
		spans = append(spans, ui.Span{Text: text})
		lastPlain = true
	}
	styled := func(text string, attr s.Attr) {
		if text == "" {
			return
		}
		spans = append(spans, ui.Span{Text: text, Style: attr})
		lastPlain = false
	}
	i := 0
	for i < len(msg) {
		c := msg[i]
		// SQL 行注释 -- 到行尾。
		if c == '-' && i+1 < len(msg) && msg[i+1] == '-' {
			styled(msg[i:], s.Of(s.TextColor(cMuted), s.Italic(true)))
			break
		}
		// 单/双引号字符串；双引号后紧跟冒号视为 JSON 键。
		if c == '\'' || c == '"' {
			quote := c
			j := i + 1
			for j < len(msg) {
				if msg[j] == '\\' && j+1 < len(msg) {
					j += 2
					continue
				}
				if msg[j] == quote {
					if j+1 < len(msg) && msg[j+1] == quote {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			token := msg[i:j]
			k := j
			for k < len(msg) && (msg[k] == ' ' || msg[k] == '\t') {
				k++
			}
			if quote == '"' && k < len(msg) && msg[k] == ':' {
				styled(token, s.Of(s.TextColor(cAccent), s.FontWeight(s.Semibold)))
			} else {
				styled(token, s.TextColor(cSuccess))
			}
			i = j
			continue
		}
		// 数字（含负数、小数、十六进制）。
		if isDigit(c) || (c == '-' && i+1 < len(msg) && isDigit(msg[i+1]) && (i == 0 || !isIdentByte(msg[i-1]))) {
			j := i + 1
			for j < len(msg) && (isDigit(msg[j]) || msg[j] == '.' || msg[j] == 'x' || msg[j] == 'X' ||
				(msg[j] >= 'a' && msg[j] <= 'f') || (msg[j] >= 'A' && msg[j] <= 'F')) {
				j++
			}
			styled(msg[i:j], s.TextColor(cWarning))
			i = j
			continue
		}
		// 标识符 / 关键字。
		if isIdentStart(c) {
			j := i + 1
			for j < len(msg) && isIdentByte(msg[j]) {
				j++
			}
			word := msg[i:j]
			if sqlKeywords[strings.ToUpper(word)] {
				styled(word, s.Of(s.TextColor(cAccent), s.FontWeight(s.Semibold)))
			} else {
				plain(word)
			}
			i = j
			continue
		}
		// 其余字符合并。
		j := i + 1
		for j < len(msg) && !isIdentStart(msg[j]) && msg[j] != '\'' && msg[j] != '"' && !isDigit(msg[j]) &&
			!(msg[j] == '-' && j+1 < len(msg) && msg[j+1] == '-') {
			j++
		}
		plain(msg[i:j])
		i = j
	}
	return spans
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentByte(c byte) bool {
	return isIdentStart(c) || isDigit(c)
}

// highlightFields 把结构化字段渲染成 key=value 的彩色片段。
func highlightFields(fields []domain.LogField) []ui.Span {
	var spans []ui.Span
	for i, f := range fields {
		if i > 0 {
			spans = append(spans, ui.Span{Text: "  "})
		}
		spans = append(spans,
			ui.Span{Text: f.Key, Style: s.TextColor(cMuted)},
			ui.Span{Text: "=", Style: s.TextColor(cMuted)},
			ui.Span{Text: f.Value, Style: s.Of(s.TextColor(cAccent), s.FontWeight(s.Semibold))},
		)
	}
	return spans
}
