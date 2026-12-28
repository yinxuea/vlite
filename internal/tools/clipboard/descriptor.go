// 剪贴板工具切片：向宿主登记自己的元数据（已启用，不接管文件扩展名）。
package clipboard

import (
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// Descriptor 返回剪贴板工具的工具元数据。
// 剪贴板是系统级能力，不关联文件类型：Extensions 与 ProgID 均为空，
// 入口在底座工具页与 CLI 别名（clipboard / clip）。
func Descriptor() tools.Tool {
	return tools.Tool{
		ID:        "clipboard",
		Name:      "剪贴板",
		Aliases:   []string{"--clipboard", "clipboard", "clip"},
		Enabled:   true,
		Summary:   "",
		Shortcuts: clipboardShortcuts(),
		Settings:  Settings,
	}
}

func clipboardShortcuts() []tools.ShortcutDef {
	out := make([]tools.ShortcutDef, 0, len(domain.SHORTCUTS))
	for _, d := range domain.SHORTCUTS {
		out = append(out, tools.ShortcutDef{Action: d.Action, Keys: d.Keys, Label: d.Label})
	}
	return out
}
