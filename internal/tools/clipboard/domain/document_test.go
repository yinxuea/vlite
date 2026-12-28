package domain

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestDetectDocument(t *testing.T) {
	cases := []struct {
		name string
		text string
		want DocKind
	}{
		{"markdown", "# 标题\n\n- 列表项\n\n**粗体**", DocMarkdown},
		{"html", "<div><p>hello</p></div>", DocHTML},
		{"rtf", `{\rtf1\ansi hello}`, DocRTF},
		{"json", `{"name":"VLite","n":1}`, DocJSON},
		{"csv", "name,age\nAlice,30\nBob,25", DocCSV},
		{"code", "package main\n\nfunc main() {\n}\n", DocCode},
		{"plain", "hello world", DocPlain},
	}
	for _, tc := range cases {
		if got := DetectDocument(tc.text); got != tc.want {
			t.Errorf("%s: DetectDocument = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDocumentKindForFile(t *testing.T) {
	cases := map[string]DocKind{
		"README.md":      DocMarkdown,
		"page.html":      DocHTML,
		"note.rtf":       DocRTF,
		"data.json":      DocJSON,
		"table.csv":      DocCSV,
		"main.go":        DocCode,
		"notes.txt":      DocPlain,
		"Dockerfile":     DocCode,
		"unknown.binary": DocPlain,
	}
	for path, want := range cases {
		got, known := DocumentKindForFile(path)
		if got != want {
			t.Errorf("%s: kind = %q, want %q", path, got, want)
		}
		if path == "unknown.binary" && known {
			t.Errorf("%s: unknown extension should not be known", path)
		}
	}
}

func TestCSVToMarkdownAndPrettyJSON(t *testing.T) {
	md, ok := CSVToMarkdown("name,age\nAlice,30\nBob,25\n")
	if !ok {
		t.Fatal("CSV should convert")
	}
	for _, want := range []string{"| name | age |", "| --- | --- |", "| Alice | 30 |", "| Bob | 25 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("CSV markdown missing %q:\n%s", want, md)
		}
	}
	tsv, ok := CSVToMarkdown("a\tb\n1\t2\n")
	if !ok || !strings.Contains(tsv, "| a | b |") {
		t.Errorf("TSV convert = %q, ok=%v", tsv, ok)
	}
	pretty, ok := PrettyJSON(`{"a":1,"b":[2,3]}`)
	if !ok || !strings.Contains(pretty, "\n  \"a\": 1") {
		t.Errorf("PrettyJSON = %q, ok=%v", pretty, ok)
	}
	if _, ok := PrettyJSON("not json"); ok {
		t.Error("invalid JSON should not format")
	}
}

func zipFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOfficeToMarkdown(t *testing.T) {
	docx := zipFixture(t, map[string]string{
		"word/document.xml": `<?xml version="1.0"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>标题</w:t></w:r></w:p>
<w:p><w:r><w:rPr><w:b/></w:rPr><w:t>粗体</w:t></w:r><w:r><w:t> 正文</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr/></w:pPr><w:r><w:t>项目</w:t></w:r></w:p>
</w:body></w:document>`,
	})
	md, ok := DOCXToMarkdown(docx)
	if !ok {
		t.Fatal("docx should convert")
	}
	for _, want := range []string{"# 标题", "**粗体** 正文", "- 项目"} {
		if !strings.Contains(md, want) {
			t.Errorf("docx markdown missing %q:\n%s", want, md)
		}
	}

	xlsx := zipFixture(t, map[string]string{
		"xl/sharedStrings.xml": `<sst><si><t>姓名</t></si><si><t>年龄</t></si><si><t>小明</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>18</v></c></row>
</sheetData></worksheet>`,
	})
	md, ok = XLSXToMarkdown(xlsx)
	if !ok {
		t.Fatal("xlsx should convert")
	}
	for _, want := range []string{"| 姓名 | 年龄 |", "| 小明 | 18 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("xlsx markdown missing %q:\n%s", want, md)
		}
	}

	pptx := zipFixture(t, map[string]string{
		"ppt/slides/slide1.xml": `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody>
<a:p><a:r><a:t>第一页标题</a:t></a:r></a:p>
<a:p><a:r><a:t>要点一</a:t></a:r></a:p>
</p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
	})
	md, ok = PPTXToMarkdown(pptx)
	if !ok {
		t.Fatal("pptx should convert")
	}
	for _, want := range []string{"## 幻灯片 1", "第一页标题", "要点一"} {
		if !strings.Contains(md, want) {
			t.Errorf("pptx markdown missing %q:\n%s", want, md)
		}
	}
}
