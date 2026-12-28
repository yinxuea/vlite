// Package viewer 的右键菜单数据：把 Rust viewer/menu.rs 的条目抽象成可测的
// 纯数据结构，UI 层只负责把它变成 MyGo 的 *ui.Menu。分组与顺序在这里定死。
package domain

// MenuItem 是一条菜单项：动作 id、显示标签、可选快捷键提示、是否危险操作、
// 是否勾选、是否分隔线（label 为空表示分隔线）。
type MenuItem struct {
	Action   string
	Label    string
	Hint     string
	Danger   bool
	Checked  bool
	HasCheck bool
	Sep      bool
}

func item(action, label, hint string) MenuItem {
	return MenuItem{Action: action, Label: label, Hint: hint}
}

func sep() MenuItem { return MenuItem{Sep: true} }

func check(action, label, hint string, on bool) MenuItem {
	return MenuItem{Action: action, Label: label, Hint: hint, HasCheck: true, Checked: on}
}

// MenuContext 是影响菜单条目的当前状态。
type MenuContext struct {
	HasFile       bool
	MultiFile     bool
	Playing       bool
	Shuffle       bool
	SlideInterval int // 当前幻灯片间隔（秒），用于菜单文案
	WrapNav       bool
	StripOn       bool
	PathbarOn     bool
	HistOn        bool
	Fullscreen    bool
	ZoomMode      ZoomMode
	Keys          KeyMap
}

// BuildMenu 生成右键菜单条目，分组与顺序对齐 Rust viewer/menu.rs：
// 文件 / 系统 / 导航 / 缩放 / 播放 / 视图与帮助。
func BuildMenu(ctx MenuContext, confirmDelete bool) []MenuItem {
	if confirmDelete {
		return []MenuItem{
			{Label: "删除当前图片到回收站？"},
			item("confirm-delete", "删除到回收站", ""),
			item("cancel-delete", "取消", "Esc"),
		}
	}

	var items []MenuItem
	if ctx.HasFile {
		items = append(items,
			// 文件
			item("copy-image", "复制图片", ctx.Keys.FirstKey("copy-image")),
			item("copy-filename", "复制文件名", ""),
			item("copy-file", "复制文件", ""),
			item("copy-path", "复制路径", ""),
			sep(),
			item("save-as", "另存为…", ""),
			item("copy-to-folder", "复制到文件夹…", ""),
			item("rename", "重命名…", ""),
			sep(),
			MenuDanger("delete", "删除到回收站", ""),
			sep(),
			// 系统
			item("reveal", "在资源管理器中显示", ""),
			item("open-folder", "打开所在文件夹", ""),
			item("open-default", "用默认程序打开", ""),
			item("open-with-dialog", "用其他程序打开…", ""),
			sep(),
			item("print", "打印…", ""),
			item("properties", "文件属性", ""),
			item("set-wallpaper", "设为桌面壁纸", ""),
			sep(),
		)
	}

	if ctx.HasFile && ctx.MultiFile {
		items = append(items,
			item("prev", "上一张", ctx.Keys.FirstKey("prev")),
			item("next", "下一张", ctx.Keys.FirstKey("next")),
			item("first", "第一张", ctx.Keys.FirstKey("first")),
			item("last", "最后一张", ctx.Keys.FirstKey("last")),
			sep(),
		)
	}

	// 缩放
	items = append(items,
		item("zoom-in", "放大", ctx.Keys.FirstKey("zoom-in")),
		item("zoom-out", "缩小", ctx.Keys.FirstKey("zoom-out")),
		check("fit-window", "适应窗口", ctx.Keys.FirstKey("fit-window"), ctx.ZoomMode == ZoomFitWindow),
		check("actual-size", "原始大小", ctx.Keys.FirstKey("actual-size"), ctx.ZoomMode == ZoomScale),
		check("fit-width", "适应宽度", ctx.Keys.FirstKey("fit-width"), ctx.ZoomMode == ZoomFitWidth),
		item("reset-view", "重置视图", ""),
		sep(),
	)

	playLabel := "幻灯片播放"
	if ctx.Playing {
		playLabel = "停止幻灯片"
	}
	interval := ctx.SlideInterval
	if interval == 0 {
		interval = 3
	}
	items = append(items,
		check("slideshow", playLabel, ctx.Keys.FirstKey("slideshow"), ctx.Playing),
		item("interval", "播放间隔："+itoa(interval)+" 秒", ""),
		check("shuffle", "随机顺序", "", ctx.Shuffle),
		sep(),
		check("fullscreen", "全屏", ctx.Keys.FirstKey("fullscreen"), ctx.Fullscreen),
		check("strip", "缩略图条", ctx.Keys.FirstKey("strip"), ctx.StripOn),
		check("pathbar", "地址", ctx.Keys.FirstKey("pathbar"), ctx.PathbarOn),
		check("wrap-nav", "循环翻页", "", ctx.WrapNav),
		item("info", "图片信息", ctx.Keys.FirstKey("info")),
		check("histogram", "直方图", ctx.Keys.FirstKey("histogram"), ctx.HistOn),
		item("help", "快捷键", ctx.Keys.FirstKey("help")),
		item("close", "关闭窗口", ctx.Keys.FirstKey("close")),
	)
	return pruneMenu(items)
}

// MenuDanger 构造危险操作条目。
func MenuDanger(action, label, hint string) MenuItem {
	it := item(action, label, hint)
	it.Danger = true
	return it
}

// pruneMenu 去掉首尾与连续分隔线（对应 Rust prune_menu_items）。
func pruneMenu(items []MenuItem) []MenuItem {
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
