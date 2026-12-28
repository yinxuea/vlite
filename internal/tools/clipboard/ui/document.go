package clipboardui

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// maxDocPreviewBytes 是详情页读取单个文件做预览的上限，避免复制大文件后卡顿。
const maxDocPreviewBytes = 2 << 20

// maxOfficePreviewBytes 是 Office 文档解包预览的上限；docx/xlsx/pptx 本身是 zip，
// 允许比纯文本大一些，但仍防止误复制超大文件拖慢界面。
const maxOfficePreviewBytes = 16 << 20

// documentPreview 是详情页要渲染的一份文档内容。
type documentPreview struct {
	Kind     domain.DocKind
	Render   string // 用于渲染的源文本（HTML 为原始 HTML，Markdown 为 Markdown）
	Source   string // 切到「源码」时显示的原文
	FilePath string // 非空表示来自剪贴板里的单个文件
}

// entryDocument 判断条目是否能作为文档渲染；纯文本内联内容返回 ok=false。
func (c *Controller) entryDocument(e *domain.Entry) (documentPreview, bool) {
	if e == nil || e.Kind == domain.KindImage {
		return documentPreview{}, false
	}
	if e.Kind == domain.KindFiles && len(e.Files) == 1 {
		path := e.Files[0]
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			return documentPreview{}, false
		}
		kind, known := domain.DocumentKindForFile(path)
		if known && (kind == domain.DocDOCX || kind == domain.DocXLSX || kind == domain.DocPPTX) {
			if info.Size() > maxOfficePreviewBytes {
				return documentPreview{}, false
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return documentPreview{}, false
			}
			var md string
			var ok bool
			switch kind {
			case domain.DocDOCX:
				md, ok = domain.DOCXToMarkdown(data)
			case domain.DocXLSX:
				md, ok = domain.XLSXToMarkdown(data)
			case domain.DocPPTX:
				md, ok = domain.PPTXToMarkdown(data)
			}
			if !ok {
				return documentPreview{}, false
			}
			return documentPreview{Kind: kind, Render: md, Source: md, FilePath: path}, true
		}
		if info.Size() > maxDocPreviewBytes {
			return documentPreview{}, false
		}
		data, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return documentPreview{}, false
		}
		text := strings.TrimPrefix(string(data), "\ufeff")
		if !known {
			kind = domain.DetectDocument(text)
		}
		return documentPreview{Kind: kind, Render: text, Source: text, FilePath: path}, true
	}
	if e.HTML != "" {
		return documentPreview{Kind: domain.DocHTML, Render: e.HTML, Source: e.HTML}, true
	}
	if e.Kind == domain.KindFiles {
		return documentPreview{}, false
	}
	kind := domain.DetectDocument(e.Text)
	if kind == domain.DocPlain {
		return documentPreview{}, false
	}
	return documentPreview{Kind: kind, Render: e.Text, Source: e.Text}, true
}

// renderDocument 按文档类型渲染预览。
func (c *Controller) renderDocument(doc documentPreview) {
	switch doc.Kind {
	case domain.DocMarkdown:
		renderMarkdown(doc.Render)
	case domain.DocHTML:
		md := richtext.ParseHTML(doc.Render).Markdown()
		if strings.TrimSpace(md) == "" {
			renderCode(doc.Render, "", "html")
			return
		}
		renderMarkdown(md)
	case domain.DocRTF:
		md := richtext.ParseRTF([]byte(doc.Render)).Markdown()
		if strings.TrimSpace(md) == "" {
			renderCode(doc.Render, "", "")
			return
		}
		renderMarkdown(md)
	case domain.DocJSON:
		pretty, _ := domain.PrettyJSON(doc.Render)
		renderCode(pretty, "", "json")
	case domain.DocCSV:
		if md, ok := domain.CSVToMarkdown(doc.Render); ok {
			renderMarkdown(md)
			return
		}
		renderCode(doc.Render, doc.FilePath, "")
	case domain.DocCode:
		renderCode(doc.Render, doc.FilePath, "")
	case domain.DocLog:
		renderLog(doc.Render)
	case domain.DocXML:
		renderCode(doc.Render, doc.FilePath, "xml")
	case domain.DocYAML:
		renderCode(doc.Render, doc.FilePath, "yaml")
	case domain.DocTOML:
		renderCode(doc.Render, doc.FilePath, "toml")
	case domain.DocINI:
		renderCode(doc.Render, doc.FilePath, "toml")
	case domain.DocSQL:
		renderCode(doc.Render, doc.FilePath, "sql")
	case domain.DocSubtitle:
		renderSubtitle(doc.Render)
	case domain.DocDOCX, domain.DocXLSX, domain.DocPPTX:
		renderMarkdown(doc.Render)
	default:
		ui.Text(doc.Render).Style(detailTextStyle)
	}
}

func renderMarkdown(text string) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		markdown.View(text, nil)
	})
}

func renderCode(text, filePath, lang string) {
	buf := editor.NewBuffer(text)
	var l *editor.Language
	if filePath != "" {
		l = editor.LanguageFor(filePath)
	}
	if l == nil && lang != "" {
		l = editor.LanguageNamed(lang)
	}
	if l == nil {
		l = editor.LanguageForText("", text)
	}
	if l != nil {
		buf.SetLanguage(l)
	}
	st := &editor.State{
		Buffer:       buf,
		ReadOnly:     true,
		SoftWrap:     true,
		FitContent:   true,
		LineNumbers:  editor.LineNumbersOn,
		NoActiveLine: true,
	}
	editor.View(st).Style(s.Of(s.Width(s.Fill)))
}

// maxLogLines 是日志渲染读取的最大原始行数；maxLogEntries 是渲染的最大条目数。
// 超出部分可在「查看源码」中查看。
const (
	maxLogLines   = 4000
	maxLogEntries = 2000
)

func renderLog(text string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	moreLines := 0
	if len(lines) > maxLogLines {
		moreLines = len(lines) - maxLogLines
		lines = lines[:maxLogLines]
	}
	entries := domain.ParseLog(strings.Join(lines, "\n"))
	moreEntries := 0
	if len(entries) > maxLogEntries {
		moreEntries = len(entries) - maxLogEntries
		entries = entries[:maxLogEntries]
	}
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
		for _, entry := range entries {
			renderLogEntry(entry)
		}
		if moreEntries > 0 || moreLines > 0 {
			msg := "… 其余 "
			if moreEntries > 0 {
				msg += strconv.Itoa(moreEntries) + " 条日志"
			} else {
				msg += strconv.Itoa(moreLines) + " 行"
			}
			ui.Text(msg + "请在「查看源码」中查看").Style(statusText)
		}
	})
}

func renderLogEntry(entry domain.LogEntry) {
	if entry.Access != nil {
		renderAccessLog(entry)
		return
	}
	ui.Row().Style(logRowStyle).Children(func() {
		if entry.Level != "" {
			lv := logLevelColor(entry.Level)
			ui.Text(entry.Level).Style(s.Of(logLevelStyle, s.TextColor(lv), s.Background(lv.Alpha(0.16))))
		}
		if entry.Time != "" {
			ui.Text(entry.Time).Style(logTimeStyle)
		}
		ui.Spans(highlightLogMessage(entry.Message)).Style(logMsgStyle)
	})
	if len(entry.Fields) > 0 {
		ui.Spans(highlightFields(entry.Fields)).Style(s.Of(logFieldStyle, s.Padding(0, 0, 0, 56)))
	}
	for _, d := range entry.Detail {
		ui.Text(d).Style(logDetailStyle)
	}
}

func renderAccessLog(entry domain.LogEntry) {
	a := entry.Access
	ui.Row().Style(logRowStyle).Children(func() {
		lv := logLevelColor(entry.Level)
		if entry.Level != "" {
			ui.Text(entry.Level).Style(s.Of(logLevelStyle, s.TextColor(lv), s.Background(lv.Alpha(0.16))))
		}
		ui.Text(a.Status).Style(s.Of(logLevelStyle, s.TextColor(lv), s.Background(lv.Alpha(0.16))))
		ui.Spans(highlightLogMessage(a.Request)).Style(logMsgStyle)
		ui.Text(a.Remote).Style(logTimeStyle)
	})
	meta := ""
	if a.Time != "" {
		meta += a.Time
	}
	if a.Size != "" {
		meta += "  " + a.Size + "B"
	}
	if a.Referer != "" && a.Referer != "-" {
		meta += "  referer=" + a.Referer
	}
	if a.UserAgent != "" && a.UserAgent != "-" {
		meta += "  ua=" + a.UserAgent
	}
	if meta != "" {
		ui.Text(meta).Style(s.Of(logFieldStyle, s.Padding(0, 0, 0, 56)))
	}
}

func logLevelColor(level string) s.Color {
	switch level {
	case "FATAL", "ERROR":
		return cDanger
	case "WARN":
		return cWarning
	case "NOTICE", "INFO":
		return cAccent
	case "SUCCESS":
		return cSuccess
	case "DEBUG":
		return cDebug
	default:
		return cMuted
	}
}

func renderSubtitle(text string) {
	cues := domain.ParseSubtitles(text)
	if len(cues) == 0 {
		renderCode(text, "", "")
		return
	}
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(6))).Children(func() {
		for i, cue := range cues {
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.Padding(8, 10), s.Radius(6),
				s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine), s.Gap(4),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Text(strconv.Itoa(i + 1)).Style(metaText)
					ui.Text(cue.Start + " → " + cue.End).Style(s.Of(s.FontSize(11), s.TextColor(cMuted)))
				})
				ui.Text(cue.Text).Style(s.Of(s.FontSize(14), s.TextColor(cText)))
			})
		}
	})
}

func docFileName(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}
