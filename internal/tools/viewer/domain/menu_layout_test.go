package domain

import "testing"

func TestMenuColumnsAndWidth(t *testing.T) {
	if MenuColumns(1400) != 2 || MenuColumns(360) != 2 || MenuColumns(359) != 1 || MenuColumns(200) != 1 {
		t.Errorf("MenuColumns wrong: 1400=%d 360=%d 359=%d 200=%d", MenuColumns(1400), MenuColumns(360), MenuColumns(359), MenuColumns(200))
	}
	// 与 Rust menu_width(1400)=240*2+8+4*2=496 对齐
	if got := MenuWidth(1400); got != 496 {
		t.Errorf("MenuWidth(1400) = %v, want 496", got)
	}
	// 窄窗口是 1 列，宽度不低于单列下限 + 内边距
	if got := MenuWidth(100); got < MenuColWMin+2*MenuPad {
		t.Errorf("MenuWidth(100) = %v too small", got)
	}
}

func TestSplitMenuColumns(t *testing.T) {
	items := make([]MenuItem, 9)
	for i := range items {
		items[i] = MenuItem{Label: "x"}
	}
	one := SplitMenuColumns(items, 1)
	if len(one) != 1 || len(one[0]) != 9 {
		t.Errorf("one column = %v", one)
	}
	two := SplitMenuColumns(items, 2)
	if len(two) != 2 || len(two[0])+len(two[1]) != 9 {
		t.Errorf("two columns = %v", two)
	}
	if len(two[0]) != 5 {
		t.Errorf("first column = %d, want 5", len(two[0]))
	}
	// 分隔线不留在列首/列尾
	withSep := []MenuItem{
		{Label: "a"}, {Sep: true}, {Label: "b"}, {Sep: true}, {Label: "c"},
		{Sep: true}, {Label: "d"}, {Sep: true}, {Label: "e"},
	}
	for _, col := range SplitMenuColumns(withSep, 2) {
		if len(col) > 0 && col[0].Sep {
			t.Errorf("column starts with separator")
		}
		if len(col) > 0 && col[len(col)-1].Sep {
			t.Errorf("column ends with separator")
		}
	}
}

func TestMenuPlace(t *testing.T) {
	// 光标靠右下：先翻转再夹边距
	x, y := MenuPlace(900, 680, 496, 480, 1000, 720)
	if x < MenuMargin || y < MenuMargin || x+496 > 1000-MenuMargin+1 || y+480 > 720-MenuMargin+1 {
		t.Errorf("place flipped = (%v,%v)", x, y)
	}
	// 光标在左上：直接用光标位置
	x, y = MenuPlace(50, 50, 200, 200, 1000, 720)
	if x != 50 || y != 50 {
		t.Errorf("place normal = (%v,%v)", x, y)
	}
}

func TestMenuHeight(t *testing.T) {
	items := []MenuItem{{Label: "a"}, {Label: "b"}, {Sep: true}, {Label: "c"}}
	h := MenuHeight(items, 1400)
	// 3 条 + 1 分隔线分两列后，最高列约 2 条（分隔线在列尾被清掉），加上下内边距
	if h < 2*MenuItemH+2*MenuPad {
		t.Errorf("MenuHeight = %v too small", h)
	}
}
