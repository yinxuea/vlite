package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestFingerprintAndClassify(t *testing.T) {
	if got := Fingerprint(KindText, "hello", nil, nil); got != Fingerprint(KindText, "hello", nil, nil) {
		t.Fatal("fingerprint not stable")
	}
	if Fingerprint(KindText, "a", nil, nil) == Fingerprint(KindText, "b", nil, nil) {
		t.Fatal("different text must differ")
	}
	if Fingerprint(KindImage, "", nil, []byte("png1")) == Fingerprint(KindImage, "", nil, []byte("png2")) {
		t.Fatal("different images must differ")
	}
	if got := ClassifyText("https://example.com/a?x=1"); got != KindLink {
		t.Errorf("link classify = %s, want link", got)
	}
	if got := ClassifyText("https://example.com/ 带空格"); got != KindText {
		t.Errorf("text with space classify = %s, want text", got)
	}
	if got := KindLabel(KindFiles); got != "文件" {
		t.Errorf("label = %s", got)
	}
}

func TestHistoryAddDedupeAndPin(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	h := &History{}
	e1 := &Entry{Kind: KindText, Text: "one", At: base}
	if !h.Add(e1, 3) {
		t.Fatal("first add should be new")
	}
	e2 := &Entry{Kind: KindText, Text: "two", At: base.Add(time.Minute)}
	h.Add(e2, 3)
	// 相同内容再次复制：不产生新条目，时间刷新并置顶。
	e1Again := &Entry{Kind: KindText, Text: "one", At: base.Add(2 * time.Minute)}
	if h.Add(e1Again, 3) {
		t.Fatal("duplicate should not add")
	}
	if len(h.Entries) != 2 || h.Entries[0].Text != "one" {
		t.Fatalf("order = %v", h.Entries)
	}
	if on, ok := h.TogglePin(h.Entries[1].ID); !ok || !on {
		t.Fatal("pin failed")
	}
	// 固定项排到最前，且容量裁剪时不被淘汰。
	if h.Entries[0].Text != "two" {
		t.Fatalf("pinned should come first: %v", h.Entries)
	}
	h.Add(&Entry{Kind: KindText, Text: "three", At: base.Add(3 * time.Minute)}, 3)
	h.Add(&Entry{Kind: KindText, Text: "four", At: base.Add(4 * time.Minute)}, 3)
	if len(h.Entries) != 3 {
		t.Fatalf("len = %d, want 3", len(h.Entries))
	}
	if h.ByID(e2.ID) == nil {
		t.Fatal("pinned entry was evicted")
	}
	if h.ByID(e1.ID) != nil {
		t.Fatal("oldest unpinned should be evicted")
	}
}

func TestHistoryFilterRemoveAndClear(t *testing.T) {
	h := &History{}
	now := time.Now()
	h.Add(&Entry{Kind: KindText, Text: "hello world", At: now}, 10)
	h.Add(&Entry{Kind: KindLink, Text: "https://example.com/hello", At: now.Add(time.Second)}, 10)
	h.Add(&Entry{Kind: KindFiles, Files: []string{`D:\docs\report.txt`}, At: now.Add(2 * time.Second)}, 10)
	h.Add(&Entry{Kind: KindImage, ImageFile: "a.png", ImageW: 640, ImageH: 480, At: now.Add(3 * time.Second)}, 10)

	if got := len(h.Filter("", "")); got != 4 {
		t.Errorf("all = %d, want 4", got)
	}
	if got := h.Filter("hello", ""); len(got) != 2 {
		t.Errorf("query hello = %d, want 2", len(got))
	}
	if got := h.Filter("", KindFiles); len(got) != 1 || got[0].Preview(80) != "report.txt" {
		t.Errorf("files filter = %v", got)
	}
	if got := h.Filter("report", KindLink); len(got) != 0 {
		t.Errorf("cross-kind filter = %v", got)
	}
	if got := h.Filter("", KindImage)[0].Preview(80); got != "图片 640×480" {
		t.Errorf("image preview = %q", got)
	}
	if got := h.Filter("", KindText)[0].Preview(6); !strings.HasSuffix(got, "…") {
		t.Errorf("long preview should truncate: %q", got)
	}
	id := h.Filter("", KindText)[0].ID
	if removed := h.Remove(id); removed == nil || h.ByID(id) != nil {
		t.Fatal("remove failed")
	}
	imgs := h.Clear()
	if len(h.Entries) != 0 || len(imgs) != 1 || imgs[0] != "a.png" {
		t.Fatalf("clear = %v, imgs = %v", h.Entries, imgs)
	}
}

func TestDecodePrefsAndFormatBytes(t *testing.T) {
	p := DecodePrefs(json.RawMessage(`{}`))
	if !p.AutoCapture || !p.CaptureImages || p.MaxItems != MaxItemsDefault {
		t.Fatalf("defaults wrong: %+v", p)
	}
	p = DecodePrefs(json.RawMessage(`{"auto_capture":false,"max_items":9999,"max_text_chars":10}`))
	if p.AutoCapture || p.MaxItems != MaxItemsMax || p.MaxTextChars != MaxTextCharsMin {
		t.Fatalf("normalize wrong: %+v", p)
	}
	if got := FormatBytes(512); got != "512 B" {
		t.Errorf("512 = %s", got)
	}
	if got := FormatBytes(1536); got != "1.5 KB" {
		t.Errorf("1536 = %s", got)
	}
}

func TestKeyMapOverrides(t *testing.T) {
	km := NewKeyMap(map[string]string{"clipboard.pin": "ctrl+p"})
	if got := km.KeysWith("pin"); got != "ctrl+p" {
		t.Errorf("override = %q", got)
	}
	if got := km.KeysWith("copy-selected"); got != "ctrl+c|enter" {
		t.Errorf("default = %q", got)
	}
	if parts := SplitKeys("ctrl+c|enter"); len(parts) != 2 || parts[0] != "ctrl+c" || parts[1] != "enter" {
		t.Errorf("split = %v", parts)
	}
}

func TestHistoryEditContent(t *testing.T) {
	now := time.Now()
	h := &History{}
	h.Add(&Entry{Kind: KindText, Text: "hello", At: now}, 10)
	e := h.Entries[0]
	if !e.Editable() || e.EditableText() != "hello" {
		t.Fatalf("text entry should be editable: %+v", e)
	}
	oldFP := e.Fingerprint
	changed, ok := h.EditContent(e.ID, "https://example.com/edited")
	if !changed || !ok {
		t.Fatal("edit should change link")
	}
	if e.Kind != KindLink || e.Text != "https://example.com/edited" || e.Fingerprint == oldFP {
		t.Fatalf("edited entry = %+v", e)
	}
	if changed, ok := h.EditContent(e.ID, "   "); changed || ok {
		t.Fatal("empty edit should be rejected")
	}
	if e.Text != "https://example.com/edited" {
		t.Fatal("rejected edit must not change content")
	}
	if changed, ok := h.EditContent(e.ID, "https://example.com/edited"); changed || !ok {
		t.Fatal("same content edit should be a no-op")
	}
	// 编辑成已有条目的内容：合并并保留固定状态与使用次数。
	h.Add(&Entry{Kind: KindText, Text: "other", At: now.Add(time.Second), Pinned: true, UseCount: 2}, 10)
	other := h.ByID(e.ID)
	_ = other
	// 找到 "other" 的 ID 再把它编辑成链接内容，验证合并后只剩一条。
	var otherID string
	for _, item := range h.Entries {
		if item.Text == "other" {
			otherID = item.ID
		}
	}
	changed, ok = h.EditContent(otherID, "https://example.com/edited")
	if !changed || !ok {
		t.Fatal("edit to duplicate should succeed")
	}
	count := 0
	for _, item := range h.Entries {
		if item.Kind == KindLink && item.Text == "https://example.com/edited" {
			count++
			if !item.Pinned || item.UseCount != 2 {
				t.Errorf("merged entry should keep pin/use count: %+v", item)
			}
		}
	}
	if count != 1 || len(h.Entries) != 1 {
		t.Fatalf("duplicate should merge into one entry: %+v", h.Entries)
	}
}

func TestHistoryEditFilesAndImage(t *testing.T) {
	now := time.Now()
	h := &History{}
	h.Add(&Entry{Kind: KindFiles, Files: []string{`D:\a.txt`}, Text: `D:\a.txt`, At: now}, 10)
	e := h.Entries[0]
	changed, ok := h.EditContent(e.ID, "D:\\a.txt\nD:\\b.txt\n\n")
	if !changed || !ok {
		t.Fatal("files edit failed")
	}
	if len(e.Files) != 2 || e.Files[1] != `D:\b.txt` || e.Text != "D:\\a.txt\nD:\\b.txt" {
		t.Fatalf("edited files = %+v", e)
	}
	img := &Entry{Kind: KindImage, ImageFile: "a.png", Text: "图片", At: now}
	h.Add(img, 10)
	if img.Editable() {
		t.Fatal("image entry should not be editable")
	}
	if changed, ok := h.EditContent(img.ID, "changed"); changed || ok {
		t.Fatal("image edit should be rejected")
	}
}
