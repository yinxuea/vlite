// 组合根：单实例、CLI 路由、配置落盘、底座开窗。
// 具体工具的元数据与 opener 都在 internal/tools/<工具> 切片里，这里只装配。
package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/shell"
	"github.com/yinxuea/vlite-go/internal/storage"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard"
	clipboardstore "github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	"github.com/yinxuea/vlite-go/internal/ui/dialog"
	"github.com/yinxuea/vlite-go/internal/update"
)

const (
	shellW = 1040
	shellH = 720
	viewW  = 1040
	viewH  = 720

	// shellTitleBarH 是 Fluent 标题栏高度；系统窗口按钮居中于这条带内。
	shellTitleBarH = 32
)

var (
	registry = buildRegistry()
	openers  = buildOpeners()

	// shellState 承载底座配置；退出时由 OnWillQuit 统一落盘。
	shellState *shell.AppState
	// shellWindow 用于在退出时补记底座几何（Quit 路径不触发 OnClose）。
	shellWindow *mygo.Window
	shellGeo    *shell.GeometryStore

	// openByToolFn 延迟绑定 openByTool，供工具 opener 在运行时换片用，
	// 避免包级初始化时 openers ↔ openByTool 的循环依赖。
	openByToolFn    func(string, string)
	openQuickPickFn func()

	// appStore 是统一 SQLite 存储（配置、几何、剪贴板历史/图片密钥）。
	appStore *storage.Store
)

func main() {
	openByToolFn = openByTool
	openQuickPickFn = openQuickPick

	// 自动更新的助手进程：等待旧版本退出 → 替换 exe → 启动新版本。
	// 必须在热重载、单实例锁与正常启动流程之前处理，否则助手会抢占主实例锁或打开底座。
	if req, ok := update.ParseHelperArgs(os.Args[1:]); ok {
		os.Exit(runUpdateHelper(req))
	}

	// 旧版把配置 / 数据 / 日志 / 几何写在 exe 同级目录；启动时先搬到统一数据目录。
	migrated := shell.MigrateLegacyData()
	// 日志落到统一数据目录的 vlite.log：单文件、增量追加、超 20MB 清理。
	// 必须在所有可能写日志的代码之前初始化。
	_ = core.InitLog(shell.DataDir())
	defer core.CloseLog()
	core.Info("VLite 启动，数据目录=%s 日志=%s", shell.DataDir(), core.LogPath(shell.DataDir()))
	if migrated > 0 {
		core.Info("已迁移 %d 项旧版运行目录数据到 %s", migrated, shell.DataDir())
	}

	// dev 构建下：监督进程在此接管（监听源码→重建→重启），应用子进程直接跳过。
	maybeRunHotReload(os.Args[1:])

	// 固定应用名：MyGo 的单实例锁 key 由「exe 版本资源里的 MyGoIdentifier + App.Name()」
	// 组成。把名字钉死为 VLite，配合 vlite_resources.syso 里的 MyGoIdentifier，
	// 才能让 mygo build / 纯 go build / dev 构建共用同一把锁；否则底座在托盘里时
	// 双击图片会另起一个进程，而不是把打开请求转发给已有实例。
	mygo.App.SetName("VLite")

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// 文件关联声明的扩展名从注册表来，不手写。
	mygo.App.SetOpenFileExtensions(registry.OpenFileExtensions()...)

	st, err := storage.Open(shell.DataDir())
	if err != nil {
		core.Error("打开 SQLite 数据库失败: %v", err)
		return
	}
	appStore = st
	storage.SetDefault(st)
	defer st.Close()
	// 清理上一次自动更新留下的旧 exe 备份与临时更新目录（助手可能仍在退出，删不掉的留到下次）。
	if exe, err := os.Executable(); err == nil {
		if abs, err := filepath.Abs(exe); err == nil {
			update.CleanupArtifacts(update.UpdatesDir(), abs)
		}
	}
	shell.SetGeometryBackend(
		func() ([]byte, error) { return st.GetSetting(storage.GeometryKey) },
		func(data []byte) error { return st.SetSetting(storage.GeometryKey, data) },
	)

	cfg, err := st.LoadConfig()
	if err != nil {
		core.Warn("读取 SQLite 配置失败，使用默认配置: %v", err)
		cfg = core.DefaultConfig()
	}
	// 旧 config.json 里的剪贴板历史 / 旧 data 文件迁移到 SQLite。
	clipboardstore.SetDataDir(shell.DataDir())
	if clipboardstore.Migrate(&cfg, shell.DataDir()) {
		if err := saveConfig(cfg); err != nil {
			core.Error("迁移剪贴板历史后保存配置失败: %v", err)
		} else {
			core.Info("已把剪贴板历史迁移到加密 SQLite 数据库")
		}
	}
	// 把旧版平铺在配置顶层的查看器偏好一次性迁进 tool_data["images"]。
	if domain.MigratePrefs(&cfg) {
		_ = saveConfig(cfg)
	}
	// 发布版首次启动：静默注册已启用工具的文件关联并设为默认（只写 HKCU，
	// 不弹 UAC、不经过 cmd.exe、不闪控制台窗口）。之后启动只读检查，不重复改写。
	autoRegisterAssociations(&cfg)
	applyTheme(cfg.Theme)
	// 启动时按配置检查文件关联状态：只读查询，记录哪些已接管/未接管。
	if cfg.CheckAssociations {
		checkAssociationsOnStartup()
	}
	shellState = shell.NewAppState(cfg, registry, openByTool, pickByTool, mygo.App.Quit)
	shellState.SetSaveHandler(saveConfig)
	shellState.SetThemeHandler(applyTheme)
	shellState.SetAssocHandler(handleAssoc)
	shellState.SetAssocStatus(assocStatus)
	shellState.SetHostActionHandler(handleHostAction)
	shellState.SetAfterSaveHandler(func(cfg core.ConfigWithLegacy) {
		_ = clipboard.SyncGlobalHotkey(cfg, triggerQuickPick)
	})
	shellState.SetUpdateHandler(
		func() { startUpdateCheck(true) },
		triggerUpdateDownload,
		triggerUpdateInstall,
	)

	// 托盘常驻后，用户点主窗口 × 只是隐藏到托盘；只有真正退出
	// （托盘菜单 / App.Quit / 系统注销关机）才允许关闭窗口。
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) { quitting = true })
	mygo.App.OnQuitCanceled(func() {
		quitting = false
		cancelPendingUpdateInstall()
	})

	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		if err := shellState.Save(); err != nil {
			core.Error("保存配置失败: %v", err)
		}
		// App.Quit 路径不触发窗口 OnClose，这里补记底座几何。
		if shellWindow != nil && shellGeo != nil {
			shellGeo.Remember("vlite-shell", shellWindow)
		}
		if clipboardDaemon != nil {
			clipboardDaemon.Stop()
		}
		core.Info("VLite 退出")
	})

	initial := tools.ParseOpenArgsWith(registry, os.Args[1:])

	mygo.App.OnOpenFile(func(path string) {
		// 桌面/资源管理器点文件打开：若主窗口正最小化或隐藏在托盘，先恢复并置前主窗口，
		// 再打开查看器。窗口本来就可见时不动它，避免每次双击图片都把底座顶到最前。
		restoreShellForExternalOpen()
		t, ok := registry.ByExtension(path)
		if !ok {
			core.Warn("没有已启用工具能打开 %s", path)
			return
		}
		openByTool(t.ID, path)
	})

	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		req := tools.ParseOpenArgsWith(registry, args)
		if req.Disabled {
			core.Warn("打开请求被拒: %s", req.Reason)
			return
		}
		if req.Path != "" {
			// MyGo 在本回调之后还会把同一批参数经 deliverArgs→OnOpenFile 投递一遍；
			// 文件若会经那条路径到达，这里绝不能再 openByTool，否则一次打开请求
			// 会产生两个查看器窗口。只有 MyGo 不会投递的路径才在此兜底。
			p := req.Path
			if !filepath.IsAbs(p) && workingDir != "" {
				p = filepath.Join(workingDir, p)
			}
			if !fileWillReachOnOpenFile(registry, p) {
				restoreShellForExternalOpen()
				openByTool(req.Tool, p)
			}
			return
		}
		if req.Tool != "" {
			openByTool(req.Tool, "")
		}
	})

	autoStart := false
	for _, arg := range os.Args[1:] {
		if arg == "--autostart" {
			autoStart = true
			break
		}
	}

	mygo.App.WhenReady(func() {
		// 启动时静默检查更新（可在设置页关闭）：有新版本才提示，不自动下载或安装。
		startUpdateCheck(false)
		// 进程级剪贴板后台监听与系统托盘：关掉全部窗口仍持续记录，Alt+V 随时呼出。
		startClipboardDaemon()
		setupTray()
		mygo.App.OnWindowAllClosed(func() {})
		// 全局热键（默认 Alt+V）呼出置顶快选小窗；设置页改动后由 SetAfterSaveHandler 同步。
		_ = clipboard.SyncGlobalHotkey(shellState.Config(), triggerQuickPick)
		if initial.Disabled {
			core.Warn("打开请求被拒: %s", initial.Reason)
		}
		if initial.Path != "" && !initial.Disabled {
			// 文件参数由 MyGo 的 launchArgs→OnOpenFile 统一投递（见 OnOpenFile）；
			// 这里再 openByTool 一次会让一次双击开出两个查看器窗口。
			if !fileWillReachOnOpenFile(registry, initial.Path) {
				openByTool(initial.Tool, initial.Path)
			}
			return
		}
		if initial.Tool != "" && !initial.Disabled {
			// 无文件的纯工具入口（clipboard / --open=clipboard 等）不经 OnOpenFile。
			openByTool(initial.Tool, "")
			return
		}
		if autoStart {
			return // 开机静默启动：只挂托盘与后台捕获，不弹窗打扰
		}
		showShellWindow()
	})

	if err := mygo.App.Run(); err != nil {
		core.Error("应用运行失败: %v", err)
		log.Fatal(err)
	}
}

// showShellWindow 打开或激活底座窗口（托盘入口与启动期共用）。
func showShellWindow() {
	if shellWindow != nil {
		activateShellWindow(shellWindow)
		return
	}
	// 多屏几何记忆：用我们自己的 geometry.json 记录关闭时所在屏幕与位置；
	// 该屏仍连接就原位恢复，拔掉了就居中到主屏（Display.ID 校验）。
	geo := shell.NewGeometryStore()
	shellGeo = geo
	g, ok := geo.Restore("vlite-shell")
	geoOpts := mygo.WindowOptions{
		Title:           "VLite",
		Width:           shellW,
		Height:          shellH,
		MinWidth:        840,
		MinHeight:       560,
		TitleBarStyle:   mygo.TitleBarHidden,
		TitleBarHeight:  shellTitleBarH,
		Vibrancy:        mygo.VibrancyMica,
		BackgroundColor: "light-dark(#f3f3f3, #202020)",
		Content:         ui.View(shell.View(shellState)),
	}
	if ok {
		geoOpts.Width, geoOpts.Height = g.W, g.H
		geoOpts.Position = &mygo.Point{X: g.X, Y: g.Y}
		core.Info("底座窗口恢复到记忆位置 (%d,%d) 屏幕=%s", g.X, g.Y, g.Label)
	}
	shellWin := mygo.NewWindow(geoOpts)
	shellWindow = shellWin
	// 几何必须在 OnClose（窗口仍活着）记录；OnClosed 时读 Position 会得到 0,0。
	shellWin.OnClose(func(e *mygo.CloseEvent) {
		geo.Remember("vlite-shell", shellWin)
		closeToTray := true
		if shellState != nil {
			closeToTray = shellState.Config().CloseToTray
		}
		hide, quit := shellCloseAction(quitting, trayInstance != nil, closeToTray)
		if hide {
			e.PreventDefault()
			shellWin.Hide()
			core.Info("底座窗口已隐藏到系统托盘")
			notifyTrayHint()
			return
		}
		if quit {
			// 用户把「关闭主窗口」设为直接退出：窗口先正常关闭，再走完整退出流程（保存配置/退托盘/停后台监听）。
			core.Info("关闭主窗口：按设置直接退出 VLite")
			mygo.App.Quit()
		}
	})
	shellWin.OnClosed(func() { shellWindow = nil })
}

// shellWindowState 是恢复/激活主窗口所需的最小窗口能力（*mygo.Window 满足，测试可用假窗口）。
type shellWindowState interface {
	IsMinimized() bool
	Restore()
	Show()
	Focus()
}

// activateShellWindow 恢复并置前已有主窗口：最小化时先 Restore，否则直接 Show + Focus。
func activateShellWindow(w shellWindowState) {
	if w == nil {
		return
	}
	if w.IsMinimized() {
		w.Restore()
	}
	w.Show()
	w.Focus()
}

// shellNeedsActivation 报告主窗口是否需要被恢复/置前：最小化或已隐藏到托盘。
func shellNeedsActivation(minimized, visible bool) bool {
	return minimized || !visible
}

// restoreShellForExternalOpen 在外部文件打开请求到达时，把最小化/隐藏在托盘的主窗口恢复显示。
// 主窗口不存在（开机静默启动只挂托盘、尚未创建底座窗口）时不创建它，只照常打开查看器。
func restoreShellForExternalOpen() {
	if shellWindow == nil {
		return
	}
	if shellNeedsActivation(shellWindow.IsMinimized(), shellWindow.IsVisible()) {
		core.Info("外部文件打开：恢复并显示 VLite 主窗口")
		showShellWindow()
	}
}

// showShellPage 打开/激活底座窗口并切到指定页面（托盘菜单入口）。
func showShellPage(p shell.Page) {
	if shellState != nil {
		shellState.SetPage(p)
	}
	showShellWindow()
}

// handleAssoc 处理文件关联动作，toolID 限定作用域：
//   - "register"：注册该工具声明的类型，并静默把默认程序设为 VLite（UserChoice）；
//   - "unregister"：移除该工具的 ProgID 注册并静默还原默认程序；
//   - "restore:<ext>"：把该扩展名静默还原成接管前的默认程序；
//   - "set-default"：静默把本工具全部类型设为默认，个别被系统拒绝时回退系统设置页；
//   - "open-settings"：打开系统默认应用页；
//   - "open-type:<ext>"：直接打开该扩展名的“打开方式”设置页。
//
// refuseDevAssoc 阻止开发构建改写系统文件关联：
// dev 构建的 exe 位于临时目录且会被热重载不断替换，一旦写进 shell\open\command，
// 双击文件会拉起一个试图覆盖正在运行的自身的新监督者而直接失败。
// 移除/还原操作仍允许，方便清理已经写坏的关联。
func devAssocBlocked(action string) bool {
	return devBuild && (action == "register" || action == "set-default")
}

func refuseDevAssoc(action string) bool {
	if !devAssocBlocked(action) {
		return false
	}
	dialog.Show(dialog.Message{
		Title: "开发构建不支持注册文件关联",
		Detail: "当前是开发热重载构建，程序位于临时目录且每次改动源码都会被重建覆盖，不能作为默认打开程序。\n" +
			"请使用正式构建（scripts/build_release.ps1 生成的 vlite.exe）注册文件关联；移除与还原操作仍可正常使用。",
		Kind: dialog.Warning,
	})
	return true
}

func handleAssoc(toolID, action string) {
	if refuseDevAssoc(action) {
		return
	}
	switch {
	case action == "register":
		// 只登记当前工具声明的类型；禁用工具（未迁移的视频）不接管任何关联，
		// 否则双击会打开我们却无 opener 可用，反而废掉用户原播放器。
		t, ok := registry.ByID(toolID)
		if !ok || !t.Enabled || len(t.Extensions) == 0 {
			return
		}
		regs := []platform.AssocRegistration{{
			ProgID: t.ProgID, Extensions: t.Extensions, DisplayName: t.Name,
		}}
		previous, err := platform.RegisterAssociations(regs)
		if err != nil {
			core.Error("注册文件关联失败: %v", err)
			dialog.Show(dialog.Message{
				Title:       "注册文件关联失败",
				Detail:      "系统拒绝了文件关联注册，请稍后重试；也可以在设置页手动打开系统默认应用设置。",
				Technical:   err.Error(),
				Kind:        dialog.Error,
				ActionLabel: "查看日志",
				OnAction: func() {
					go func() {
						if p := core.LogFilePath(); p != "" {
							_ = platform.OpenWithDefault(p)
						}
					}()
				},
			})
			return
		}
		if shellState != nil {
			cfg := shellState.Config()
			// 备份的是「接管前」的默认程序，不是我们自己的 ProgID——否则日后无从还原。
			mergeAssocBackup(&cfg, previous)
			_ = shellState.SetConfig(cfg)
		}
		core.Info("文件关联已注册：%d 个类型", len(previous))
	case action == "set-default":
		t, ok := registry.ByID(toolID)
		if !ok || !t.Enabled || len(t.Extensions) == 0 {
			return
		}
		failed := platform.SetDefaultAssociations(t.ProgID, t.Extensions)
		if len(failed) > 0 {
			core.Warn("以下类型未能静默设为默认，回退系统设置页: %v", failed)
			_ = platform.OpenDefaultApps()
		} else {
			core.Info("已将 %s 的全部 %d 个类型静默设为默认", t.Name, len(t.Extensions))
		}
	case action == "unregister":
		t, ok := registry.ByID(toolID)
		if !ok || !t.Enabled || len(t.Extensions) == 0 {
			return
		}
		var backups map[string]string
		if shellState != nil {
			backups = shellState.Config().AssocBackup
		}
		if err := platform.UnregisterTool(t.ProgID, t.Extensions, backups); err != nil {
			core.Error("移除文件关联失败: %v", err)
			return
		}
		if shellState != nil {
			cfg := shellState.Config()
			for _, ext := range t.Extensions {
				delete(cfg.AssocBackup, strings.ToLower(ext))
			}
			_ = shellState.SetConfig(cfg)
		}
	case strings.HasPrefix(action, "restore:"):
		ext := strings.TrimPrefix(action, "restore:")
		prev := ""
		if shellState != nil {
			prev = shellState.Config().AssocBackup[ext]
		}
		progID := ""
		if t, ok := registry.ByID(toolID); ok {
			progID = t.ProgID
		}
		if err := platform.RestoreDefault(ext, progID, prev); err != nil {
			core.Error("还原 %s 失败: %v", ext, err)
			return
		}
		if shellState != nil {
			cfg := shellState.Config()
			delete(cfg.AssocBackup, ext)
			_ = shellState.SetConfig(cfg)
		}
		core.Info("已静默还原 %s", ext)
	case action == "open-settings":
		_ = platform.OpenDefaultApps()
	case strings.HasPrefix(action, "open-type:"):
		_ = platform.OpenFileTypeSettings(strings.TrimPrefix(action, "open-type:"))
	}
}

// handleHostAction 处理主窗口快捷键的宿主副作用。
// F5 通过 shellState.Refresh 触发页面重建，并在这里重新查询真实关联状态，
// 保证工具页「文件关联」页签显示的是注册表当前值而非旧缓存。
func handleHostAction(a shell.HostAction) {
	if a.Kind != shell.HostActionRefresh {
		return
	}
	rows := assocStatus()
	ours, total := 0, len(rows)
	for _, r := range rows {
		if r.IsOurs() {
			ours++
		}
	}
	core.Info("文件关联已刷新：%d/%d 个类型由 VLite 接管", ours, total)
}

// assocStatus 把平台读到的真实关联状态转成底座通用行（底座不 import platform）。
func assocStatus() []shell.AssocRow {
	seen := map[string]bool{}
	var rows []shell.AssocRow
	// 包含禁用工具：视频页签也要能读到 .mp4/.mkv 的真实状态（只是不注册）。
	for _, t := range registry.All() {
		for _, ext := range t.Extensions {
			e := strings.TrimPrefix(strings.ToLower(ext), ".")
			if e == "" || seen[e] {
				continue
			}
			seen[e] = true
			rows = append(rows, shell.AssocRow{Ext: e, ProgID: t.ProgID})
		}
	}
	real := platform.QueryAssocStatus(namesOf(rows))
	for i := range rows {
		st := real[rows[i].Ext]
		rows[i].DefaultProg = st.DefaultProgID
		if rows[i].DefaultProg == "" {
			rows[i].DefaultProg = st.SystemDefault
		}
		rows[i].HasUserChoice = st.HasUserChoice
		rows[i].UserChoice = st.UserChoiceID
	}
	return rows
}

// enabledAssocRegistrations 收集所有已启用工具的关联声明（与工具页注册口径一致）。
func enabledAssocRegistrations() []platform.AssocRegistration {
	var regs []platform.AssocRegistration
	for _, t := range registry.All() {
		if !t.Enabled || t.ProgID == "" || len(t.Extensions) == 0 {
			continue
		}
		regs = append(regs, platform.AssocRegistration{
			ProgID:      t.ProgID,
			Extensions:  append([]string(nil), t.Extensions...),
			DisplayName: t.Name,
		})
	}
	return regs
}

// mergeAssocBackup 把注册时记下的「接管前默认程序」并入配置备份。
// 已有非空备份时保留原值：重复注册时 previous 可能为空（已由我们接管）。
func mergeAssocBackup(cfg *core.ConfigWithLegacy, previous map[string]string) {
	if cfg.AssocBackup == nil {
		cfg.AssocBackup = map[string]string{}
	}
	for ext, prog := range previous {
		if prog == "" && cfg.AssocBackup[ext] != "" {
			continue
		}
		cfg.AssocBackup[ext] = prog
	}
}

// autoRegisterAssociations 在发布版首次启动时静默完成文件关联注册。
// 只对 GUI 子系统 exe 生效：控制台构建（go run / 普通 go build）若写入关联，
// 双击文件会闪出命令行窗口；开发构建（-tags dev）也跳过，避免注册临时 exe。
func autoRegisterAssociations(cfg *core.ConfigWithLegacy) {
	if devBuild {
		core.Info("开发构建：跳过启动自动注册文件关联")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		core.Warn("无法定位当前可执行文件，跳过自动注册文件关联: %v", err)
		return
	}
	gui, err := platform.ExeIsGUI(exe)
	if err != nil {
		core.Warn("无法检查可执行文件子系统，跳过自动注册文件关联: %v", err)
		return
	}
	if !gui {
		core.Info("当前为控制台子系统构建，跳过自动注册文件关联（双击会弹出命令行窗口）")
		return
	}
	if platform.RegistrationOptedOut() {
		core.Info("用户已移除文件关联，跳过启动自动注册")
		return
	}
	regs := enabledAssocRegistrations()
	if len(regs) == 0 {
		return
	}
	if platform.AutoRegistrationDone(exe) {
		if platform.RegistrationHealthy(regs) {
			return
		}
		// marker 指向当前 exe 但注册项被删坏（如 command 缺失）：只修复 ProgID/能力登记，
		// 不重写 UserChoice，保留用户已改过的默认程序与手动还原过的类型。
		if err := platform.RepairAssociations(regs); err != nil {
			core.Error("自动修复文件关联失败: %v", err)
			return
		}
		core.Warn("检测到文件关联注册项不完整，已静默修复（未改动默认程序）")
		return
	}
	previous, err := platform.RegisterAssociations(regs)
	if err != nil {
		core.Error("自动注册文件关联失败: %v", err)
		return
	}
	mergeAssocBackup(cfg, previous)
	cfg.AssociationsClaimed = true
	if err := saveConfig(*cfg); err != nil {
		core.Error("保存文件关联备份失败: %v", err)
	}
	// 校验系统是否采纳默认程序；个别类型被策略拒绝只记日志，不打扰启动。
	for _, t := range regs {
		real := platform.QueryAssocStatus(t.Extensions)
		var failed []string
		for _, ext := range t.Extensions {
			e := strings.TrimPrefix(strings.ToLower(ext), ".")
			if e == "" {
				continue
			}
			if st, ok := real[e]; !ok || !platform.IsOurDefault(st, t.ProgID) {
				failed = append(failed, "."+e)
			}
		}
		if len(failed) > 0 {
			core.Warn("以下类型未能自动设为默认（可在工具页「一键全部设为默认」重试）: %v", failed)
		}
	}
	core.Info("已静默注册文件关联并设为默认：%d 个工具", len(regs))
}

// checkAssociationsOnStartup 启动时只读检查各工具声明类型的关联状态。
// 记录未接管项到日志，方便排障。
func checkAssociationsOnStartup() {
	rows := assocStatus()
	ours, total := 0, 0
	for _, r := range rows {
		total++
		if r.IsOurs() {
			ours++
		}
	}
	core.Info("文件关联检查：%d/%d 个类型由 VLite 接管", ours, total)
}

func namesOf(rows []shell.AssocRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Ext
	}
	return out
}

// saveConfig 把配置写入统一 SQLite 存储；数据库尚未打开时退回旧 JSON 文件（测试兜底）。
func saveConfig(cfg core.ConfigWithLegacy) error {
	if appStore != nil {
		return appStore.SaveConfig(cfg)
	}
	return cfg.SaveTo(shell.ConfigPath())
}

// applyTheme 把配置里的浅色/深色同步到 MyGo 原生 UI 的外观源。
func applyTheme(t core.ThemeKind) {
	if t == core.ThemeLight {
		mygo.Theme.SetSource(mygo.ThemeLight)
		return
	}
	mygo.Theme.SetSource(mygo.ThemeDark)
}

// triggerQuickPick 在包级初始化期安全引用延迟绑定的 openQuickPickFn。
func triggerQuickPick() {
	if openQuickPickFn != nil {
		openQuickPickFn()
	}
}

// openQuickPick 呼出（或再次按下热键关闭）剪贴板置顶快选小窗。
func openQuickPick() {
	clipboard.OpenQuickPick(clipboard.QuickPickDeps{
		LoadPayload: func() clipboardstore.Payload {
			if shellState == nil {
				return clipboardstore.Payload{}
			}
			return clipboardstore.Load(shellState.Config())
		},
		SavePayload: func(p clipboardstore.Payload) {
			if shellState == nil {
				return
			}
			cfg := shellState.Config()
			if err := clipboardstore.Save(&cfg, p); err != nil {
				core.Error("保存剪贴板历史失败: %v", err)
				return
			}
			_ = shellState.SetConfig(cfg)
		},
		DataDir:          shell.DataDir,
		RestoreGeometry:  shell.RestoreGeometry,
		RememberGeometry: shell.RememberGeometry,
		OpenFull:         func() { openByTool("clipboard", "") },
		AutoPaste: func() bool {
			if shellState == nil {
				return false
			}
			return clipboardstore.LoadPrefs(shellState.Config()).QuickPickAutoPaste
		},
		Foreground: platform.ForegroundWindow,
		Paste:      platform.PasteIntoForeground,
	})
}

// openByTool 按 toolID 分发；无 id 时按扩展名推断。
func openByTool(toolID, path string) {
	if toolID == "" {
		if path == "" {
			return
		}
		if t, ok := registry.ByExtension(path); ok {
			toolID = t.ID
		}
	}
	fn, ok := openers[toolID]
	if !ok {
		core.Warn("工具 %q 没有 opener（尚未迁移？）", toolID)
		return
	}
	fn(path)
}

// fileWillReachOnOpenFile 判断 path 是否会经 MyGo 的 OnOpenFile 投递到本进程。
// 口径与 mygo.fileArgs 一致：扩展名归某个已启用工具（对应 SetOpenFileExtensions），
// 且是一个存在的普通文件。是则打开动作必须交给 OnOpenFile 独占，首启的 WhenReady
// 与 OnSecondInstance 都不能重复开窗；否则（文件不存在 / 扩展名不接管）才由调用方兜底。
func fileWillReachOnOpenFile(reg *tools.Registry, path string) bool {
	if reg == nil || path == "" || !reg.CanOpen(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// pickByTool 按工具的扩展名弹文件选择框，选中后走 openByTool 同一链路。
func pickByTool(toolID string) {
	t, ok := registry.ByID(toolID)
	if !ok || !t.Enabled {
		return
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "打开" + t.Name,
		Filters: []mygo.FileFilter{{Name: t.Name, Extensions: t.Extensions}},
	})
	if err != nil {
		core.Error("文件选择框失败: %v", err)
		return
	}
	for _, p := range paths {
		openByTool(toolID, p)
	}
}

// noteOpened 记录已打开文件的副作用；由各 opener 经依赖注入调用。
func noteOpened(path string) {
	if shellState != nil {
		shellState.AddRecent(path)
	}
	_ = mygo.App.AddRecentDocument(path)
}
