package clipboardui

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

func TestClipboardEditFlow(t *testing.T) {
	c, b := newTestController(t)
	saved := 0
	c.SaveFn = func(store.Payload) { saved++ }
	b.item = ClipboardItem{Text: "hello"}
	c.Capture()
	e := c.Selected()
	if e == nil {
		t.Fatal("capture should select entry")
	}
	c.StartEdit()
	if c.EditingID.Peek() != e.ID || c.EditText.Peek() != "hello" {
		t.Fatalf("edit state = id %q text %q", c.EditingID.Peek(), c.EditText.Peek())
	}
	c.EditText.Set("# 新标题\n\n内容")
	c.SaveEdit()
	if c.EditingID.Peek() != "" || c.EditFocused {
		t.Fatal("save should leave edit mode")
	}
	if e.Text != "# 新标题\n\n内容" || e.Kind != domain.KindText || saved == 0 {
		t.Fatalf("saved entry = %+v saved=%d", e, saved)
	}
	// 文本改成链接：类型随内容重分类。
	c.StartEdit()
	c.EditText.Set("https://example.com/edited")
	c.SaveEdit()
	if e.Kind != domain.KindLink {
		t.Fatalf("edited kind = %q, want link", e.Kind)
	}
	// 取消编辑不改原内容。
	c.StartEdit()
	c.EditText.Set("discard me")
	c.CancelEdit()
	if e.Text != "https://example.com/edited" || c.EditingID.Peek() != "" {
		t.Fatalf("cancel changed content: %+v", e)
	}
	// 空内容拒绝保存，留在编辑态。
	c.StartEdit()
	c.EditText.Set("   ")
	c.SaveEdit()
	if c.EditingID.Peek() == "" {
		t.Fatal("empty edit should keep editing state")
	}
	c.CancelEdit()
}

func TestClipboardEditRejectsImageAndEditsFiles(t *testing.T) {
	c, b := newTestController(t)
	b.item = ClipboardItem{PNG: testPNG(t)}
	c.Capture()
	c.StartEdit()
	if c.EditingID.Peek() != "" {
		t.Fatal("image entry should not enter edit mode")
	}

	c.Payload.History.Add(&domain.Entry{
		Kind: domain.KindFiles, Files: []string{`D:\a.txt`}, Text: `D:\a.txt`, At: time.Now(),
	}, 100)
	e := c.Visible()[0]
	c.Select(e.ID)
	c.StartEdit()
	if c.EditText.Peek() != `D:\a.txt` {
		t.Fatalf("files edit text = %q", c.EditText.Peek())
	}
	c.EditText.Set("D:\\a.txt\nD:\\b.txt\n")
	c.SaveEdit()
	if len(e.Files) != 2 || e.Files[1] != `D:\b.txt` {
		t.Fatalf("edited files = %+v", e)
	}
}

func TestClipboardEditShortcutAndView(t *testing.T) {
	c, b := newTestController(t)
	b.item = ClipboardItem{Text: "shortcut"}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	tt.Key(0, ui.KeyF2)
	if c.EditingID.Peek() == "" {
		t.Fatalf("F2 should start editing; texts=%v", tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("编辑内容") || !tt.HasText("Ctrl+Enter 保存 · Esc 取消") {
		t.Fatalf("edit view missing hint: %v", tt.Texts())
	}
}

func TestDocumentPreviewRendering(t *testing.T) {
	c, b := newTestController(t)
	b.item = ClipboardItem{Text: "# 标题\n\n**粗体** 文本\n\n- 第一项\n"}
	c.Capture()
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"Markdown", "查看源码", "标题", "粗体", "第一项"} {
		if !strings.Contains(joined, want) {
			t.Errorf("markdown preview missing %q: %v", want, tt.Texts())
		}
	}
	c.ToggleSource()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "# 标题") || !strings.Contains(joined, "渲染预览") {
		t.Errorf("source mode missing raw markdown: %v", tt.Texts())
	}
}

func TestDocumentPreviewHTMLJSONCSVCode(t *testing.T) {
	c, b := newTestController(t)
	tt := ui.NewTester(c.View(), 960, 640)

	b.item = ClipboardItem{Text: "加粗 文本", HTML: "<p><b>加粗</b> 文本</p>"}
	c.Capture()
	tt.Frame()
	if e := c.Selected(); e == nil || e.HTML == "" {
		t.Fatalf("HTML should be stored on entry: %+v", e)
	}
	joined := strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "HTML") || !strings.Contains(joined, "加粗") {
		t.Errorf("HTML preview missing: %v", tt.Texts())
	}

	b.item = ClipboardItem{Text: `{"name":"VLite","n":1}`}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "JSON") || !strings.Contains(joined, "VLite") {
		t.Errorf("JSON preview missing: %v", tt.Texts())
	}

	b.item = ClipboardItem{Text: `{\rtf1\ansi\deff0 Hello \b bold\b0 !}`}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "RTF") || !strings.Contains(joined, "Hello") {
		t.Errorf("RTF preview missing: %v", tt.Texts())
	}

	b.item = ClipboardItem{Text: "name,age\nAlice,30\nBob,25"}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "CSV") || !strings.Contains(joined, "Alice") {
		t.Errorf("CSV preview missing: %v", tt.Texts())
	}

	b.item = ClipboardItem{Text: "package main\n\nfunc main() {}\n"}
	c.Capture()
	tt.Frame()
	joined = strings.Join(tt.Texts(), "|")
	if !strings.Contains(joined, "代码") || !strings.Contains(joined, "package main") {
		t.Errorf("code preview missing: %v", tt.Texts())
	}
}

func TestDocumentPreviewFile(t *testing.T) {
	c, _ := newTestController(t)
	path := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(path, []byte("# 文件标题\n\n正文"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Payload.History.Add(&domain.Entry{
		Kind: domain.KindFiles, Files: []string{path}, Text: path, At: time.Now(),
	}, 100)
	e := c.Visible()[0]
	c.Select(e.ID)
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"预览：note.md", "Markdown", "文件标题"} {
		if !strings.Contains(joined, want) {
			t.Errorf("file preview missing %q: %v", want, tt.Texts())
		}
	}
}

func TestDocumentPreviewOfficeFile(t *testing.T) {
	c, _ := newTestController(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Word 正文</w:t></w:r></w:p></w:body></w:document>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.docx")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Payload.History.Add(&domain.Entry{
		Kind: domain.KindFiles, Files: []string{path}, Text: path, At: time.Now(),
	}, 100)
	c.Select(c.Visible()[0].ID)
	tt := ui.NewTester(c.View(), 960, 640)
	tt.Frame()
	joined := strings.Join(tt.Texts(), "|")
	for _, want := range []string{"预览：report.docx", "Word 文档", "Word 正文"} {
		if !strings.Contains(joined, want) {
			t.Errorf("office file preview missing %q: %v", want, tt.Texts())
		}
	}
}
