package shell

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

// 关键回归：底座的页面切换由 ui.DynamicOn 驱动。早期误用 ui.View 包 switch，
// 视图只构建一次，点导航按钮后内容不换。这里用无窗口 Tester 证明切页生效。
func TestShellPageSwitchRebuildsContent(t *testing.T) {
	cfg := core.DefaultConfig()
	a := NewAppState(cfg, tools.BuiltinRegistry(), nil, nil, nil)
	tt := ui.NewTester(View(a), 1000, 700)

	// 初始在仪表盘：标题带 dashboard，且有仪表盘文案。
	if !tt.HasText("VLite · dashboard") {
		t.Errorf("initial texts %q, want dashboard title", tt.Texts())
	}
	if !tt.HasText("把常用工具，放在一个地方") {
		t.Errorf("initial texts %q, want dashboard hero", tt.Texts())
	}

	// 点侧栏"设置"：标题切到 settings，且出现设置分区。
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("VLite · settings") {
		t.Errorf("after click texts %q, want settings title", tt.Texts())
	}
	if !tt.HasText("启动时检查文件关联") {
		t.Errorf("after click texts %q, want settings content", tt.Texts())
	}

	// 页内状态更新要写回 cfg：切主题后 Save 应持久化，标题文本绑定信号即时更新。
	if err := tt.Click("深色主题"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("当前：dark") {
		t.Errorf("theme texts %q, want dark", tt.Texts())
	}
}

// 工具页来自注册表：新增一个工具无需改底座代码即可出现在侧栏并渲染入口页。
func TestShellToolPageFromRegistry(t *testing.T) {
	reg := tools.NewRegistry(
		tools.Tool{
			ID: "pdf", Name: "PDF 阅读器", ProgID: "VLite.Pdf",
			Extensions: []string{".pdf"}, Enabled: true, Summary: "轻量 PDF 浏览",
		},
	)
	a := NewAppState(core.DefaultConfig(), reg, nil, nil, nil)
	tt := ui.NewTester(View(a), 1000, 700)

	if !tt.HasText("PDF 阅读器") {
		t.Errorf("reg tool should appear in sidebar/cards: %q", tt.Texts())
	}
	if err := tt.Click("PDF 阅读器"); err != nil {
		t.Fatal(err)
	}
	// 工具页内不再重复画页头标题（侧栏已标出当前工具）。
	if tt.HasText("VLite · tool:pdf") {
		t.Errorf("tool page should not render its own header title: %q", tt.Texts())
	}
	// 功能列表式副标题（Summary）已不再显示在 UI 里。
	if tt.HasText("轻量 PDF 浏览") {
		t.Errorf("tool summary should not be rendered: %q", tt.Texts())
	}
	// 工具页内三个页签：入口 / 快捷键 / 文件关联，都在工具内部（系统侧栏没有）。
	for _, tab := range []string{"入口", "快捷键", "文件关联"} {
		if !tt.HasText(tab) {
			t.Errorf("tool tab %q missing: %q", tab, tt.Texts())
		}
	}
	// 没有声明设置项的工具不出现「设置」页签。
	if a.toolHasSettings(reg.All()[0]) {
		t.Error("fake pdf tool should not declare settings")
	}
	// 切到「快捷键」页签：显示工具自描述的快捷键表。
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	if a.ToolTab.Get() != ToolTabShortcuts {
		t.Errorf("tool tab = %v, want shortcuts", a.ToolTab.Get())
	}
	// 切到「文件关联」页签：顶部是自己设置文件关联的操作卡，下面是支持的文件类型状态。
	if err := tt.Click("文件关联"); err != nil {
		t.Fatal(err)
	}
	if a.ToolTab.Get() != ToolTabIntegration {
		t.Errorf("tool tab = %v, want integration", a.ToolTab.Get())
	}
	if !tt.HasText("自己设置文件关联") || !tt.HasText("支持的文件类型") || !tt.HasText(".pdf") {
		t.Errorf("integration tab content missing: %q", tt.Texts())
	}
	if !tt.HasText("未关联") {
		t.Errorf("integration status row missing: %q", tt.Texts())
	}
}

// 工具自描述设置：声明了 Settings 的工具在工具页多出「设置」页签，
// 开关切换直接写回配置（底座不认识具体工具）。
func TestToolSettingsTabFromDescriptor(t *testing.T) {
	cfg := core.DefaultConfig()
	reg := tools.NewRegistry(
		tools.Tool{
			ID: "images", Name: "图片查看器", ProgID: "VLite.Image",
			Extensions: []string{".png"}, Enabled: true,
			Settings: func(cfg core.ConfigWithLegacy) []tools.SettingDef {
				on := cfg.CheckAssociations
				return []tools.SettingDef{
					{Key: "demo", Label: "演示开关", Desc: "切换即落盘", Kind: "toggle", Bool: on,
						OnBool: func(c *core.ConfigWithLegacy, v bool) { c.CheckAssociations = v }},
					{Key: "num", Label: "演示数值", Kind: "number", Number: 84, Min: 56, Max: 160, Step: 8,
						OnNumber: func(c *core.ConfigWithLegacy, v float64) { c.RecentLimit = int(v) }},
					{Key: "act", Label: "演示动作", Kind: "action", ActionLabel: "执行",
						OnAction: func(c *core.ConfigWithLegacy) { c.RecentFiles = []string{"done"} }},
				}
			},
		},
	)
	a := NewAppState(cfg, reg, nil, nil, nil)
	a.ToolTab.Set(ToolTabSettings)
	tt := ui.NewTester(View(a), 1040, 720)

	if err := tt.Click("图片查看器"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("演示开关") || !tt.HasText("演示数值") || !tt.HasText("演示动作") {
		t.Fatalf("settings tab content missing: %q", tt.Texts())
	}
	if !a.toolHasSettings(reg.All()[0]) {
		t.Fatal("tool with Settings func should report settings")
	}
	if err := tt.Click("演示开关"); err != nil {
		t.Fatal(err)
	}
	if a.Config().CheckAssociations {
		t.Error("toggle should have flipped CheckAssociations via OnBool")
	}
	if err := tt.Click("演示数值 增大"); err != nil {
		t.Fatal(err)
	}
	if a.Config().RecentLimit != 92 {
		t.Errorf("number step = %d, want 92", a.Config().RecentLimit)
	}
	if err := tt.Click("演示动作"); err != nil {
		t.Fatal(err)
	}
	if got := a.Config().RecentFiles; len(got) != 1 || got[0] != "done" {
		t.Errorf("action did not run: %v", got)
	}
}

// 侧栏折叠开关与版本展示：点击标题栏按钮切换 SidebarOpen，侧栏底部显示当前版本。
func TestSidebarToggleAndVersion(t *testing.T) {
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	tt := ui.NewTester(View(a), 1040, 720)

	if !tt.HasText(core.DisplayVersion()) {
		t.Errorf("version %q not shown: %q", core.DisplayVersion(), tt.Texts())
	}
	if !tt.HasText("隐藏侧栏") {
		t.Errorf("collapse button missing: %q", tt.Texts())
	}
	if err := tt.Click("隐藏侧栏"); err != nil {
		t.Fatal(err)
	}
	if a.SidebarOpen.Get() {
		t.Error("sidebar should be hidden after click")
	}
	if !tt.HasText("显示侧栏") {
		t.Errorf("expand button missing after collapse: %q", tt.Texts())
	}
	if err := tt.Click("显示侧栏"); err != nil {
		t.Fatal(err)
	}
	if !a.SidebarOpen.Get() {
		t.Error("sidebar should be visible after second click")
	}
}

// 拖入文件到窗口：按扩展名找到工具并打开；不可识别的文件不触发打开。
func TestShellFileDropOpensTool(t *testing.T) {
	var gotTool, gotPath string
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(),
		func(id, p string) { gotTool, gotPath = id, p }, nil, nil)
	tt := ui.NewTester(View(a), 1040, 720)

	if !tt.DropFiles(ui.Point{X: 500, Y: 400}, `C:\pics\a.png`) {
		t.Fatal("window should accept file drop")
	}
	if gotTool != "images" || gotPath != `C:\pics\a.png` {
		t.Errorf("drop opened tool=%q path=%q", gotTool, gotPath)
	}

	gotTool = ""
	tt.DropFiles(ui.Point{X: 500, Y: 400}, `C:\pics\a.txt`)
	if gotTool != "" {
		t.Errorf("unsupported drop should not open, got %q", gotTool)
	}
}

// 工具页展示该工具能打开的最近文件（按扩展名过滤），点击可打开。
func TestToolPageShowsRecentForTool(t *testing.T) {
	cfg := core.DefaultConfig()
	cfg.RecentFiles = []string{`C:\pics\a.png`, `C:\docs\b.pdf`}
	var opened string
	a := NewAppState(cfg, tools.BuiltinRegistry(), func(_, p string) { opened = p }, nil, nil)
	tt := ui.NewTester(View(a), 1040, 720)

	if err := tt.Click("图片查看器"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("最近打开的文件") || !tt.HasText("a.png") {
		t.Errorf("tool page should list recent image, texts=%q", tt.Texts())
	}
	if tt.HasText("b.pdf") {
		t.Errorf("tool page should filter to its own extensions, texts=%q", tt.Texts())
	}
	if err := tt.Click("a.png"); err != nil {
		t.Fatal(err)
	}
	if opened != `C:\pics\a.png` {
		t.Errorf("click recent row opened %q", opened)
	}
}

// 回归：宿主注入的关联总表必须按工具隔离，视频页签不能再显示图片类型。
func TestAssocRowsScopedPerTool(t *testing.T) {
	reg := tools.NewRegistry(
		tools.Tool{
			ID: "images", Name: "图片查看器", ProgID: "VLite.Image",
			Extensions: []string{".png", ".jpg"}, Enabled: true,
		},
		tools.Tool{
			ID: "video", Name: "视频播放器", ProgID: "VLite.Video",
			Extensions: []string{".mp4", ".mkv"}, Enabled: false,
		},
	)
	a := NewAppState(core.DefaultConfig(), reg, nil, nil, nil)
	a.SetAssocStatus(func() []AssocRow {
		return []AssocRow{
			{Ext: "png", ProgID: "VLite.Image"},
			{Ext: "jpg", ProgID: "VLite.Image"},
			{Ext: "mp4", ProgID: "VLite.Video"},
			{Ext: "mkv", ProgID: "VLite.Video"},
		}
	})

	img, _ := reg.ByID("images")
	vid, _ := reg.ByID("video")
	if rows := a.assocRows(img); len(rows) != 2 || rows[0].Ext != "png" || rows[1].Ext != "jpg" {
		t.Errorf("images rows = %+v, want png/jpg only", rows)
	}
	if rows := a.assocRows(vid); len(rows) != 2 || rows[0].Ext != "mp4" || rows[1].Ext != "mkv" {
		t.Errorf("video rows = %+v, want mp4/mkv only", rows)
	}
}

// 底座与工具共用 internal/ui/toast：多条提示堆叠不互相顶掉，Esc 全部清除。
func TestShellToastStack(t *testing.T) {
	a := NewAppState(core.DefaultConfig(), tools.BuiltinRegistry(), nil, nil, nil)
	tt := ui.NewTester(View(a), 1000, 700)

	a.showHostMessage("第一条提示")
	a.showHostMessage("第二条提示")
	tt.Frame()
	if !tt.HasText("第一条提示") || !tt.HasText("第二条提示") {
		t.Fatalf("底座应同时显示两条提示: %v", tt.Texts())
	}
	if !a.DispatchHostChord("escape", "dismiss") {
		t.Fatal("Esc 应被底座消费")
	}
	tt.Frame()
	if tt.HasText("第一条提示") || tt.HasText("第二条提示") {
		t.Errorf("Esc 应清除全部提示: %v", tt.Texts())
	}
}

// 无扩展名的系统能力工具（如剪贴板）：入口页提供「打开工具」按钮，
// 不出现空的「文件关联」页签，且 onOpen 用空路径打开窗口。
func TestShellToolWithoutExtensions(t *testing.T) {
	var openedTool, openedPath string
	reg := tools.NewRegistry(tools.Tool{
		ID: "clipboard", Name: "剪贴板", Enabled: true,
		Settings: func(cfg core.ConfigWithLegacy) []tools.SettingDef {
			return []tools.SettingDef{{Key: "auto_capture", Label: "自动捕获", Kind: "toggle", Bool: true}}
		},
	})
	a := NewAppState(core.DefaultConfig(), reg,
		func(id, path string) { openedTool, openedPath = id, path }, nil, nil)
	a.SetPage(ToolPage("clipboard"))
	tt := ui.NewTester(View(a), 1000, 700)
	tt.Frame()
	if !tt.HasText("打开剪贴板") {
		t.Fatalf("入口页应提供打开按钮: %v", tt.Texts())
	}
	if err := tt.Click("打开剪贴板"); err != nil {
		t.Fatal(err)
	}
	if openedTool != "clipboard" || openedPath != "" {
		t.Errorf("onOpen = (%q, %q), want (clipboard, \"\")", openedTool, openedPath)
	}
	// 残留的「文件关联」页签状态回落到入口页，页签条也不显示该页签。
	a.ToolTab.Set(ToolTabIntegration)
	if got := a.effectiveToolTab(regTool(t, reg)); got != ToolTabEntry {
		t.Errorf("effectiveToolTab = %s, want entry", got)
	}
}

func regTool(t *testing.T, reg *tools.Registry) tools.Tool {
	t.Helper()
	tl, ok := reg.ByID("clipboard")
	if !ok {
		t.Fatal("missing clipboard tool")
	}
	return tl
}
