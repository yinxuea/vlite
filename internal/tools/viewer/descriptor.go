// Package viewer 的工具描述：图片查看器向宿主登记自己的元数据。
// 宿主注册表是单一权威，viewer 只提供自己那一条；底座不认识 viewer。
package viewer

import (
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// Descriptor 返回图片查看器的工具元数据。扩展名与 domain.ImageExts 同源，
// 避免底座/路由/mygo.json 各写一份发生漂移；设置项也由切片自描述，
// 底座工具页的「设置」页签直接读 Settings。
func Descriptor() tools.Tool {
	return tools.Tool{
		ID: "images", Name: "图片查看器", ProgID: "VLite.Image",
		Aliases:    []string{"--view", "view", "images"},
		Extensions: append([]string(nil), domain.ImageExts...),
		Enabled:    true,
		Summary:    "", // 不显示功能列表式副标题
		Shortcuts:  viewerShortcuts(),
		Settings:   Settings,
	}
}

// viewerShortcuts 把 domain.SHORTCUTS（唯一权威）转成底座可读的自描述表。
func viewerShortcuts() []tools.ShortcutDef {
	out := make([]tools.ShortcutDef, 0, len(domain.SHORTCUTS))
	for _, d := range domain.SHORTCUTS {
		out = append(out, tools.ShortcutDef{Action: d.Action, Keys: d.Keys, Label: d.Label})
	}
	return out
}
