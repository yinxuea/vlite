package tools

import (
	"reflect"
	"testing"
)

// 注册表是工具元数据单一权威：加新工具只登记一条 Tool，路由/底座/关联都随之更新。
func TestRegistrySingleSource(t *testing.T) {
	reg := BuiltinRegistry()

	all := reg.All()
	if len(all) != 2 || all[0].ID != "images" || all[1].ID != "video" {
		t.Fatalf("all = %+v", all)
	}
	enabled := reg.Enabled()
	if len(enabled) != 1 || enabled[0].ID != "images" {
		t.Fatalf("enabled = %+v", enabled)
	}

	// 禁用工具的扩展名不参与推断：.mp4 不能挂到没实现的能力上。
	if _, ok := reg.ByExtension("C:\\v\\movie.mp4"); ok {
		t.Error("disabled video tool should not claim .mp4")
	}
	if !reg.CanOpen("C:\\p\\a.TIF") {
		t.Error("images tool should claim uppercase .TIF")
	}

	// 带点与不带点两种视图，供 SetOpenFileExtensions 与底座显示分别使用。
	dotless := reg.ClaimableExtensions()
	withDot := reg.OpenFileExtensions()
	if len(dotless) != len(withDot) {
		t.Fatal("extension views out of sync")
	}
	for i, e := range dotless {
		if withDot[i] != "."+e {
			t.Errorf("ext[%d] = %q, want %q", i, withDot[i], "."+e)
		}
	}
}

// ParseOpenArgsWith 接受外部注入的注册表：加一个假工具即可被 CLI 路由命中，
// 证明路由不再依赖 host 包内的硬编码工具表。
func TestParseOpenArgsWithInjectedTool(t *testing.T) {
	reg := NewRegistry(Tool{
		ID: "pdf", Name: "PDF 阅读器", ProgID: "VLite.Pdf",
		Aliases:    []string{"--read", "pdf"},
		Extensions: []string{".pdf"}, Enabled: true,
	})
	r := ParseOpenArgsWith(reg, []string{"VLite.Pdf", "doc.pdf"})
	if r.Tool != "pdf" || r.Path != "doc.pdf" || r.Disabled {
		t.Errorf("progid route = %+v", r)
	}
	r = ParseOpenArgsWith(reg, []string{"doc.pdf"})
	if r.Tool != "pdf" {
		t.Errorf("extension route = %+v", r)
	}
	if _, ok := reg.ByExtension("doc.pdf"); !ok {
		t.Error("injected tool should claim .pdf")
	}
	if !reflect.DeepEqual(reg.ClaimableExtensions(), []string{"pdf"}) {
		t.Errorf("claimable = %v", reg.ClaimableExtensions())
	}
}
