// Package viewer 的菜单分列纯逻辑：按窗口宽度决定列数、按最高列估算高度、
// 菜单落点（越界翻转并夹进 8px 边距）。对应 Rust viewer/menu.rs 的
// menu_columns / menu_width / menu_height / split_columns / place。
package domain

const (
	MenuTwoColMinW = 360.0 // 窗口 ≥ 360 用两列（与 Rust TWO_COL_MIN_W 对齐）
	MenuColWMin    = 164.0
	MenuColWMax    = 240.0
	MenuColGap     = 8.0
	MenuMargin     = 8.0
	MenuPad        = 4.0
	MenuItemH      = 26.0
	MenuSepH       = 9.0
)

// MenuColumns 按窗口宽度决定列数：≥520 两列，否则一列。
func MenuColumns(windowW float64) int {
	if windowW >= MenuTwoColMinW {
		return 2
	}
	return 1
}

// MenuColumnWidth 单列宽度：两列平分可用宽度，夹在 [168,240]。
func MenuColumnWidth(windowW float64, columns int) float64 {
	usable := windowW - 2*MenuMargin - 2*MenuPad - MenuColGap*float64(columns-1)
	w := usable / float64(columns)
	if w < MenuColWMin {
		w = MenuColWMin
	}
	if w > MenuColWMax {
		w = MenuColWMax
	}
	return w
}

// MenuWidth 菜单总宽度：列宽 × 列数 + 间距 + 内边距。
func MenuWidth(windowW float64) float64 {
	cols := MenuColumns(windowW)
	return MenuColumnWidth(windowW, cols)*float64(cols) + MenuColGap*float64(cols-1) + 2*MenuPad
}

// StripDuplicateSeparators 去掉列首/列尾与连续的分隔线。
func StripDuplicateSeparators(items []MenuItem) []MenuItem {
	out := make([]MenuItem, 0, len(items))
	for _, it := range items {
		if it.Sep {
			if len(out) == 0 || out[len(out)-1].Sep {
				continue
			}
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Sep {
		out = out[:len(out)-1]
	}
	return out
}

// SplitMenuColumns 把条目按顺序切成 columns 列（每列条数尽量相等），并清掉边界分隔线。
// 结果按最高列估高时由 MenuHeight 处理。
func SplitMenuColumns(items []MenuItem, columns int) [][]MenuItem {
	items = StripDuplicateSeparators(items)
	if columns <= 1 {
		return [][]MenuItem{items}
	}
	per := (len(items) + columns - 1) / columns
	if per < 1 {
		per = 1
	}
	var cols [][]MenuItem
	for start := 0; start < len(items); start += per {
		end := start + per
		if end > len(items) {
			end = len(items)
		}
		cols = append(cols, StripDuplicateSeparators(items[start:end]))
	}
	for len(cols) < columns {
		cols = append(cols, nil)
	}
	return cols
}

// MenuColumnHeight 一列的高度：普通条目 28，分隔线 9，说明行 28。
func MenuColumnHeight(items []MenuItem) float64 {
	total := 0.0
	for _, it := range items {
		switch {
		case it.Sep:
			total += MenuSepH
		case it.Label != "" && it.Action == "" && !it.HasCheck:
			total += MenuItemH // 说明行
		default:
			total += MenuItemH
		}
	}
	return total
}

// MenuHeight 菜单高度：取最高列 + 上下内边距。
func MenuHeight(items []MenuItem, windowW float64) float64 {
	cols := SplitMenuColumns(items, MenuColumns(windowW))
	max := 0.0
	for _, col := range cols {
		if h := MenuColumnHeight(col); h > max {
			max = h
		}
	}
	return max + 2*MenuPad
}

// MenuMaxHeight 菜单可用最大高度：窗口减去上下边距，至少 120 保证能显示几行。
// 对应 Rust viewer/menu.rs 的 max_h = (win_h - 2*MARGIN).max(120)。
func MenuMaxHeight(windowH float64) float64 {
	h := windowH - 2*MenuMargin
	if h < 120 {
		h = 120
	}
	return h
}

// MenuFittedHeight 菜单实际高度：不超过 MenuMaxHeight，超出时面板内部滚动。
func MenuFittedHeight(items []MenuItem, windowW, windowH float64) float64 {
	h := MenuHeight(items, windowW)
	if max := MenuMaxHeight(windowH); h > max {
		return max
	}
	return h
}

// MenuPlace 把菜单放在光标右下；越界则先翻转再夹进 8px 边距。
// 返回 (x, y)。
func MenuPlace(cursorX, cursorY, menuW, menuH, winW, winH float64) (float64, float64) {
	x := cursorX
	y := cursorY
	if x+menuW+MenuMargin > winW {
		x = cursorX - menuW
	}
	if y+menuH+MenuMargin > winH {
		y = cursorY - menuH
	}
	if x < MenuMargin {
		x = MenuMargin
	}
	if y < MenuMargin {
		y = MenuMargin
	}
	if x+menuW > winW-MenuMargin {
		x = winW - menuW - MenuMargin
	}
	if y+menuH > winH-MenuMargin {
		y = winH - menuH - MenuMargin
	}
	if x < MenuMargin {
		x = MenuMargin
	}
	if y < MenuMargin {
		y = MenuMargin
	}
	return x, y
}
