package video

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	viewerdomain "github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 守卫：视频扩展名唯一权威 domain.VideoExtensions 必须与 mygo.json 的
// fileAssociations 完全一致，避免拖放/右键过滤器与打包文件关联漂移。
func TestVideoExtensionsMatchMygoAssociations(t *testing.T) {
	path := filepath.Join("..", "..", "..", "mygo.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg struct {
		FileAssociations []struct {
			Ext  []string `json:"ext"`
			Name string   `json:"name"`
			Role string   `json:"role"`
		} `json:"fileAssociations"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	declared := map[string]bool{}
	for _, assoc := range cfg.FileAssociations {
		if assoc.Role != "Viewer" {
			t.Errorf("fileAssociations 项 %q 的 role = %q，want Viewer", assoc.Name, assoc.Role)
		}
		for _, raw := range assoc.Ext {
			ext := strings.ToLower(strings.TrimPrefix(raw, "."))
			if ext == "" || ext != raw {
				t.Errorf("fileAssociations 扩展名应为小写无点形式，实际 %q", raw)
			}
			if declared[ext] {
				t.Errorf("fileAssociations 重复声明 %q", ext)
			}
			declared[ext] = true
		}
	}

	videoExts := map[string]bool{}
	for _, raw := range domain.VideoExtensions {
		ext := strings.ToLower(strings.TrimPrefix(raw, "."))
		if videoExts[ext] {
			t.Errorf("domain.VideoExtensions 重复 %q", raw)
		}
		videoExts[ext] = true
		if !declared[ext] {
			t.Errorf("domain.VideoExtensions 的 %q 未在 mygo.json 声明", raw)
		}
	}

	imageExts := map[string]bool{}
	for _, raw := range viewerdomain.ImageExts {
		imageExts[strings.ToLower(strings.TrimPrefix(raw, "."))] = true
	}
	for ext := range declared {
		if imageExts[ext] || videoExts[ext] {
			continue
		}
		t.Errorf("mygo.json 声明了未归属图片/视频工具的扩展名 %q", ext)
	}

	// descriptor 必须直接派生自同一份列表，保证注册表与 mygo.json 同源。
	desc := Descriptor()
	if len(desc.Extensions) != len(domain.VideoExtensions) {
		t.Fatalf("descriptor 扩展名 %v != domain.VideoExtensions %v", desc.Extensions, domain.VideoExtensions)
	}
	for i, ext := range domain.VideoExtensions {
		if desc.Extensions[i] != ext {
			t.Errorf("descriptor.Extensions[%d] = %q, want %q", i, desc.Extensions[i], ext)
		}
	}
}
