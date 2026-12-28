// 视频工具切片：向宿主登记自己的元数据（已启用）。
package video

import (
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// Descriptor 返回视频播放器的工具元数据。扩展名与 domain.VideoExtensions 同源，
// 快捷键由 domain.Shortcuts 唯一权威转换，避免宿主/注册表/mygo.json 各写一份漂移。
func Descriptor() tools.Tool {
	return tools.Tool{
		ID: "video", Name: "视频播放器", ProgID: "VLite.Video",
		Aliases:    []string{"--play", "play", "video"},
		Extensions: append([]string(nil), domain.VideoExtensions...),
		Enabled:    true,
		Summary:    "",
		Shortcuts:  videoShortcuts(),
		Settings:   Settings,
	}
}

// videoShortcuts 把 domain.Shortcuts 转成底座可读的自描述表。
func videoShortcuts() []tools.ShortcutDef {
	out := make([]tools.ShortcutDef, 0, len(domain.Shortcuts))
	for _, d := range domain.Shortcuts {
		out = append(out, tools.ShortcutDef{Action: d.Action, Keys: d.Keys, Label: d.Label})
	}
	return out
}
