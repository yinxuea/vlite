// Package shell 的 MyGo 视图：Windows 11 Fluent 风格的底座窗口
// （Mica 标题栏/导航栏 + 实体内容层），页面切换、主题、开关由 Signal 驱动。
package shell

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

// AssocRow 是一条文件关联状态（底座通用契约，由宿主从 platform 查询后注入）。
type AssocRow struct {
	Ext           string // 不带点的扩展名
	ProgID        string // 本工具声明的 ProgID
	DefaultProg   string // 系统当前默认 ProgID
	UserChoice    string // UserChoice 的 ProgID（非空表示系统锁定）
	HasUserChoice bool
}

// IsOurs 判断该扩展名是否已由本工具接管。
func (r AssocRow) IsOurs() bool {
	if r.HasUserChoice {
		return strings.EqualFold(r.UserChoice, r.ProgID)
	}
	return r.DefaultProg != "" && strings.EqualFold(r.DefaultProg, r.ProgID)
}

// AppState 是底座窗口的状态，Signal 驱动视图。
type AppState struct {
	Page             *ui.Signal[Page]
	Theme            *ui.Signal[core.ThemeKind]
	SidebarOpen      *ui.Signal[bool]
	ToolTab          *ui.Signal[ToolTab]     // 工具页内的页签（入口/快捷键/文件关联/设置），都在工具内部
	Refresh          *ui.Signal[int]         // 内容刷新计数（注册文件关联后触发页签重建）
	RecordingKey     *ui.Signal[string]      // 正在录制的快捷键配置键（"" 表示没在录制）
	HostSection      *ui.Signal[HostSection] // 设置页当前分区（F1 直达主界面快捷键）
	Update           *ui.Signal[UpdateState] // 设置页更新分区状态（宿主写状态，界面只读）
	Toasts           *toast.Stack            // 底座窗口的多条通知浮层（公共 toast 组件，Esc 清除）
	ConfirmUninstall *ui.Signal[string]      // 正在确认移除注册的工具 id（"" 表示未确认）
	cfg              core.ConfigWithLegacy
	tools            *tools.Registry           // 工具元数据，底座只读它渲染导航/卡片/集成页
	onOpen           func(toolID, path string) // 打开指定工具的文件
	onPick           func(toolID string)       // 弹出文件选择框（按工具过滤）并打开
	onQuit           func()                    // 退出应用
	onTheme          func(core.ThemeKind)
	onHostAction     func(HostAction)            // 主窗口快捷键的宿主副作用（F5 刷新关联等）
	onAssoc          func(toolID, action string) // 文件关联动作（由宿主注入）：toolID 限定作用域
	assocStatus      func() []AssocRow           // 查询每个扩展名的真实关联状态（由宿主注入）
	onAfterSave      func(core.ConfigWithLegacy) // 配置落盘后的宿主副作用（如同步全局热键）
	saveHandler      func(core.ConfigWithLegacy) error
	onUpdateCheck    func()       // 检查最新版本（宿主实现网络请求）
	onUpdateDownload func()       // 下载并暂存已发现的新版本
	onUpdateInstall  func(string) // 用暂存的 exe 重启并安装
	contentScroll    ui.Element   // 右侧内容区 ScrollView（侧栏更新入口点击后回到顶部）
}

// sidebarW 是展开状态下左侧导航栏的宽度。
const sidebarW = 200

// SetThemeHandler 让宿主把主题切换同步到 MyGo 的 Theme.SetSource。
func (a *AppState) SetThemeHandler(fn func(core.ThemeKind)) { a.onTheme = fn }

// SetHostActionHandler 注入主窗口快捷键的宿主副作用（F5 重新查询关联状态等）。
func (a *AppState) SetHostActionHandler(fn func(HostAction)) { a.onHostAction = fn }

// SetAssocHandler 注入文件关联动作（注册 / 打开系统设置 / 打开某类型设置）。
// toolID 限定作用域：注册时只登记该工具声明的类型，避免把图片和视频混成一组。
// action: "register" | "open-settings" | "open-type:<ext>"。
func (a *AppState) SetAssocHandler(fn func(toolID, action string)) { a.onAssoc = fn }

// SetAssocStatus 注入关联状态查询（宿主从 platform 读注册表后转成通用行）。
func (a *AppState) SetAssocStatus(fn func() []AssocRow) { a.assocStatus = fn }

// SetAfterSaveHandler 注入配置落盘后的宿主副作用（工具页设置变更后同步全局热键等）。
func (a *AppState) SetAfterSaveHandler(fn func(core.ConfigWithLegacy)) { a.onAfterSave = fn }

// SetSaveHandler 注入配置持久化后端（SQLite / 旧 JSON 文件）；为空时退回 ConfigPath()。
func (a *AppState) SetSaveHandler(fn func(core.ConfigWithLegacy) error) { a.saveHandler = fn }

// 颜色全部走 MyGo 的语义 Palette，由 internal/fluent 注入的 WinUI 色阶决定，
// 不写死浅色/深色色值；浅深切换、系统强调色和高对比度都自动跟随。
var (
	cBg         = s.Palette.Background
	cSurface    = s.Palette.Surface
	cHover      = s.Palette.SurfaceHover
	cPressed    = s.Palette.SurfacePressed
	cLine       = s.Palette.Border
	cText       = s.Palette.Text
	cMuted      = s.Palette.TextMuted
	cAccent     = s.Palette.Accent
	cOnAccent   = s.Palette.AccentText
	cSubtle     = s.LightDark(s.RGBA(0, 0, 0, 0.045), s.RGBA(255, 255, 255, 0.06))
	cAccentSoft = s.LightDark(s.RGBA(0, 95, 184, 0.10), s.RGBA(96, 205, 255, 0.14))

	rootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(cText), fluent.DynamicMotion(fluent.ColorMotion))

	titleRowStyle  = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(10), s.Padding(0, 16))
	brandMark      = s.Of(s.Width(22), s.Height(22), s.Radius(5), s.Background(cAccent), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	brandIcon      = s.Of(s.Width(14), s.Height(14), s.TextColor(cOnAccent))
	brandText      = s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(cText))
	titlePageText  = s.Of(s.FontSize(12), s.TextColor(cMuted))
	toggleBtnStyle = s.Of(
		s.Width(26), s.Height(26), s.Padding(0), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	toggleIconStyle = s.Of(s.Width(16), s.Height(16), s.TextColor(cMuted))

	bodyStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))

	sideStyle       = s.Of(s.Width(sidebarW), s.NoShrink(true), s.Height(s.Fill), s.Padding(8, 8, 12, 8), s.Gap(2), fluent.DynamicMotion(fluent.ColorMotion))
	sideClipStyle   = s.Of(s.Width(sidebarW), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip), fluent.DynamicMotion(fluent.SideMotion))
	sideClipHidden  = s.Of(sideClipStyle, s.Width(0))
	sideScrollStyle = s.Of(s.Grow(1), s.MinHeight(0), s.Overflow(s.Scroll))
	navListStyle    = s.Of(s.Gap(2))
	navSectionStyle = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(cMuted), s.Padding(10, 12, 4, 12))
	navItemStyle    = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Height(40),
		s.Padding(0, 12, 0, 4), s.Gap(10), s.Radius(4),
		s.Background(s.Transparent), s.BorderWidth(0), s.TextColor(cText),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	navItemActive = s.Of(s.Background(cSubtle), s.FontWeight(s.Semibold))
	navIndicator  = s.Of(s.Width(3), s.Height(16), s.Radius(1.5), s.NoShrink(true), s.Background(s.Transparent))
	navIcon       = s.Of(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(cMuted))
	navLabel      = s.Of(s.FontSize(14), s.Grow(1), s.SingleLine(true), s.TextAlign(s.Start))
	// 侧栏底部更新入口：整卡可点击，卡片下方在有暂存包时出现「重启更新」强调按钮。
	sideFooter = s.Of(s.Gap(6), s.Padding(6, 0, 0, 0), s.Width(s.Fill))
	footerCard = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Width(s.Fill),
		s.Padding(8, 8), s.Radius(6), s.BorderWidth(0), s.Background(s.Transparent), s.TextColor(cText),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	footerDot     = s.Of(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true))
	footerTextCol = s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))
	footerStatus  = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(cText), s.SingleLine(true))
	footerMetaRow = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Width(s.Fill))
	footerMeta    = s.Of(s.FontSize(11), s.TextColor(cMuted), s.SingleLine(true))
	footerChevron = s.Of(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(cMuted))

	contentPaneStyle   = s.Of(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(cBg), s.Radius(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 1), s.BorderColor(cLine), s.Overflow(s.Clip), fluent.DynamicMotion(fluent.ColorMotion))
	contentScrollStyle = s.Of(s.Grow(1), s.MinHeight(0))
	contentInnerStyle  = s.Of(s.Width(s.Fill), s.MaxWidth(980), s.Padding(32, 32, 32, 36), s.Gap(20))

	pageTitleStyle    = s.Of(s.FontSize(28), s.FontWeight(s.Semibold), s.TextColor(cText))
	pageSubtitleStyle = s.Of(s.FontSize(13), s.TextColor(cMuted))
	sectionTitleStyle = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText))
	sectionMetaStyle  = s.Of(s.FontSize(12), s.TextColor(cMuted))
	hintStyle         = s.Of(s.FontSize(12), s.TextColor(cMuted))

	cardStyle     = s.Of(s.Padding(16), s.Radius(8), s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine), s.Gap(8))
	statCardStyle = s.Of(cardStyle, s.Grow(1), s.MinWidth(0), s.Padding(16, 18), s.Gap(2))
	statValue     = s.Of(s.FontSize(26), s.FontWeight(s.Semibold), s.TextColor(cText))
	statLabel     = s.Of(s.FontSize(12), s.TextColor(cMuted))
	toolCardStyle = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(14), s.Padding(14, 16), s.Radius(8),
		s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	toolIconBox  = s.Of(s.Width(36), s.Height(36), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(cAccentSoft))
	toolIcon     = s.Of(s.Width(18), s.Height(18), s.TextColor(cAccent))
	toolName     = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText), s.SingleLine(true))
	toolDesc     = s.Of(s.FontSize(12), s.TextColor(cMuted), s.SingleLine(true))
	rowStatus    = s.Of(s.FontSize(12), s.TextColor(cMuted), s.NoShrink(true))
	fileRowStyle = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Padding(10, 14), s.Radius(6),
		s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	fileRowIcon = s.Of(s.Width(18), s.Height(18), s.NoShrink(true), s.TextColor(cMuted))
	chevronIcon = s.Of(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(cMuted))

	settingsCardStyle = s.Of(s.Radius(8), s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine), s.Overflow(s.Clip))
	settingRowStyle   = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(16), s.Padding(14, 16), s.Width(s.Fill))
	settingTitle      = s.Of(s.FontSize(14), s.TextColor(cText))
	settingDesc       = s.Of(s.FontSize(12), s.TextColor(cMuted))

	segmentWrapStyle = s.Of(s.Direction(s.Horizontal), s.Padding(2), s.Gap(2), s.Radius(6), s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cLine), s.NoShrink(true))
	segmentBtnStyle  = s.Of(s.Height(30), s.Padding(0, 14), s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent), s.TextColor(cText), s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)), fluent.DynamicMotion(fluent.HoverMotion))
	segmentBtnActive = s.Of(s.Background(cAccent), s.TextColor(cOnAccent), s.Hover(s.Background(cAccent)), s.Pressed(s.Background(cAccent)))
	footerInstallBtn = s.Of(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Radius(4), s.BorderWidth(0),
		s.Background(cAccent), s.TextColor(cOnAccent), s.FontSize(12), s.FontWeight(s.Semibold),
		s.Hover(s.Background(cAccent)), s.Pressed(s.Background(cAccent)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)

	// 工具页内的页签：Fluent/WinUI 下划线式页签条（对齐 WinUI TabView 的轻量样式）。
	// 整条底部 1px 分隔线，选中项用主文字色 + 2px 圆角强调色下划线，未选中项用次要文字色。
	tabBarStyle  = s.Of(s.Direction(s.Horizontal), s.Align(s.End), s.Gap(2), s.Width(s.Fill), s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine), s.NoShrink(true))
	tabItemStyle = s.Of(
		s.Direction(s.Vertical), s.Align(s.Stretch), s.Justify(s.End), s.Height(40), s.Padding(0, 12), s.Gap(0),
		s.Radius(4, 4, 0, 0), s.BorderWidth(0), s.Background(s.Transparent), s.TextColor(cMuted),
		s.Hover(s.Background(cHover), s.TextColor(cText)), s.Pressed(s.Background(cPressed), s.TextColor(cText)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	tabItemActive   = s.Of(s.TextColor(cText), s.Hover(s.Background(cHover), s.TextColor(cText)), s.Pressed(s.Background(cPressed), s.TextColor(cText)))
	tabItemRowStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Grow(1))
	tabUnderline    = s.Of(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(s.Transparent))
	tabUnderlineOn  = s.Of(s.Background(cAccent))
	tabLabelStyle   = s.Of(s.FontSize(13), s.SingleLine(true))

	chipStyle = s.Of(s.Padding(4, 10), s.Radius(4), s.Background(cSubtle), s.FontSize(12), s.TextColor(cText))
	infoIcon  = s.Of(s.Width(18), s.Height(18), s.NoShrink(true), s.TextColor(cAccent))
	smallBtn  = s.Of(s.Height(24), s.Padding(0, 10), s.Radius(4), s.BorderWidth(1), s.BorderColor(cLine), s.Background(cSurface), s.FontSize(11), s.TextColor(cText), s.NoShrink(true), s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)), fluent.DynamicMotion(fluent.HoverMotion))
)

// NewAppState 造底座状态。cfg 由宿主读盘传入，tools 是工具注册表；
// 三个回调由宿主注入：onOpen 按工具打开路径，onPick 弹对应工具的文件选择框，onQuit 退出。
func NewAppState(cfg core.ConfigWithLegacy, reg *tools.Registry,
	onOpen func(string, string), onPick func(string), onQuit func()) *AppState {
	if reg == nil {
		reg = tools.BuiltinRegistry()
	}
	return &AppState{
		Page:             ui.NewSignal(RestorePage(cfg, reg)),
		Theme:            ui.NewSignal(cfg.Theme),
		SidebarOpen:      ui.NewSignal(true),
		ToolTab:          ui.NewSignal(ToolTabEntry),
		Refresh:          ui.NewSignal(0),
		RecordingKey:     ui.NewSignal(""),
		HostSection:      ui.NewSignal(HostSectionGeneral),
		Update:           ui.NewSignal(UpdateState{Phase: UpdateIdle}),
		Toasts:           toast.New(3),
		ConfirmUninstall: ui.NewSignal(""),
		cfg:              cfg,
		tools:            reg,
		onOpen:           onOpen,
		onPick:           onPick,
		onQuit:           onQuit,
	}
}

// Config 返回当前配置副本（宿主保存用）。
func (a *AppState) Config() core.ConfigWithLegacy { return a.cfg }

// SetConfig 替换整份配置（工具偏好写回后由宿主调用），随后统一落盘。
func (a *AppState) SetConfig(cfg core.ConfigWithLegacy) error {
	a.cfg = cfg
	return a.Save()
}

// AddRecent 把路径写入最近文件列表（去重、置顶、按 RecentLimit 截断），
// 并立即落盘，保证"打开图片 → 最近文件页"在重启后仍可见。
func (a *AppState) AddRecent(path string) {
	if path == "" {
		return
	}
	a.cfg = AddRecent(a.cfg, path)
	if err := a.Save(); err != nil {
		fmt.Fprintf(os.Stderr, "保存最近文件失败: %v\n", err)
	}
}

// openToolTab 跳到第一个启用工具的工具页并切到指定页签（如“管理文件关联”深链）。
func (a *AppState) openToolTab(tab ToolTab) {
	for _, t := range a.tools.Enabled() {
		a.ToolTab.Set(tab)
		a.SetPage(ToolPage(t.ID))
		return
	}
}

// SetPage 切页并写回 last_page。
func (a *AppState) SetPage(p Page) {
	a.cfg.LastPage = string(p)
	a.Page.Set(p)
}

// ApplyTheme 切主题并写回配置。
func (a *AppState) ApplyTheme(t core.ThemeKind) {
	a.cfg = SetTheme(a.cfg, t)
	a.Theme.Set(t)
	if a.onTheme != nil {
		a.onTheme(t)
	}
}

// View 返回底座窗口的视图函数。
func View(a *AppState) func() {
	return func() {
		c := ui.Current()
		applyFluentTheme(c)
		vibrant := c.Vibrancy()
		// 有 Mica 材质时根节点透明，让材质从标题栏与导航栏透出；
		// 没有材质（Windows 10 / 高对比度等）时退回主题背景色。
		c.Root().Style(s.Dynamic(func() s.Attr {
			if vibrant.Get() {
				return s.Background(s.Transparent)
			}
			return s.Attr{}
		}))
		a.registerHostShortcuts()
		bar := c.TitleBar()
		ui.Column().Style(rootStyle).OnFileDrop(a.handleFileDrop).Children(func() {
			a.titleBar(bar)
			ui.Row().Style(bodyStyle).Children(func() {
				a.sidebarClip(vibrant)
				a.contentPane()
			})
			a.Toasts.View(12)()
		})
	}
}

// registerHostShortcuts 用生效键位表注册窗口级快捷键（host 作用域）。
// 每条动作都走 a.handleHostChord，保证"录制态优先于功能键"这一优先级。
// ui.Shortcut 是窗口级、由焦点链在 OnKey 之后派发，因此录制 Box 的 OnKey
// 抢先消费按键后，这里不会重复触发功能键。
func (a *AppState) registerHostShortcuts() {
	for _, def := range HostShortcuts(a.tools) {
		action := def.Action
		for _, raw := range strings.Split(HostKeysWith(a.cfg, def), "|") {
			chord := strings.TrimSpace(raw)
			mods, key, ok := chordToKeys(chord)
			if !ok {
				continue
			}
			ui.Shortcut(mods, key, func() { a.DispatchHostChord(chord, action) })
		}
	}
}

// chordToKeys 把规范 chord 转成 MyGo 的 (修饰键, 主键)，供 ui.Shortcut 注册。
// Alt 修饰的键不参与 host 快捷键：Windows 上 AltGr = Ctrl+Alt，
// 符号输入会误伤 Ctrl+1 这类组合键。
func chordToKeys(chord string) (ui.Modifiers, ui.Key, bool) {
	chord = strings.ToLower(strings.TrimSpace(chord))
	if strings.Contains(chord, "alt") {
		return 0, ui.KeyUnknown, false
	}
	if chord == "+" {
		return ui.Shift, ui.KeyEqual, true
	}
	if chord == "?" {
		return ui.Shift, ui.KeySlash, true
	}
	ks, err := ui.ParseKeyShortcut(chord)
	if err != nil || ks.IsZero() {
		return 0, ui.KeyUnknown, false
	}
	return ks.Mods, ks.Key, true
}

// DispatchHostChord 是主窗口的键盘入口，返回是否消费了按键。
// 录制态优先于功能键：点「改」后按 F1/F5/Ctrl+1 要被录制成键位，不是执行功能。
func (a *AppState) DispatchHostChord(chord, action string) bool {
	if a.RecordingKey.Peek() != "" {
		return true
	}
	act, ok := HostActionFor(a.cfg, a.tools, chord)
	if !ok {
		return false
	}
	switch act.Kind {
	case HostActionPage:
		a.SetPage(act.Page)
	case HostActionRefresh:
		a.Refresh.Update(func(v int) int { return v + 1 })
		a.showHostMessage("已重新读取文件关联状态。")
		if a.onHostAction != nil {
			a.onHostAction(HostAction{Kind: HostActionRefresh})
		}
	case HostActionHelp:
		a.HostSection.Set(HostSectionHost)
		a.SetPage(PageSettings)
		a.Refresh.Update(func(v int) int { return v + 1 })
		a.showHostMessage("主界面的快捷键在下面这张表里改，只影响主窗口。")
	case HostActionDismiss:
		a.Toasts.Clear()
	}
	return true
}

// showHostMessage 向底座窗口追加一条提示（走公共 toast 栈，不顶掉上一条）。
func (a *AppState) showHostMessage(msg string) {
	if msg == "" {
		a.Toasts.Clear()
		return
	}
	a.Toasts.Push(msg, toast.WithDuration(toast.ActionDuration))
}

// titleBar 是自绘标题栏：只保留最左的侧栏开关（无标题文字），右侧按系统窗口按钮
// 占位（TitleBar.Right）让开。
func (a *AppState) titleBar(bar ui.Reader[ui.TitleBar]) {
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		h := float32(32)
		if b.Height > 0 {
			h = b.Height
		}
		return s.Of(titleRowStyle, s.Height(h), s.Padding(0, b.Right+16, 0, 10))
	})).Children(func() {
		a.sidebarToggle()
		ui.Spacer()
	})
}

// sidebarToggle 是标题栏最左的侧栏折叠/展开按钮。
func (a *AppState) sidebarToggle() {
	label := func() string {
		if a.SidebarOpen.Get() {
			return "隐藏侧栏"
		}
		return "显示侧栏"
	}
	ui.Button("").Label(label).Tooltip(label).Style(toggleBtnStyle).
		OnClick(func() {
			a.SidebarOpen.Update(func(open bool) bool { return !open })
		}).
		Children(func() {
			ui.Icon(iconSidebar).Style(toggleIconStyle)
		})
}

// sidebarClip 用宽度动画包裹侧栏：展开 200px，折叠 0px 并裁剪。
func (a *AppState) sidebarClip(vibrant ui.Reader[bool]) {
	ui.Box().Style(s.Dynamic(func() s.Attr {
		if a.SidebarOpen.Get() {
			return sideClipStyle
		}
		return sideClipHidden
	})).Children(func() {
		a.sidebar(vibrant)
	})
}

// sidebar 渲染左侧导航：分组标题 + 40px 导航项（选中项左侧强调色指示条），
// 底部显示当前版本。有 Mica 时背景透明，否则画主题背景。
func (a *AppState) sidebar(vibrant ui.Reader[bool]) {
	ui.Column().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Of(sideStyle, s.Background(s.Transparent))
		}
		return s.Of(sideStyle, s.Background(cBg))
	})).Children(func() {
		ui.ScrollView().Style(sideScrollStyle).Children(func() {
			ui.Column().Style(navListStyle).Children(func() {
				for i, g := range NavGroups(a.tools) {
					// 首组（工作台）不带组标题，避免与页面名重复；其余组保留分组标题。
					if i > 0 {
						ui.Text(g.Title).Style(navSectionStyle).Label(g.Title)
					}
					for _, p := range g.Pages {
						page := p
						a.navItem(page)
					}
				}
			})
		})
		a.updateFooter()
	})
}

func (a *AppState) navItem(page Page) {
	label := PageLabel(page, a.tools)
	active := func() bool { return a.Page.Get() == page }
	ui.Button("").Label(label).
		Style(navItemStyle, s.When(active, navItemActive)).
		OnClick(func() { a.SetPage(page) }).
		Children(func() {
			ui.Box().Style(navIndicator, s.When(active, s.Background(cAccent)))
			ui.Icon(iconForPage(page)).Style(navIcon, s.When(active, s.TextColor(cText)))
			ui.Text(label).Style(navLabel)
		})
}

// pageKey 是内容区重建的键：页面 + 刷新计数（注册文件关联后 +1）。
type pageKey struct {
	Page    Page
	Refresh int
}

// contentPane 是右侧实体内容层：顶左圆角 8px、左侧/顶部 1px 描边，与 WinUI 一致。
func (a *AppState) contentPane() {
	ui.Column().Style(contentPaneStyle).Children(func() {
		scroll := ui.ScrollView().Style(contentScrollStyle)
		a.contentScroll = scroll
		scroll.Children(func() {
			ui.Column().Style(contentInnerStyle).Children(func() {
				// 用 DynamicOn 按页重建：ui.View 只包装一次内容，不随信号变化。
				// key 含 Refresh，注册文件关联后 +1 触发整页重建以刷新真实状态。
				ui.DynamicOn(func() pageKey { return pageKey{Page: a.Page.Get(), Refresh: a.Refresh.Get()} }, func(k pageKey) {
					switch k.Page {
					case PageDashboard:
						a.dashboard()
					case PageRecent:
						a.recent()
					case PageSettings:
						a.settings()
					default:
						// 工具页统一由注册表渲染：新工具无需改 switch 或底座代码。
						// 快捷键 / 文件关联都在工具页自己的页签里，不在系统里。
						if t, ok := ToolForPage(k.Page, a.tools); ok {
							a.toolPage(t)
						}
					}
				})
			})
		})
	})
}

// pageHeader 是每个页面的标题区（28px 半粗标题 + 13px 次级说明）。
func pageHeader(title, subtitle, label string) {
	ui.Column().Style(s.Of(s.Gap(4))).Children(func() {
		ui.Text(title).Style(pageTitleStyle).Label(label)
		if subtitle != "" {
			ui.Text(subtitle).Style(pageSubtitleStyle)
		}
	})
}

// dashboard 渲染标题 + 统计卡片 + 快捷操作 + 工具列表。
func (a *AppState) dashboard() {
	recents := RecentSorted(a.cfg)
	tools := a.tools.All()
	enabled := a.tools.Enabled()
	claimed, total := ClaimStats(a.cfg.AssocBackup, a.tools)
	ui.Column().Style(s.Of(s.Gap(20))).Children(func() {
		pageHeader("工作台", "把常用工具，放在一个地方", "VLite · dashboard")
		ui.Row().Style(s.Of(s.Gap(12))).Children(func() {
			statTile("已注册工具", fmt.Sprint(len(tools)))
			statTile("已启用工具", fmt.Sprint(len(enabled)))
			statTile("已接管类型", fmt.Sprintf("%d/%d", claimed, total))
			statTile("最近文件", fmt.Sprint(len(recents)))
		})
		ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true))).Children(func() {
			if len(enabled) > 0 {
				tool := enabled[0]
				ui.PrimaryButton("打开" + tool.Name + "…").Label("打开" + tool.Name).
					OnClick(func() { a.pickAndOpen(tool.ID) })
			}
			ui.Button("管理文件关联").Label("管理文件关联").
				OnClick(func() { a.openToolTab(ToolTabIntegration) })
		})
		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Row().Style(s.Of(s.Align(s.Center))).Children(func() {
				ui.Text("工具").Style(sectionTitleStyle).Label("工具标题")
				ui.Spacer()
				ui.Textf("%d 个", len(tools)).Style(sectionMetaStyle)
			})
			// 工具卡片由注册表生成：新工具登记一条即出现，禁用项给出可见提示。
			for _, t := range tools {
				tool := t
				a.toolCard(tool)
			}
		})
		ui.Text("拖入文件即可打开；文件关联与工具都集中在一个轻量窗口里。").Style(hintStyle)
	})
}

func statTile(label, value string) {
	ui.Column().Style(statCardStyle).Children(func() {
		ui.Text(value).Style(statValue).Label(label + "值")
		ui.Text(label).Style(statLabel)
	})
}

// toolCard 是一行 Fluent 工具条目：左侧图标块、中间名称、右侧状态与箭头。
// 不显示堆砌的功能列表文案（Summary）。
func (a *AppState) toolCard(tool tools.Tool) {
	page := ToolPage(tool.ID)
	status := "打开"
	if !tool.Enabled {
		status = "未迁移"
	}
	ui.Button("").Label(tool.Name+"卡片").
		Style(toolCardStyle, s.When(func() bool { return !tool.Enabled }, s.Opacity(0.7))).
		OnClick(func() { a.SetPage(page) }).
		Children(func() {
			ui.Box().Style(toolIconBox).Children(func() {
				ui.Icon(iconForPage(page)).Style(toolIcon)
			})
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
				ui.Text(tool.Name).Style(toolName)
			})
			ui.Text(status).Style(rowStatus)
			ui.Icon(iconChevron).Style(chevronIcon)
		})
}

// handleFileDrop 接收拖入窗口的文件：按注册表找第一个能打开它的工具并打开。
// 同一批拖入多个文件时只打开首个可识别文件（图片查看器会按所在目录建立集合）。
func (a *AppState) handleFileDrop(files []string) {
	if a.onOpen == nil {
		return
	}
	for _, f := range files {
		if t, ok := a.tools.ByExtension(f); ok {
			a.onOpen(t.ID, f)
			return
		}
	}
}

// recent 渲染最近文件列表（点击直接打开）。
func (a *AppState) recent() {
	files := RecentSorted(a.cfg)
	ui.Column().Style(s.Of(s.Gap(20))).Children(func() {
		pageHeader("最近文件", "最近打开的图片，点击即可重新打开", "VLite · recent")
		if len(files) == 0 {
			ui.Column().Style(s.Of(cardStyle, s.Padding(32), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Icon(iconImages).Style(s.Of(s.Width(32), s.Height(32), s.TextColor(cMuted)))
				ui.Text("还没有最近文件").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
				ui.Text("用图片查看器打开一张图片吧。").Style(hintStyle)
			})
			return
		}
		ui.Column().Style(s.Of(s.Gap(6))).Children(func() {
			for _, f := range files {
				a.recentRow(f)
			}
		})
	})
}

// recentRow 是一行可点击打开的最近文件，最近页与工具页共用。
func (a *AppState) recentRow(path string) {
	label := core.DisplayPath(path)
	name := filepath.Base(path)
	dir := filepath.Dir(path)
	ui.Button("").Label(label).Style(fileRowStyle).OnClick(func() {
		if a.onOpen == nil {
			return
		}
		// 按扩展名找工具：新工具登记扩展名后，最近文件自动走正确 opener。
		toolID := ""
		if t, ok := a.tools.ByExtension(path); ok {
			toolID = t.ID
		}
		a.onOpen(toolID, path)
	}).Children(func() {
		ui.Icon(iconFile).Style(fileRowIcon)
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))).Children(func() {
			ui.Text(name).Style(s.Of(s.FontSize(14), s.TextColor(cText), s.SingleLine(true)))
			ui.Text(dir).Style(s.Of(s.FontSize(12), s.TextColor(cMuted), s.SingleLine(true)))
		})
		ui.Icon(iconChevron).Style(chevronIcon)
	})
}

// recentForTool 返回该工具能打开的最近文件（保持最近顺序，最多 limit 条）。
func (a *AppState) recentForTool(t tools.Tool, limit int) []string {
	var out []string
	for _, f := range RecentSorted(a.cfg) {
		if t.CanOpen(f) {
			out = append(out, f)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out
}

// toolPage 是通用工具页：页签条 + 页签内容，全部由注册表条目自描述。
// 页内不再重复显示工具名（侧栏已标出当前工具）；快捷键、文件关联与设置
// 都在工具自己的页签里，不进系统设置。
func (a *AppState) toolPage(t tools.Tool) {
	ui.Column().Style(s.Of(s.Gap(18))).Children(func() {
		a.toolTabBar(t)
		// 按页签重建内容；页签属于窗口内临时状态，不写盘。
		ui.DynamicOn(func() ToolTab { return a.effectiveToolTab(t) }, func(tab ToolTab) {
			switch tab {
			case ToolTabShortcuts:
				a.toolShortcutsTab(t)
			case ToolTabIntegration:
				a.toolIntegrationTab(t)
			case ToolTabSettings:
				a.toolSettingsTab(t)
			default:
				a.toolEntryTab(t)
			}
		})
	})
}

// effectiveToolTab 返回当前工具实际展示的页签：工具没有设置项时
// 「设置」页签不出现，残留的 ToolTabSettings 回落到入口页。
func (a *AppState) effectiveToolTab(t tools.Tool) ToolTab {
	tab := a.ToolTab.Get()
	if tab == ToolTabSettings && !a.toolHasSettings(t) {
		return ToolTabEntry
	}
	if tab == ToolTabIntegration && !a.toolHasExtensions(t) {
		return ToolTabEntry
	}
	return tab
}

// toolHasExtensions 判断工具是否声明了文件关联（剪贴板等系统能力没有扩展名）。
func (a *AppState) toolHasExtensions(t tools.Tool) bool {
	return len(t.Extensions) > 0
}

// toolHasSettings 判断工具是否声明了设置项（工具切片自描述，底座不认识具体工具）。
func (a *AppState) toolHasSettings(t tools.Tool) bool {
	return t.Settings != nil && len(t.Settings(a.cfg)) > 0
}

// toolTabBar 是工具页内的 Fluent/WinUI 下划线式页签条：底部一条 1px 分隔线，
// 选中项用主文字色 + 2px 圆角强调色下划线，未选中项用次要文字色。
// 页签角色用 RoleTabList/RoleTab + Checked 暴露给辅助技术（RoleTab 的选中态读 Selected）。
func (a *AppState) toolTabBar(t tools.Tool) {
	type tabItem struct {
		tab   ToolTab
		label string
		icon  *ui.SVG
	}
	tabs := []tabItem{
		{ToolTabEntry, "入口", iconFolder},
		{ToolTabShortcuts, "快捷键", iconKeys},
	}
	if a.toolHasExtensions(t) {
		tabs = append(tabs, tabItem{ToolTabIntegration, "文件关联", iconIntegration})
	}
	if a.toolHasSettings(t) {
		tabs = append(tabs, tabItem{ToolTabSettings, "设置", iconSettings})
	}
	ui.Row().Style(tabBarStyle).Role(ui.RoleTabList).Children(func() {
		for _, item := range tabs {
			tab := item.tab
			active := func() bool { return a.effectiveToolTab(t) == tab }
			ic := item.icon
			ui.Button("").Label(item.label).Role(ui.RoleTab).Checked(active).
				Style(tabItemStyle, s.When(active, tabItemActive)).
				OnClick(func() { a.ToolTab.Set(tab) }).
				Children(func() {
					ui.Row().Style(tabItemRowStyle).Children(func() {
						ui.Icon(ic).Style(s.Of(s.Width(15), s.Height(15), s.NoShrink(true)))
						ui.Text(item.label).Style(tabLabelStyle)
					})
					ui.Box().Style(tabUnderline, s.When(active, tabUnderlineOn))
				})
		}
	})
}

// toolEntryTab 是入口页签：选择文件按钮 + 该工具能打开的最近文件。
func (a *AppState) toolEntryTab(t tools.Tool) {
	if !t.Enabled {
		ui.Column().Style(s.Of(cardStyle, s.Gap(12))).Children(func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
				ui.Icon(iconInfo).Style(s.Of(s.Width(18), s.Height(18), s.TextColor(s.Palette.Warning)))
				ui.Textf("%s 尚未迁移到 Go 版", t.Name).Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
			})
			extRow(t.Extensions)
		})
		return
	}
	ui.Column().Style(s.Of(s.Gap(20))).Children(func() {
		if !a.toolHasExtensions(t) {
			ui.Column().Style(s.Of(cardStyle, s.Gap(12))).Children(func() {
				ui.Text("打开" + t.Name).Style(sectionTitleStyle)
				ui.Text("实时记录复制过的文本、链接、文件与图片，可随时搜索并复制回系统剪贴板。").Style(sectionMetaStyle)
				ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
					ui.PrimaryButton("打开" + t.Name).Label("打开" + t.Name).
						OnClick(func() {
							if a.onOpen != nil {
								a.onOpen(t.ID, "")
							}
						})
				})
			})
			return
		}
		ui.Column().Style(s.Of(cardStyle, s.Gap(12))).Children(func() {
			ui.Text("可打开的类型").Style(sectionTitleStyle)
			extRow(t.Extensions)
			ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
				ui.PrimaryButton("选择文件打开…").Label("选择文件").
					OnClick(func() { a.pickAndOpen(t.ID) })
			})
		})
		if recent := a.recentForTool(t, 5); len(recent) > 0 {
			ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center))).Children(func() {
					ui.Text("最近打开的文件").Style(sectionTitleStyle)
					ui.Spacer()
					ui.Textf("%d 个", len(recent)).Style(sectionMetaStyle)
				})
				ui.Column().Style(s.Of(s.Gap(6))).Children(func() {
					for _, f := range recent {
						a.recentRow(f)
					}
				})
			})
		}
	})
}

// toolShortcutsTab 是快捷键页签：表来自工具 descriptor 自描述，底座只渲染。
func (a *AppState) toolShortcutsTab(t tools.Tool) {
	ui.Column().Style(s.Of(s.Gap(12))).Children(func() {
		ui.Column().Style(s.Of(cardStyle, s.Gap(8))).Children(func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(t.Name + " 快捷键").Style(sectionTitleStyle)
				ui.Spacer()
				ui.Text("这一套只在该工具窗口里生效").Style(hintStyle)
			})
			if len(t.Shortcuts) == 0 {
				ui.Text("这个工具没有可配置的快捷键。").Style(hintStyle)
			} else {
				for _, sc := range t.Shortcuts {
					a.shortcutRow(t, sc)
				}
			}
		})
		ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Button("恢复默认键位").Label("恢复默认键位").OnClick(func() {
				a.cfg = Reset(a.cfg, ResetShortcuts)
				_ = a.Save()
			})
		})
	})
}

// shortcutRow 渲染一条可录制的快捷键：显示当前生效键位 + 「改」按钮。
// 点「改」后进入录制态，一个聚焦的 Box 用 OnKey 捕获任意键（含裸键），
// 转成 chord 写回 Config.shortcut_overrides["<tool>.<action>"]。
func (a *AppState) shortcutRow(t tools.Tool, sc tools.ShortcutDef) {
	key := ScopeKey(t.ID, sc.Action)
	recording := func() bool { return a.RecordingKey.Get() == key }

	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(sc.Label).Style(s.Of(s.FontSize(13), s.TextColor(cText)))
		})
		recorder := ui.Box().Style(s.Dynamic(func() s.Attr {
			if recording() {
				return s.Of(chipStyle, s.BorderColor(cAccent), s.Background(cAccentSoft))
			}
			return chipStyle
		})).Focusable().OnKey(func(e ui.KeyEvent) bool {
			if !recording() {
				return false
			}
			if e.Key == ui.KeyEscape {
				a.RecordingKey.Set("")
				return true
			}
			chord := ChordFromKeyEvent(e)
			if chord == "" {
				return true
			}
			// 冲突检查：同作用域其它动作不能占用同一 chord
			for _, other := range t.Shortcuts {
				if other.Action == sc.Action {
					continue
				}
				ok := a.cfg.ShortcutOverrides[ScopeKey(t.ID, other.Action)]
				if ok == "" {
					ok = strings.Split(other.Keys, "|")[0]
				}
				if ok == chord {
					a.RecordingKey.Set("")
					return true
				}
			}
			if a.cfg.ShortcutOverrides == nil {
				a.cfg.ShortcutOverrides = map[string]string{}
			}
			a.cfg.ShortcutOverrides[key] = chord
			_ = a.Save()
			a.RecordingKey.Set("")
			return true
		}).Children(func() {
			ui.Text(func() string {
				if recording() {
					return "按下按键…"
				}
				return tools.PrettyKeys(a.currentChord(t, sc))
			})
		}).OnClick(func() {
			if recording() {
				a.RecordingKey.Set("")
			} else {
				a.RecordingKey.Set(key)
			}
		})
		ui.Button("改").Label("修改 " + sc.Label).OnClick(func() {
			if recording() {
				a.RecordingKey.Set("")
			} else {
				a.RecordingKey.Set(key)
			}
		})
		// 进入录制态时把键盘焦点交给 recorder，否则 OnKey 收不到按键。
		ui.Effect(func() {
			if recording() {
				recorder.Focus()
			}
		})
	})
}

// currentChord 返回某动作当前生效的 chord（覆盖值或默认第一个）。
func (a *AppState) currentChord(t tools.Tool, sc tools.ShortcutDef) string {
	if v := a.cfg.ShortcutOverrides[ScopeKey(t.ID, sc.Action)]; v != "" {
		return v
	}
	return strings.Split(sc.Keys, "|")[0]
}

// ScopeKey 生成作用域化的快捷键配置键（与 domain.Scope 一致）。
func ScopeKey(toolID, action string) string { return toolID + "." + action }

// toolIntegrationTab 是文件关联页签：上面是「自己设置文件关联」操作卡
// （注册 / 一键设为默认 / 移除注册），下面列出本工具支持的文件类型及真实关联状态。
// 每个工具只看自己声明的类型，图片与视频互不串台。
func (a *AppState) toolIntegrationTab(t tools.Tool) {
	rows := a.assocRows(t)
	ours := 0
	for _, r := range rows {
		if r.IsOurs() {
			ours++
		}
	}
	ui.Column().Style(s.Of(s.Gap(20))).Children(func() {
		if !t.Enabled {
			ui.Column().Style(s.Of(cardStyle, s.Gap(8))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Icon(iconInfo).Style(infoIcon)
					ui.Text("文件关联暂未开放").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
				})
				ui.Text(t.Name + " 尚未迁移到 Go 版，暂不接管这些类型，系统里的现有默认程序不会被改动。").Style(hintStyle)
			})
		} else {
			a.assocActionCard(t)
		}
		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Row().Style(s.Of(s.Align(s.Center))).Children(func() {
				ui.Text("支持的文件类型").Style(sectionTitleStyle)
				ui.Spacer()
				ui.Textf("%d / %d 已关联", ours, len(rows)).Style(sectionMetaStyle)
			})
			ui.Column().Style(settingsCardStyle).Children(func() {
				for i, r := range rows {
					if i > 0 {
						ui.Divider()
					}
					a.assocRow(t.ID, r)
				}
			})
		})
	})
}

// assocActionCard 是文件关联页签顶部的操作卡：注册 / 一键设为默认 / 移除注册。
// 横向布局：左侧标题与说明，右侧操作按钮（窄窗时按钮换行）。
func (a *AppState) assocActionCard(t tools.Tool) {
	ui.Column().Style(settingsCardStyle).Children(func() {
		ui.Row().Style(s.Of(settingRowStyle, s.Gap(16), s.Wrap(true))).Children(func() {
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(220), s.Gap(4))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Icon(iconInfo).Style(infoIcon)
					ui.Text("自己设置文件关联").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
				})
				ui.Text("注册后，这些类型的「打开方式」里会出现 VLite，并立即设为默认程序；「一键全部设为默认」会把本工具的类型全部切到 VLite。").Style(settingDesc)
			})
			if a.onAssoc != nil {
				ui.Row().Style(s.Of(s.Gap(8), s.Wrap(true), s.NoShrink(true))).Children(func() {
					ui.PrimaryButton("注册文件关联").Label("注册文件关联").OnClick(func() {
						a.onAssoc(t.ID, "register")
						a.Refresh.Update(func(v int) int { return v + 1 })
					})
					ui.Button("一键全部设为默认").Label("一键全部设为默认").OnClick(func() {
						a.onAssoc(t.ID, "set-default")
						a.Refresh.Update(func(v int) int { return v + 1 })
					})
					ui.Button("移除注册").Label("移除注册").Style(s.TextColor(s.Palette.Danger)).
						OnClick(func() {
							a.ConfirmUninstall.Set(t.ID)
							a.Refresh.Update(func(v int) int { return v + 1 })
						})
				})
			}
		})
		// 移除注册的二次确认：删掉本工具的 ProgID 注册，恢复系统默认。
		ui.DynamicOn(a.ConfirmUninstall.Get, func(id string) {
			if id != t.ID {
				return
			}
			ui.Divider()
			ui.Column().Style(s.Of(settingRowStyle, s.Gap(10))).Children(func() {
				ui.Text("确定移除「" + t.Name + "」的文件关联注册？").Style(s.Of(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Danger)))
				ui.Text("会删掉本工具的注册并尝试还原被接管类型的默认程序；不影响其它工具。").Style(hintStyle)
				ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
					ui.Button("取消").Label("取消移除注册").OnClick(func() {
						a.ConfirmUninstall.Set("")
						a.Refresh.Update(func(v int) int { return v + 1 })
					})
					ui.Button("确认移除").Label("确认移除注册").Style(s.TextColor(s.Palette.Danger)).OnClick(func() {
						a.onAssoc(t.ID, "unregister")
						a.ConfirmUninstall.Set("")
						a.Refresh.Update(func(v int) int { return v + 1 })
					})
				})
			})
		})
	})
}

// assocRows 取得本工具声明的每个扩展名的真实状态；宿主没注入时退回配置缓存。
// 宿主注入的是所有工具的总表，必须按本工具过滤，否则视频页签会显示图片的类型。
func (a *AppState) assocRows(t tools.Tool) []AssocRow {
	if a.assocStatus != nil {
		want := map[string]bool{}
		for _, ext := range t.Extensions {
			want[strings.TrimPrefix(strings.ToLower(ext), ".")] = true
		}
		var rows []AssocRow
		for _, r := range a.assocStatus() {
			if want[r.Ext] {
				rows = append(rows, r)
			}
		}
		return rows
	}
	var rows []AssocRow
	for _, ext := range t.Extensions {
		e := strings.TrimPrefix(strings.ToLower(ext), ".")
		rows = append(rows, AssocRow{Ext: e, ProgID: t.ProgID, DefaultProg: a.cfg.AssocBackup["."+e]})
	}
	return rows
}

// assocRow 渲染一个扩展名的关联状态与操作入口。
// 行内：状态点 + 扩展名 + 关联状态（当前默认程序） + 还原/设置按钮。
func (a *AppState) assocRow(toolID string, r AssocRow) {
	status := "未关联"
	statusColor := cMuted
	if r.IsOurs() {
		status = "已关联"
		statusColor = s.Palette.Success
	} else if r.HasUserChoice || r.DefaultProg != "" {
		status = "被其它程序占用"
		statusColor = s.Palette.Warning
	}
	current := ""
	if r.HasUserChoice && !r.IsOurs() {
		current = r.UserChoice
	} else if r.DefaultProg != "" && !r.IsOurs() {
		current = r.DefaultProg
	}
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Box().Style(s.Of(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(statusColor)))
		ui.Text("." + r.Ext).Style(s.Of(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(cText), s.Width(64), s.NoShrink(true)))
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(status).Style(s.Of(s.FontSize(13), s.TextColor(statusColor)))
			if current != "" {
				ui.Text("当前默认：" + current).Style(s.Of(s.FontSize(12), s.TextColor(cMuted), s.SingleLine(true)))
			}
		})
		if a.onAssoc != nil {
			// 已由本工具接管时给「还原」入口：把默认程序还原成接管前的程序。
			if r.IsOurs() {
				ui.Button("还原").Label("还原 " + r.Ext + " 的默认程序").Style(smallBtn).
					OnClick(func() {
						a.onAssoc(toolID, "restore:."+r.Ext)
						a.Refresh.Update(func(v int) int { return v + 1 })
					})
			}
			ui.Button("设置").Label("设置 " + r.Ext + " 的打开方式").Style(smallBtn).
				OnClick(func() { a.onAssoc(toolID, "open-type:"+r.Ext) })
		}
	})
}

// extRow 把扩展名渲染成一组换行的小标签。
func extRow(exts []string) {
	ui.Row().Style(s.Of(s.Wrap(true), s.Gap(6))).Children(func() {
		for _, ext := range exts {
			ui.Text(ext).Style(chipStyle)
		}
	})
}

// settings 渲染外观 / 窗口 / 启动 / 更新 / 主界面快捷键 / 维护 / 关于分区，全部使用 Fluent 设置行与开关。
// 各工具自己的设置（如图片查看器的偏好）在对应工具页的「设置」页签里，不进系统设置。
func (a *AppState) settings() {
	ui.Column().Style(s.Of(s.Gap(20))).Children(func() {
		pageHeader("设置", "外观、启动与维护", "VLite · settings")

		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Text("外观").Style(sectionTitleStyle)
			ui.Column().Style(settingsCardStyle).Children(func() {
				ui.Row().Style(settingRowStyle).Children(func() {
					ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
						ui.Text("主题").Style(settingTitle)
						ui.Textf("当前：%s", a.Theme).Style(settingDesc)
					})
					a.themeToggle()
				})
			})
		})

		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Text("窗口").Style(sectionTitleStyle)
			ui.Column().Style(settingsCardStyle).Children(func() {
				a.switchRow("close_to_tray", "关闭主窗口时隐藏到托盘", "开启：点主窗口的关闭按钮会隐藏到托盘继续运行；关闭：点关闭按钮直接退出 VLite（托盘与剪贴板后台监听一并退出）。", a.cfg.CloseToTray)
			})
		})

		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Text("启动").Style(sectionTitleStyle)
			ui.Column().Style(settingsCardStyle).Children(func() {
				a.switchRow("check_associations", "启动时检查文件关联", "打开应用时只读检查已声明类型的接管状态，写入日志", a.cfg.CheckAssociations)
				ui.Divider()
				a.switchRow("aggressive_default", "自动接管默认程序", "保留项：Windows 不允许程序代改用户默认程序，接管需在工具页确认；此项仅作旧配置兼容", a.cfg.AggressiveDefault)
			})
		})

		a.updateSection()

		// 主界面快捷键分区：host 作用域，独立于各工具窗口的键位表。
		// F1 通过 HostSection 信号直达这里，ui.DynamicOn 的 key 含分区信号以定位渲染。
		ui.DynamicOn(func() HostSection { return a.HostSection.Get() }, func(sec HostSection) {
			a.hostShortcutsSection()
		})

		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Text("维护").Style(sectionTitleStyle)
			ui.Column().Style(settingsCardStyle).Children(func() {
				a.actionRow("清空最近文件", "移除所有最近打开记录", "清空", func() {
					a.cfg = Reset(a.cfg, ResetRecents)
				})
				// 快捷键重置已移到各工具页的「快捷键」页签里，不在系统设置里。
			})
		})

		ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
			ui.Text("关于").Style(sectionTitleStyle)
			ui.Column().Style(settingsCardStyle).Children(func() {
				ui.Row().Style(settingRowStyle).Children(func() {
					ui.Box().Style(brandMark).Children(func() {
						ui.Icon(iconLogo).Style(brandIcon)
					})
					ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
						ui.Text("VLite").Style(settingTitle)
						ui.Text("Windows 11 Fluent · Go / MyGo").Style(settingDesc)
					})
					ui.Text(core.DisplayVersion()).Style(chipStyle).Label("关于版本")
				})
			})
		})
	})
}

// hostShortcutsSection 渲染设置页的「主界面快捷键」分区（对齐 Rust render_settings_host）。
// 页面切换键位按 NavGroups 展开顺序动态生成，随启用工具变化。
func (a *AppState) hostShortcutsSection() {
	defs := HostShortcuts(a.tools)
	highlight := a.HostSection.Get() == HostSectionHost
	ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
		ui.Text("主界面快捷键").Style(sectionTitleStyle)
		ui.Column().Style(settingsCardStyle, s.When(highlight, s.BorderColor(cAccent))).Children(func() {
			ui.Row().Style(s.Of(settingRowStyle, s.Gap(8))).Children(func() {
				ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
					ui.Text("主界面快捷键").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(cText)))
					ui.Text("这一套只在主窗口里生效。图片查看器有它自己的键位，两处互不影响——同一个 T 在查看器里是缩略图条，在这里可以什么都不是。").Style(settingDesc)
				})
			})
			ui.Divider()
			for _, def := range defs {
				a.hostShortcutRow(def)
			}
			ui.Divider()
			ui.Row().Style(settingRowStyle).Children(func() {
				ui.Text("点「改」后按下新键即生效；同一个功能内不能重复。").Style(hintStyle)
				ui.Spacer()
				ui.Button("恢复默认键位").Label("恢复主界面默认键位").OnClick(func() {
					if a.cfg.ClearScopeOverrides(hostScope) > 0 {
						_ = a.Save()
					}
					a.RecordingKey.Set("")
					a.Refresh.Update(func(v int) int { return v + 1 })
				})
			})
		})
	})
}

// hostShortcutRow 渲染一条 host 作用域的可录制快捷键：显示当前生效键位 + 「改」按钮。
// 复用工具页录制器的 Focusable Box + OnKey + ChordFromKeyEvent 模式，
// 但配置键走 "host.<action>"，冲突检查也只限 host 作用域。
func (a *AppState) hostShortcutRow(def tools.ShortcutDef) {
	key := ScopeKey(hostScope, def.Action)
	recording := func() bool { return a.RecordingKey.Get() == key }

	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(def.Label).Style(s.Of(s.FontSize(13), s.TextColor(cText)))
		})
		recorder := ui.Box().Style(s.Dynamic(func() s.Attr {
			if recording() {
				return s.Of(chipStyle, s.BorderColor(cAccent), s.Background(cAccentSoft))
			}
			return chipStyle
		})).Focusable().OnKey(func(e ui.KeyEvent) bool {
			if !recording() {
				return false
			}
			chord := ChordFromKeyEvent(e)
			if chord == "escape" {
				a.RecordingKey.Set("")
				a.showHostMessage("已取消修改。")
				return true
			}
			res := ApplyHostCapture(&a.cfg, a.tools, def.Action, chord)
			if res.Conflict != "" {
				a.showHostMessage(tools.PrettyKeys(res.Chord) + " 已被「" + res.Conflict + "」占用（同一个功能里不能重复），换一个键。")
				return true
			}
			if !res.OK {
				return true
			}
			_ = a.Save()
			a.RecordingKey.Set("")
			a.Refresh.Update(func(v int) int { return v + 1 })
			a.showHostMessage("「" + def.Label + "」已改为 " + tools.PrettyKeys(res.Chord) + "（只影响这一个功能）。")
			return true
		}).Children(func() {
			ui.Text(func() string {
				if recording() {
					return "按下按键…"
				}
				return tools.PrettyKeys(HostKeysWith(a.cfg, def))
			})
		}).OnClick(func() {
			if recording() {
				a.RecordingKey.Set("")
			} else {
				a.RecordingKey.Set(key)
			}
		})
		ui.Button("改").Label("修改 " + def.Label).OnClick(func() {
			if recording() {
				a.RecordingKey.Set("")
			} else {
				a.RecordingKey.Set(key)
			}
		})
		// 进入录制态时把键盘焦点交给 recorder，否则 OnKey 收不到按键，
		// 且 F1/F5/Ctrl+1 会在 ui.Shortcut 之前被这里消费。
		ui.Effect(func() {
			if recording() {
				recorder.Focus()
			}
		})
	})
}

// toolSettingsTab 是工具自己的设置页签：行由工具切片经 descriptor.Settings
// 自描述（tools.SettingDef），底座只按通用契约渲染，不 import 任何工具切片。
func (a *AppState) toolSettingsTab(t tools.Tool) {
	if t.Settings == nil {
		ui.Text("这个工具没有可调整的设置。").Style(hintStyle)
		return
	}
	settings := t.Settings(a.cfg)
	if len(settings) == 0 {
		ui.Text("这个工具没有可调整的设置。").Style(hintStyle)
		return
	}
	ui.Column().Style(settingsCardStyle).Children(func() {
		for i, st := range settings {
			if i > 0 {
				ui.Divider()
			}
			a.settingRow(t.ID, st)
		}
	})
}

// settingRow 渲染一条工具自描述设置行（开关 / 数值步进器 / 动作按钮 / 纯说明）。
// 回调直接改 a.cfg 并立即落盘，保证离开页面后配置仍是最新值。
// 开关用 OnChange 而不是 OnClick：SwitchBase 的点击已把信号翻好，OnClick 会覆盖它。
func (a *AppState) settingRow(toolID string, st tools.SettingDef) {
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(st.Label).Style(settingTitle)
			if st.Desc != "" {
				ui.Text(st.Desc).Style(settingDesc)
			}
		})
		switch st.Kind {
		case "note":
			// 纯说明行：用于诚实标注后端暂不支持的能力，不提供假控件。
		case "action":
			if st.OnAction != nil {
				label := st.ActionLabel
				if label == "" {
					label = "重置"
				}
				ui.Button(label).Label(st.Label).OnClick(func() {
					st.OnAction(&a.cfg)
					if st.ResetWindowGeometry {
						ClearToolGeometry(toolID)
					}
					_ = a.Save()
					a.Refresh.Update(func(v int) int { return v + 1 })
				})
			}
		case "number":
			if st.OnNumber != nil {
				// 用信号保存当前值：点击 ± 时基于最新值计算，文本也随信号刷新。
				// 直接用闭包捕获的 st.Number 会导致连点每次都从同一个旧值起算、界面不更新。
				cur := ui.NewSignal(st.Number)
				stepSize := st.Step
				if stepSize <= 0 {
					stepSize = 1
				}
				step := func(delta float64) {
					v := cur.Get() + delta
					if v < st.Min {
						v = st.Min
					} else if v > st.Max {
						v = st.Max
					}
					cur.Set(v)
					st.OnNumber(&a.cfg, v)
					_ = a.Save()
				}
				ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center))).Children(func() {
					ui.Button("−").Label(st.Label + " 减小").Style(segmentBtnStyle).OnClick(func() { step(-stepSize) })
					ui.Textf("%.0f", cur).Style(s.Of(s.FontSize(12), s.TextColor(cText), s.MinWidth(32), s.TextAlign(s.Center)))
					ui.Button("+").Label(st.Label + " 增大").Style(segmentBtnStyle).OnClick(func() { step(stepSize) })
				})
			}
		default:
			if st.OnBool != nil {
				v := ui.NewSignal(st.Bool)
				ui.Switch(v, "").Label(st.Label).OnChange(func() {
					st.OnBool(&a.cfg, v.Get())
					_ = a.Save()
				})
			}
		}
	})
}

// themeToggle 是浅色/深色分段按钮。当前主题文本绑定 a.Theme 信号，
// 切换后立即更新，不在视图里读静态 cfg。
func (a *AppState) themeToggle() {
	ui.Row().Style(segmentWrapStyle).Children(func() {
		ui.Button("浅色").Label("浅色主题").
			Style(segmentBtnStyle, s.When(func() bool { return a.Theme.Get() != core.ThemeDark }, segmentBtnActive)).
			OnClick(func() { a.ApplyTheme(core.ThemeLight) })
		ui.Button("深色").Label("深色主题").
			Style(segmentBtnStyle, s.When(func() bool { return a.Theme.Get() == core.ThemeDark }, segmentBtnActive)).
			OnClick(func() { a.ApplyTheme(core.ThemeDark) })
	})
}

// switchRow 是一个带持久化语义的 Fluent 开关行。
// 切换时显式写回配置并立即落盘；不再用 ui.Effect 在视图构建时写 cfg——
// 那样每次重建页面都会重置，且改动要等到退出才落盘。
// 用 OnChange 而不是 OnClick：SwitchBase 的点击已把信号翻好，OnClick 会覆盖它导致值不变。
func (a *AppState) switchRow(key, label, desc string, initial bool) {
	v := ui.NewSignal(initial)
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(label).Style(settingTitle)
			ui.Text(desc).Style(settingDesc)
		})
		ui.Switch(v, "").Label(label).OnChange(func() {
			a.cfg = SetToggle(a.cfg, key, v.Get())
			_ = a.Save()
		})
	})
}

// actionRow 是带说明与右侧按钮的设置行。
func (a *AppState) actionRow(title, desc, action string, onClick func()) {
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(title).Style(settingTitle)
			ui.Text(desc).Style(settingDesc)
		})
		ui.Button(action).Label(title).OnClick(onClick)
	})
}

// pickAndOpen 按工具弹出系统文件选择框。回调由宿主注入（MyGo 的 Dialog.Open）。
// 没有注入回调时退回该工具能打开的最近文件第一张，保证无窗口测试有确定行为。
func (a *AppState) pickAndOpen(toolID string) {
	if a.onPick != nil {
		a.onPick(toolID)
		return
	}
	for _, f := range RecentSorted(a.cfg) {
		if t, ok := a.tools.ByID(toolID); ok && t.CanOpen(f) {
			a.onOpen(toolID, f)
			return
		}
	}
}

// Save 把当前配置写回磁盘（宿主在退出时调用）。
func (a *AppState) Save() error {
	a.cfg.LastPage = string(a.Page.Get())
	a.cfg.Theme = a.Theme.Get()
	if a.saveHandler != nil {
		if err := a.saveHandler(a.cfg); err != nil {
			return err
		}
	} else if err := a.cfg.SaveTo(ConfigPath()); err != nil {
		return err
	}
	if a.onAfterSave != nil {
		a.onAfterSave(a.cfg)
	}
	return nil
}

// RecentPathExists 供 UI 判断最近文件是否仍存在（过滤失效项）。
// 是否「可打开」由注册表判定，底座不认识任何具体工具的扩展名。
func RecentPathExists(path string, tools *tools.Registry) bool {
	if path == "" || tools == nil || !tools.CanOpen(path) {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
