package domain

// ShortcutDef 是剪贴板工具自描述的快捷键。
type ShortcutDef struct {
	Action string
	Keys   string
	Label  string
}

// SHORTCUTS 是快捷键的唯一权威表；工具页与窗口注册都读它。
var SHORTCUTS = []ShortcutDef{
	{Action: "copy-selected", Keys: "ctrl+c|enter", Label: "复制选中项到剪贴板"},
	{Action: "edit", Keys: "f2", Label: "编辑选中项内容"},
	{Action: "pin", Keys: "p", Label: "固定 / 取消固定选中项"},
	{Action: "delete", Keys: "delete", Label: "删除选中项"},
	{Action: "clear", Keys: "ctrl+shift+c", Label: "清空历史"},
	{Action: "search", Keys: "ctrl+f", Label: "聚焦搜索"},
	{Action: "capture", Keys: "f5", Label: "立即读取剪贴板"},
	{Action: "pause", Keys: "ctrl+shift+p", Label: "暂停 / 恢复自动捕获"},
	{Action: "select-up", Keys: "up", Label: "选择上一条"},
	{Action: "select-down", Keys: "down", Label: "选择下一条"},
	{Action: "select-first", Keys: "home", Label: "选择第一条"},
	{Action: "select-last", Keys: "end", Label: "选择最后一条"},
	{Action: "page-up", Keys: "pageup", Label: "向上翻页"},
	{Action: "page-down", Keys: "pagedown", Label: "向下翻页"},
	{Action: "prev-page", Keys: "alt+left", Label: "上一页"},
	{Action: "next-page", Keys: "alt+right", Label: "下一页"},
	{Action: "first-page", Keys: "alt+home", Label: "第一页"},
	{Action: "last-page", Keys: "alt+end", Label: "最后一页"},
	{Action: "select-all", Keys: "ctrl+a", Label: "全选当前列表"},
	{Action: "open-item", Keys: "ctrl+o", Label: "打开链接或定位文件"},
	{Action: "toggle-top", Keys: "ctrl+t", Label: "窗口置顶开关"},
	{Action: "quick-pick", Keys: "ctrl+shift+v", Label: "打开快选小窗"},
	{Action: "undo", Keys: "ctrl+z", Label: "撤销删除 / 清空"},
	{Action: "escape", Keys: "escape", Label: "清空搜索 / 取消选中"},
	{Action: "close", Keys: "ctrl+w", Label: "关闭窗口"},
}

// KeyMap 把用户覆盖的 chord 叠加到默认快捷键表上。
type KeyMap struct {
	overrides map[string]string
}

// NewKeyMap 构造快捷键映射。
func NewKeyMap(overrides map[string]string) KeyMap {
	cp := make(map[string]string, len(overrides))
	for k, v := range overrides {
		cp[k] = v
	}
	return KeyMap{overrides: cp}
}

// KeysWith 返回某动作当前生效的等价键串。
func (k KeyMap) KeysWith(action string) string {
	if v, ok := k.overrides["clipboard."+action]; ok && v != "" {
		return v
	}
	for _, d := range SHORTCUTS {
		if d.Action == action {
			return d.Keys
		}
	}
	return ""
}

// SplitKeys 拆分等价键串。
func SplitKeys(keys string) []string {
	out := []string{}
	start := 0
	for i := 0; i < len(keys); i++ {
		if keys[i] == '|' {
			if s := trimSpace(keys[start:i]); s != "" {
				out = append(out, s)
			}
			start = i + 1
		}
	}
	if s := trimSpace(keys[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}
