---
name: vlite-fluent-ui
description: Use when designing, reviewing, or changing VLite's Go/MyGo user interface. Applies this repo's Windows 11 Fluent (WinUI) design system — Mica titlebar/sidebar, 32px titlebar, WinUI neutral palette, 4px control radius, system accent color, Fluent cards/settings rows, and the theme-following photo viewer. Trigger on any UI, layout, style, theme, color, spacing, typography, icon, component, or new tool page/window work under internal/shell or internal/tools/*/ui.
---

# VLite Windows 11 Fluent UI

VLite 的界面语言固定为 **Windows 11 Fluent（WinUI 3 / Windows 设置风格）**。
所有 UI 改动先读本技能，再动 `internal/shell` 或 `internal/tools/*/ui`。
不要在看不到实际界面的情况下整包猜测重写；先确认具体元素或让用户给元素级反馈。

## 1. 视觉规则（不可随意偏离）

- **材质**：底座窗口使用 Mica（`mygo.VibrancyMica`）。标题栏和左侧导航栏透明透出 Mica；
  右侧内容区是实体层（`Background`），顶左圆角 8px、上/左 1px 描边，和 WinUI NavigationView 一致。
- **标题栏**：自绘 32px 高（`TitleBarStyle: mygo.TitleBarHidden`、`TitleBarHeight: 32`），
  保留系统原生最小化/最大化/关闭按钮；最左放 26px 侧栏折叠按钮，其后是品牌；
  标题栏按 `ui.Current().TitleBar()` 的 `Height/Right` 动态让位，并整行 `DragWindow()`。
  图片查看器同样 32px。
- **左侧导航**：展开宽 200px（比早期 240px 更紧凑），可由标题栏按钮折叠到 0（180ms 宽度动画 + 裁剪），
  底部显示当前版本 `vX.Y.Z`（读 `core.Version`），不再放状态文案。
- **中性色阶 + 单一强调色**：只用 `s.Palette.*` 语义令牌（由主题注入），不要写死浅色/深色色值。
  强调色只用于主按钮、选中指示条、开关、焦点环；大面积保持中性。
- **圆角**：控件/导航项/按钮/输入 4px；卡片/面板 8px；徽标/状态点用胶囊圆角。
- **密度**：基础字号 14；页面标题 28 Semibold；区块标题 14 Semibold；说明/次要文本 12–13 Muted。
  导航项高 40，按钮高约 32，工具栏按钮高 30，状态栏高 32。
- **图标**：20×20 viewBox 的线性 SVG，`stroke="currentColor" stroke-width="1.5"`，
  经 `ui.MustParseSVG` 解析后用 `ui.Icon` 显示，尺寸 16（导航/按钮）或 18（卡片图标块）。
- **层次**：靠底色、1px 描边、字号字重和留白区分，不堆阴影/渐变/玻璃拟态。
- **动效**：只保留 120ms（悬停/按压颜色）与 200ms（主题色）的 `Colors: true` 过渡；
  不做弹性缩放、位移入场等 Apple 风动效。
- **图片查看器**：跟随主程序的浅/深主题与系统强调色（共用 `internal/fluent` 令牌，
  画布用 `Palette.Background`、工具栏/面板用 `Palette.Surface`，不再固定深色）；
  工具栏用 `ui.Toolbar` 扁平按钮，信息/快捷键为右侧 288px 面板。

## 2. 设计令牌（真实来源）

底座与查看器共用 `internal/fluent/fluent.go` 的 `Themes`/`Apply`；
`internal/shell/theme.go` 与 `internal/tools/viewer/ui/theme.go` 都只做 `fluent.Apply(c)` 包装，
保证所有窗口的浅/深色阶、强调色一致。

| 令牌 | 浅色 | 深色 | 用途 |
|---|---|---|---|
| Background | `#F3F3F3` | `#202020` | 内容层、画布外底色 |
| Surface | `#FFFFFF` | `#2C2C2C` | 卡片、工具栏、面板 |
| SurfaceHover | `#F0F0F0` | `#333333` | 悬停 |
| SurfacePressed | `#E8E8E8` | `#3D3D3D` | 按压 |
| Border | `#E5E5E5` | `#3D3D3D` | 1px 描边/分隔线 |
| Text | `#1B1B1B` | `#FFFFFF` | 主文本 |
| TextMuted | `#5F5F5F` | `#C5C5C5` | 次要文本 |
| Accent | `#005FB8` | `#60CDFF` | 强调色（实际可被系统强调色覆盖） |
| AccentText | `#FFFFFF` | `#000000` | 强调色上的文字 |
| Danger/Warning/Success | `#C42B1C` / `#9D5D00` / `#0F7B0F` | `#FF99A4` / `#FCE100` / `#6CCB5F` | 语义状态 |

其他规则：
- 轻微选中/芯片底色用 `s.LightDark(s.RGBA(0,0,0,0.045), s.RGBA(255,255,255,0.06))`；
- 强调色柔和底（图标块）用 `s.LightDark(s.RGBA(0,95,184,0.10), s.RGBA(96,205,255,0.14))`；
- `Radius: 4`、`FontSize: 14`、`Spacing: 4`，主题经 `light.WithPreferences(prefs)` 跟随系统强调色、
  高对比度与文字缩放；
- 应用浅色/深色由 `mygo.Theme.SetSource(mygo.ThemeLight|ThemeDark)` 驱动：
  `cmd/vlite-go/main.go` 启动时调用 `applyTheme(cfg.Theme)`，并通过
  `AppState.SetThemeHandler(applyTheme)` 让设置页切换即时同步所有原生窗口。

## 3. 文件与职责

```
internal/fluent/
  fluent.go     共享 Fluent 浅/深主题令牌 + Apply(c) / Themes(prefs)
internal/shell/
  theme.go      调用 fluent.Apply(c) + SVG 图标集
  view.go       底座窗口：自绘标题栏、侧栏导航、内容层、五个页面
  state.go      Page/NavGroups/配置纯逻辑（不依赖 MyGo）
internal/tools/viewer/ui/
  theme.go      调用 fluent.Apply(c) 跟随应用主题 + 图标
  view.go       AppState 几何/绘制/无窗口测试视图
  controller.go 工具栏、标题栏、信息/快捷键侧栏、状态栏、动作分发
internal/tools/viewer/opener.go  窗口选项（TitleBarHidden 32 / light-dark 背景色）
cmd/vlite-go/main.go             底座窗口选项（Mica / 32px / 背景色）+ applyTheme
cmd/vlite-go/tray.go             底座级系统托盘（32–64px 图标、左键打开、右键菜单、关闭到托盘）
```

## 4. 实现配方

### 4.1 窗口选项

```go
mygo.NewWindow(mygo.WindowOptions{
    Title:           "VLite",
    Width:           1040, Height: 720,
    MinWidth:        840,  MinHeight: 560,
    TitleBarStyle:   mygo.TitleBarHidden,
    TitleBarHeight:  32,
    Vibrancy:        mygo.VibrancyMica,
    BackgroundColor: "light-dark(#f3f3f3, #202020)",
    Content:         ui.View(shell.View(shellState)),
})
```

### 4.2 主题与 Mica

```go
c := ui.Current()
applyFluentTheme(c) // c.SetThemes(light, dark)
vibrant := c.Vibrancy()
c.Root().Style(s.Dynamic(func() s.Attr {
    if vibrant.Get() { return s.Background(s.Transparent) }
    return s.Attr{}
}))
// 侧栏：vibrant 时 Background(Transparent)，否则 cBg
// 内容层：始终实体 cBg + Radius(8,0,0,0) + BorderWidth(1,0,0,1)
```

### 4.3 自绘标题栏

```go
bar := c.TitleBar()
ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
    b := bar.Get()
    h := float32(32)
    if b.Height > 0 { h = b.Height }
    return s.Of(titleRowStyle, s.Height(h), s.Padding(0, b.Right+16, 0, 10))
})).Children(func() {
    // 最左：26×26 侧栏折叠按钮（Label/Tooltip 在「隐藏侧栏」/「显示侧栏」间切换）
    // 22×22 强调色圆角品牌块 + "VLite" 13 Semibold + 次要说明
    ui.Spacer()
})
```

折叠侧栏用外层裁剪盒做宽度动画，内层侧栏保持固定 200px：

```go
sideMotion = &ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Size: true, Pose: true}
// Dynamic: SidebarOpen.Get() 为真 → Width(200)，否则 → Width(0)
// 外层：NoShrink(true), Height(Fill), Overflow(Clip), ui.Animate(sideMotion)
```

### 4.4 导航项与页面

- 侧栏宽 200、padding 8；首组（工作台）不画组标题，其余组 12 Semibold Muted；
- 导航项：`ui.Button("").Label(label).Style(navItemStyle, s.When(active, navItemActive))`，
  子元素顺序为 3×16 强调色指示条 + 16px 图标 + 14px 文本；
- 侧栏底部：`VLite`（12 Semibold Muted）+ Spacer + `core.VersionTag()`（12 Muted），
  版本号唯一来源是 `internal/core/version.go`，不要在 UI 里硬编码版本字符串；
- 内容区：`ui.ScrollView` → `ui.Column` padding 32、`MaxWidth(980)`、`Gap(20)`；
- 页头：28 Semibold 标题 + 13 Muted 副标题；区块标题 14 Semibold；
- 卡片：8 圆角、`Surface`、1px `Border`、padding 16、`Hover(SurfaceHover)`、`Pressed(SurfacePressed)`；
- 设置行：`settingsCardStyle`（圆角 8 + `Overflow(Clip)`）内放 `settingRowStyle`
  （padding 14/16，左 14 标题 + 12 说明，右 `ui.Switch` 或分段按钮），行间 `ui.Divider()`；
- 设置页末尾有「关于」卡片：品牌块 + `VLite` / `Windows 11 Fluent · Go / MyGo` + 版本 chip；
- **不要功能列表式副标题**：工具卡片的描述、工具页页头副标题（Summary 字段，如
  "自然序导航 · 缩放平移 · 信息面板…"）一律不显示，界面只保留工具名与状态；
  未迁移工具的说明在入口页单独一行提示，不堆砌能力清单。
- **标题栏不要标题文字**：底座和查看器的自绘标题栏只保留拖动区 + 系统按钮让位
  （底座额外保留最左的侧栏开关），不画品牌、应用名、页面名或文件名。窗口按钮仍由系统绘制。
- **查看器不要冗余文案**：不画操作提示/tooltip（"滚轮缩放…"、"按 I 或 Esc 关闭"、
  "取色（点击画面锁定…）"等），只保留必要的浮层标题（图片信息 / 快捷键 / 重命名）。
- - **无扩展名的系统能力工具**（如剪贴板）：descriptor 的 `Extensions`/`ProgID` 留空，底座工具页自动隐藏「文件关联」页签，入口页显示「打开<工具名>」按钮并以空路径调 `onOpen`；`main.go` 的 `openByTool` 与 `WhenReady`/`OnSecondInstance` 允许 `toolID != "" && path == ""`。
- **剪贴板详情页**：文本 / 链接 / 文件路径支持 `F2` 编辑（`ui.TextArea` + Ctrl+Enter 保存 / Esc 取消）；Markdown、HTML、RTF、JSON、CSV、日志（级别徽标着色，支持行式/Spring Boot·Logback/log4j/logfmt/JSON Lines/Docker/logcat/syslog/CRI/Serilog/访问日志/IIS，正文 SQL/JSON 语法高亮，堆栈续行归组）、YAML、TOML、INI、XML·SVG、SQL、字幕（SRT/VTT/ASS 时间轴卡片）、代码等文档用 `ui/markdown` / `ui/richtext` / `ui/editor` 渲染，并提供「查看源码 / 渲染预览」切换；单个 `.md/.html/.rtf/.txt/.json/.csv/.log/.log.1/.jsonl/.yaml/.toml/.ini/.xml/.svg/.sql/.srt/.docx/.xlsx/.pptx` 等文件也可在详情页预览。

**快捷键可自定义**：工具页「快捷键」页签每行显示当前生效键位 + 「改」按钮；
  点「改」进入录制态（`AppState.RecordingKey`），用 `ui.Effect` 把焦点交给一个
  `Focusable().OnKey(...)` 的 Box 捕获任意键——**不要用 `ui.ShortcutRecorder`**，它
  拒绝裸键（默认键位 f/i/t 录不进去，表现就是"按下没反应"）；
  捕获的 `ui.KeyEvent` 经 `shell.ChordFromKeyEvent` 转成 chord 写进
  `Config.shortcut_overrides["<tool>.<action>"]`。工具窗口的 KeyMap 读同一份覆盖值；
  查看器 `chordToKeys` 用 `ui.ParseKeyShortcut` 解析任意 chord，不维护会漏键的对照表；
  同作用域内冲突的键位不落盘。
- **文件关联可自己设置**：工具页「文件关联」页签分为上下两块——
  **上面**是「自己设置文件关联」操作卡（标题 + 说明 + 右侧「注册文件关联」「一键全部设为默认」「移除注册」，
  窄窗自动换行，移除注册就地二次确认）；**下面**是「支持的文件类型」列表，逐类型显示**真实状态**
  （已关联 / 被其它程序占用 / 未关联，左侧状态点 + 扩展名 + 状态/当前默认程序，`platform.QueryAssocStatus`
  读注册表，经 `shell.AssocRow` 注入，底座不 import platform）；「注册文件关联」写入程序与扩展名
  并静默把默认程序设为 VLite（不跳走，注册后 +`Refresh` 重建页签），已关联的行给「还原」，
  每个类型旁的「设置」直达 `ms-settings:defaultapps?...&fileType=.<ext>`。
  `internal/platform/assoc_windows.go` 只写 HKCU（ProgID / command / OpenWithProgids / Capabilities /
  RegisteredApplications），并通过 `fta_windows.go` 直接写 `Explorer\FileExts\<ext>\UserChoice`
  （ProgId + 与系统算法一致的校验 Hash）实现**静默**设为默认与还原：
  - 「还原」写回接管前备份的 ProgID 的 UserChoice（带合法 Hash），立即生效，不弹系统设置页；
    没有备份则清掉 UserChoice 与我们的 Classes 默认值 / OpenWithProgids 登记；
  - 写入后用 `AssocQueryStringW(ASSOCSTR_EXECUTABLE)` 校验系统是否真的解析到本程序，
    策略拒绝时回退 `OpenDefaultApps` / `OpenFileTypeSettings` 系统设置页；
  - 「一键全部设为默认」走 `platform.SetDefaultAssociations`（静默写 UserChoice + 校验），
    个别失败才回退 `OpenDefaultApps`（`IApplicationAssociationRegistrationUI::
    LaunchAdvancedAssociationUI`，CLSID `1968106d-...`、IID `1f76a169-...`）。
  Hash 算法未公开，Windows 更新可能改变；`fta_windows_test.go` 会用本机真实 UserChoice
  条目重算校验算法，改动前先跑它。
- **工具页内的页签**：Fluent/WinUI 下划线式页签条（`tabBarStyle` 底部 1px 分隔线 +
  `tabItemStyle` 图标+文字 + 底部 2px 圆角强调色下划线 `tabUnderline`），页签为
  入口 / 快捷键 / 文件关联 / 设置（「设置」只在工具声明了 `Settings` 时出现）；
  **工具页内不再重复画页头标题**（侧栏已标出当前工具），页面直接从页签条开始；
  **每个工具的「快捷键」「文件关联」「设置」都在工具页自己的页签里**，
  不在系统侧栏/设置里：系统组只有「设置」；快捷键表由工具 descriptor 的 `Shortcuts`
  自描述（`tools.ShortcutDef`），设置行由 `Settings` 自描述（`tools.SettingDef`，
  开关/数值/动作/纯说明（`note`）四种，回调直接改传入的 Config），底座不 import 工具切片；
  文件关联页签只显示该工具声明的扩展名；注册表镜像与 descriptor 的一致性由
  `cmd/vlite-go/tools_test.go` 守卫；
  工具页签用 `Role(RoleTabList)`/`Role(RoleTab)` + `Checked(active)` 暴露无障碍状态；
- 工具卡片：整行可点按钮（36×36 强调色柔和底图标块 + 名称/说明 + 状态 + 箭头），禁用项 `Opacity(0.7)`；
- 测试依赖文本/标签：`工作台`、`设置`、`浅色主题`、`深色主题`、`当前：dark`、`VLite · dashboard`、
  `隐藏侧栏`/`显示侧栏`、版本号 `core.VersionTag()` 等是 `view_test.go` 契约，改名时同步改测试。

### 4.5 图片查看器

图片查看器由 MyGo + WIC 直解实现，模块职责如下：

| 能力 | 文件 |
|---|---|
| 缩放档位 / 几何 / 拖动不夹取 | `viewer/domain/viewmath.go`、`domain/zoom_anim.go` |
| 窗口布局自适应（520/420 阈值） | `viewer/domain/layout.go` |
| 缩略图条（含滚动与居中） | `viewer/domain/strip.go` + ui `stripView` |
| 右下角导航图 | `viewer/domain/minimap.go` + `AppState.paint` |
| 取色 HEX/RGB/HSL/CMYK + 锁定 | `ui/controller.go` pickerHUD |
| 直方图（RGB / 亮度 + 曝光统计） | `domain/histogram.go` + `ui/controller.go` histogramPanel |
| EXIF 拍摄参数 / GPS 详情 | `domain/exif.go` + `domain/info.go` |
| 手动旋转 / EXIF 方向 | `domain/rotate.go`、`image.go` |
| 元信息 / 底栏密度 | `domain/image.go`、`info.go` |
| 幻灯片 2/3/5 秒 | `domain/slideshow.go` |
| 右键菜单 | `domain/menu.go` + `menu_layout.go` |
| 私有偏好 | `domain/prefs.go`（存 `tool_data["images"]`） |
| 系统动词（壁纸/打印/属性/打开方式） | `internal/platform/shell_windows.go`（ShellExecuteW，不拼命令行） |

关键几何语义（不要退化）：
- **小图"适应窗口"不放大超过 1:1**：`FitZoom` 取 `min(...,1)`；
- **拖动是画布式、不夹取**（`Pan` 直接加偏移），只有换图/切档/缩放/窗口变化才 `Clamp`；
- **缩放锚点**保持光标下的源像素不动：`anchoredOrigin`；
- **1:1 是源像素 = 物理像素**，逻辑倍率 = `1/scale_factor`；
- **滚轮分工**：`ctrl == prefs.ctrl_wheel_zoom` 时缩放，否则翻页（首次引导只弹一次）。

界面结构：标题栏 32px（文件名）+ 底栏 32px（左侧提示/地址/信息，右侧 ‹ − 档位 + › ⟳），
缩略图条在画布下、高 84（夹 56–160），导航图在画布右下角仅当图溢出视口时出现。
浮层（信息 / 帮助 / 取色 HUD / 滚轮引导 / 重命名）用 `ui.Show` + 绝对定位。
- 根节点挂 `OnFileDrop`；底座根节点也挂 `OnFileDrop` 按注册表打开。
- **导航图视口框只描边不填充**：`AppState.paint` 里画视口框只用
  `p.Border(vr, Accent, 2, 2)`，不要用 `p.Fill` 把框填成实心——那会盖住缩略图内容。
查看器的设置项（默认适应窗口、缩略图条高度、翻页循环等）在图片查看器工具页的「设置」页签里，
由 `viewer.Settings`（`internal/tools/viewer/settings.go`）经 `tools.Tool.Settings` 自描述，
底座按 `tools.SettingDef` 通用渲染并落盘（底座不 import 工具切片）。
纯逻辑测试在 `viewer/domain/*_test.go`，UI 接线测试在 `viewer/ui/*_test.go`。

**右键菜单必须分两列**：MyGo 原生 `ui.Menu` 只支持单列（条目太多会占满整屏），
因此查看器不用 `ContextMenu`，改用自绘浮层 `contextMenuOverlay` + `MenuOn` 信号：
- 窗口 ≥ 360px 两列、否则一列（`domain.MenuColumns`），列宽 164–240；
- 条目按 `domain.SplitMenuColumns` 顺序切成尽量相等两列，列首/列尾分隔线清掉；
- 光标右下弹出、越界翻转并夹进 8px 边距（`domain.MenuPlace`）；
- 点遮罩或 Esc 关闭；删除第一下切确认态（菜单变成"删除到回收站？/取消"），第二下才执行。
菜单常量集中在 `domain/menu_layout.go`，不要在 UI 里写死。

## 5. 禁止 / 常见坑

- 不要写死浅色或深色色值；需要随主题变化的轻微色用 `s.LightDark`。
- 不要使用 MyGo 内置 `ui.Sidebar` 的 macOS 选中样式（强调色整块填充）；Fluent 用左侧 3px 指示条。
- 不要加厚重阴影、渐变、缩放弹性动画或 Apple 毛玻璃风；用户已明确否决。
- 不要隐藏系统窗口按钮（`HideWindowButtons`），也不要自绘 ─ □ ×。
- 标题栏必须 `Width(Fill)` 且按 `bar.Right` 让位，否则会与系统按钮重叠。
- `ui.Draw` 回调不会自动跟踪 Signal；几何变化后必须 `Repaint()`。
- 在 `Tester` 里 `TitleBar()` 为零，标题栏高度要回退到 32。
- 看不到截图时不要盲改整体风格；用 `ui.NewTester` 查文本/控件位置，最终观感让用户确认。

## 6. 验证

```bash
gofmt -l . && go build ./... && go test ./...
go vet ./internal/core ./internal/platform ./internal/tools ./internal/shell \
      ./internal/dev/... ./internal/tools/viewer/... ./internal/tools/video ./cmd/vlite-go
```

手动看界面：`.\dev.bat`（热重载）或 `go run ./cmd/vlite-go`。检查：
标题栏 32px 且不压住系统按钮、Mica 在标题栏/侧栏透出、内容层圆角与描边正常、
侧栏 200px 宽且可折叠/展开、侧栏底部显示当前版本、设置页浅深切换即时生效、
查看器深色工具栏/面板不溢出。
