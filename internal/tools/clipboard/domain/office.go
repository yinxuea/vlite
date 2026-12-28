package domain

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"sort"
	"strconv"
	"strings"
)

// DOCXToMarkdown 从 .docx 的 word/document.xml 提取段落、标题、列表和
// 粗体/斜体，转成 Markdown 供详情页渲染。只依赖标准库，不执行宏、不解析图片。
func DOCXToMarkdown(data []byte) (string, bool) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", false
	}
	var file *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			file = f
			break
		}
	}
	if file == nil {
		return "", false
	}
	rc, err := file.Open()
	if err != nil {
		return "", false
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var paras []string
	var cur, run strings.Builder
	heading, list := 0, false
	bold, italic, inText := false, false, false
	flushRun := func() {
		if run.Len() == 0 {
			return
		}
		text := run.String()
		run.Reset()
		if bold {
			text = "**" + text + "**"
		}
		if italic {
			text = "*" + text + "*"
		}
		cur.WriteString(text)
	}
	flushPara := func() {
		flushRun()
		text := strings.TrimSpace(cur.String())
		cur.Reset()
		if text == "" {
			return
		}
		switch {
		case heading > 0:
			text = strings.Repeat("#", heading) + " " + text
		case list:
			text = "- " + text
		}
		paras = append(paras, text)
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				cur.Reset()
				heading, list, bold, italic = 0, false, false, false
				run.Reset()
			case "pStyle":
				heading = headingLevel(attrValue(t, "val"))
			case "numPr":
				list = true
			case "r":
				bold, italic = false, false
				run.Reset()
			case "b":
				if !attrFalse(t) {
					bold = true
				}
			case "i":
				if !attrFalse(t) {
					italic = true
				}
			case "t":
				inText = true
			case "tab":
				run.WriteString(" ")
			case "br":
				run.WriteString("  \n")
			}
		case xml.CharData:
			if inText {
				run.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "r":
				flushRun()
			case "p":
				flushPara()
			}
		}
	}
	out := strings.TrimSpace(strings.Join(paras, "\n\n"))
	return out, out != ""
}

// XLSXToMarkdown 从 .xlsx 的第一个工作表提取单元格文本并转成 Markdown 表格。
// 只读取共享字符串与第一个 sheet，不计算公式、不渲染图表。
func XLSXToMarkdown(data []byte) (string, bool) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", false
	}
	var sharedFile, sheetFile *zip.File
	var sheets []*zip.File
	for _, f := range zr.File {
		switch {
		case f.Name == "xl/sharedStrings.xml":
			sharedFile = f
		case strings.HasPrefix(f.Name, "xl/worksheets/") && strings.HasSuffix(f.Name, ".xml"):
			sheets = append(sheets, f)
		}
	}
	if len(sheets) == 0 {
		return "", false
	}
	sort.Slice(sheets, func(i, j int) bool { return sheets[i].Name < sheets[j].Name })
	sheetFile = sheets[0]
	shared, _ := readSharedStrings(sharedFile)
	rows, ok := readSheet(sheetFile, shared)
	if !ok || len(rows) == 0 {
		return "", false
	}
	md := rowsToMarkdown(rows)
	return md, md != ""
}

// PPTXToMarkdown 从 .pptx 的幻灯片 XML 提取文本框段落，按页转成 Markdown。
func PPTXToMarkdown(data []byte) (string, bool) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", false
	}
	var slides []*zip.File
	for _, f := range zr.File {
		name := f.Name
		if strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml") {
			slides = append(slides, f)
		}
	}
	if len(slides) == 0 {
		return "", false
	}
	sort.Slice(slides, func(i, j int) bool { return slideNumber(slides[i].Name) < slideNumber(slides[j].Name) })
	var out []string
	for i, f := range slides {
		paras, ok := readSlide(f)
		if !ok {
			continue
		}
		var b strings.Builder
		b.WriteString("## 幻灯片 ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString("\n\n")
		b.WriteString(strings.Join(paras, "\n\n"))
		out = append(out, strings.TrimSpace(b.String()))
	}
	md := strings.Join(out, "\n\n")
	return md, md != ""
}

func readSharedStrings(f *zip.File) ([]string, error) {
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []string
	var cur strings.Builder
	inSI, inText := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inText = true
				}
			}
		case xml.CharData:
			if inSI && inText {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "si":
				inSI = false
				out = append(out, cur.String())
			}
		}
	}
	return out, nil
}

func readSheet(f *zip.File, shared []string) ([][]string, bool) {
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var rows [][]string
	var row []string
	var cell strings.Builder
	inCell, inValue, inInline := false, false, false
	cellType := ""
	cellCol := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = nil
			case "c":
				inCell = true
				cell.Reset()
				cellType = attrValue(t, "t")
				cellCol = cellColumn(attrValue(t, "r"))
				if cellCol < 0 {
					cellCol = len(row)
				}
			case "v":
				if inCell {
					inValue = true
				}
			case "is":
				if inCell {
					inInline = true
				}
			case "t":
				if inInline {
					inValue = true
				}
			}
		case xml.CharData:
			if inCell && inValue {
				cell.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				inValue = false
			case "is":
				inInline = false
			case "c":
				inCell = false
				value := cell.String()
				if cellType == "s" && !inInline {
					if idx, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && idx >= 0 && idx < len(shared) {
						value = shared[idx]
					}
				}
				for len(row) <= cellCol {
					row = append(row, "")
				}
				row[cellCol] = value
			case "row":
				if len(row) > 0 {
					rows = append(rows, row)
				}
				row = nil
			}
		}
	}
	return rows, true
}

func readSlide(f *zip.File) ([]string, bool) {
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var paras []string
	var cur strings.Builder
	inText := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				cur.Reset()
			case "t":
				inText = true
			case "br":
				cur.WriteString("  \n")
			}
		case xml.CharData:
			if inText {
				cur.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if text := strings.TrimSpace(cur.String()); text != "" {
					paras = append(paras, text)
				}
				cur.Reset()
			}
		}
	}
	return paras, true
}

func attrValue(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func attrFalse(se xml.StartElement) bool {
	v := strings.ToLower(strings.TrimSpace(attrValue(se, "val")))
	return v == "0" || v == "false" || v == "off"
}

func headingLevel(style string) int {
	low := strings.ToLower(style)
	if low == "title" {
		return 1
	}
	if low == "subtitle" {
		return 2
	}
	if !strings.Contains(low, "heading") && !strings.Contains(low, "标题") {
		return 0
	}
	for i := 1; i <= 6; i++ {
		if strings.Contains(low, strconv.Itoa(i)) {
			return i
		}
	}
	return 0
}

func cellColumn(ref string) int {
	col := 0
	found := false
	for _, r := range strings.ToUpper(ref) {
		if r < 'A' || r > 'Z' {
			break
		}
		col = col*26 + int(r-'A'+1)
		found = true
	}
	if !found {
		return -1
	}
	return col - 1
}

func slideNumber(name string) int {
	base := name[strings.LastIndex(name, "/")+1:]
	base = strings.TrimPrefix(base, "slide")
	base = strings.TrimSuffix(base, ".xml")
	n, _ := strconv.Atoi(base)
	return n
}
