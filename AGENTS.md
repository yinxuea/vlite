# AGENTS.md

给在本仓库工作的 AI / 新人的入口。**先读这一页。**

## 1. 这是什么

VLite 是 Windows 图片 / 视频查看器工具底座，主线 **Go + MyGo**（GPU 自绘，纯 Go 无 cgo），入口 `cmd/vlite-go`。
只做 Windows。原 Rust/GPUI 版已归档到 `legacy/rust/`，可经 git 标签 `rust-pre-go-migration` 恢复；
**归档只读参考，不再约束 Go 代码**。

功能：底座窗口（工作台 / 最近文件 / 设置 / 文件关联 / 工具页）+ 图片查看器 + 视频播放器。

**界面语言**：Windows 11 Fluent（WinUI 风格）——Mica 标题栏、32px 自绘标题栏 + 系统原生窗口按钮、
200px 可折叠侧栏、WinUI 中性色阶、4px 圆角、系统强调色。改 UI 前必读技能 `vlite-fluent-ui`（见第 5 节）。

**当前版本**：`v0.1.4`。唯一来源 `internal/core/version.go` 的 `core.Version` 与 `mygo.json` 的 `version`
（两处必须一致，`cmd/vlite-go/version_test.go` 守卫）。未发布改动不提前改版本号。

## 2. 加新功能的入口（垂直切片）

每个工具是 `internal/tools/<id>/` 一个自治切片：`descriptor.go`（元数据：扩展名 / 快捷键 / 设置项）
+ `opener.go`（开窗）+ 自己的 `domain/`（纯逻辑）与 `ui/`（MyGo 视图）。
工具页「入口 / 快捷键 / 文件关联 / 设置」页签全部由 descriptor 自描述，**系统组只有设置**。

`cmd/vlite-go/tools.go` 是唯一同时认识所有切片的地方：`buildRegistry` 加一条 Descriptor、
`buildOpeners` 加一个 opener，导航 / 卡片 / 工具页 / CLI 路由 / 文件关联声明自动生效。

## 3. 常用命令

工具链：`go.mod` 固定 Go 1.27.3；MyGo 固定 `v1.0.0-beta.15`。

```bash
go build ./...
go test ./...
gofmt -l .        # 应无输出
go vet ./internal/core ./internal/fluent ./internal/platform ./internal/tools ./internal/shell ./internal/storage \
      ./internal/dev/... ./internal/tools/viewer/... ./internal/tools/video ./internal/update ./cmd/vlite-go
```

开发热重载：`.\dev.bat`（等价 `go run -tags dev ./cmd/vlite-go`）。实现 `internal/dev/hotreload`，
仅由 `-tags dev` 接线；重启前先向子进程所有顶层窗口投 `WM_CLOSE`（3 秒超时兜底 `Kill`），
保证 `OnClose` 的窗口几何与 `OnWillQuit` 的配置不丢。

发版：`powershell -ExecutionPolicy Bypass -File scripts/build_release.ps1` → `vlite.exe`（纯 Go SQLite 后约 22 MiB），
`.github/workflows/release.yml` 直接调它。图标 / DPI manifest / 版本信息在 `cmd/vlite-go/vlite_resources.syso`
（已提交，任何构建自动链接）；改图标或版本号后跑 `scripts/gen_resources.ps1` 重新生成（需 windres）。
`mygo build` 读 `mygo.json`，产物在 `dist/`。
Release 流水线会产出 `vlite-<tag>-x86_64-windows.zip` 与 `SHA256SUMS.txt`；这两个资产是客户端自动更新的
约定（见第 7 节），改命名前必须同步更新 `internal/update` 的 `AssetSuffix` / `ChecksumAssetName`。

性能基准（测试图体积大、不进版本库，先按需生成）：

```bash
python scripts/gen_perf_images.py              # .perfimg/ 下超大 PNG / 大 JPEG / 噪声 PNG / 小图
python -I scripts/gen_huge_bmp.py 500M 1G      # 500MB / 1GB BMP 极限压测图
go test ./internal/tools/viewer/ui -run '^$' -bench BenchmarkLoadForDisplay -benchtime=5x -benchmem
go test ./internal/platform/wic -run '^$' -bench BenchmarkDecode -benchtime=3x -benchmem
```

实测结论：大图耗时几乎全在 WIC / MF 原生解码（Go 改不了）；Go 侧可控的是 BGRA→RGBA 转换
（uint32 批量 + 缓存）与预览帧 NV12 直传。

## 4. 仓库地图

```
cmd/vlite-go/  组合根：main.go（单实例/CLI/配置/主题/开窗）+ tools.go（唯一装配点）+ tray.go（底座级系统托盘：左键打开、右键菜单、关闭到托盘）+ update.go（GitHub 自动更新宿主接线 + `--apply-update` 更新助手）
internal/
  core/        纯领域：config / natural / version
  fluent/      底座与工具共用的 Fluent 基础层：主题令牌（Apply/Themes）、动效令牌与 ReduceMotion 门禁（motion.go）、20×20 线性图标（icon.go）
  platform/    wic/（WIC 直解）、reveal_*.go（资源管理器定位）、fta_windows.go（文件关联）
  tools/       工具契约 api.go（Tool/Opener/Registry）+ router.go（CLI 路由）
  shell/       底座窗口：theme.go / view.go / state.go
  ui/toast/    底座与工具共用的多条通知浮层（纯状态 stack.go + MyGo 视图 view.go，自带过期调度）
  ui/dialog/   底座与工具共用的 Fluent 自绘提示窗（替代原生 MessageBox，技术信息可折叠）
  ui/window/   跨窗口几何辅助（工作区选择、级联偏移、整数夹取）
  tools/viewer/    图片查看器切片（domain 纯逻辑 + ui MyGo 视图）
  tools/video/     视频切片（同上）
  storage/     统一持久化层：纯 Go SQLite（modernc.org/sqlite，WAL/事务/索引）+ AES-256-GCM 加密 + Windows DPAPI 保护主密钥；设置/几何/剪贴板历史与图片密钥都存 vlite.db
  update/      自动更新领域包（不依赖 MyGo）：SemVer 比较、GitHub Releases 查询、资产选择、SHA-256 校验与回退 SHA256SUMS.txt、流式下载、zip 暂存、Windows 更新助手（替换/回滚/清理）
  tools/clipboard/ 剪贴板工具切片（domain 纯逻辑 + store SQLite 持久化 + ui MyGo 视图 + daemon 进程级后台监听 + Alt+V 快选小窗；详情页可编辑内容并渲染 Markdown/HTML/RTF/JSON/CSV/日志（行式/Spring Boot·Logback/log4j/logfmt/JSON Lines/Docker/logcat/syslog/CRI/Serilog/访问日志/IIS，级别徽标着色 + SQL/JSON 正文语法高亮）/YAML/TOML/INI/XML·SVG/SQL/字幕/代码/Office 文档；支持全文搜索、分页、类型/时间/常用排序；总预算 20MB）
  dev/hotreload/ 开发期热重载（不进正式构建）
testdata/      黄金夹具   assets/ 图标   scripts/ 图标·资源·压测图生成
.agents/skills/vlite-fluent-ui/SKILL.md
```

## 5. 仓库技能（改 UI 前必读）

- **`vlite-fluent-ui`**（`.agents/skills/vlite-fluent-ui/SKILL.md`）：任何 UI / 布局 / 样式 / 主题 /
  颜色 / 间距 / 组件 / 新工具页与新窗口改动。OpenCode 等自动发现，其他工具直接读该文件。
- 配套速查：令牌在 `internal/fluent/fluent.go`，底座与查看器各自 `theme.go` 包装调 `fluent.Apply`。
- 模型看不到截图时，**先拿到明确的风格方向或元素级反馈再改**，禁止凭猜测整包重写。

## 6. 硬约束

1. **解码必须走 WIC 直解**（`internal/platform/wic`）。不要退回 `ui.DecodeBitmapScaled`：
   它先整图解码再缩放，16000px JPEG 峰值内存 1.1 GB，WIC 直解恒定约 16 MB。
2. **取色直接读 BGRA 缓存**，颜色换算须与 `viewer/domain/picker_test.go` 冻结的黄金值一致。
3. **`core` 保持纯领域**：不得依赖 MyGo / Win32 / 解码库。
4. **状态与绘制分离**：几何放 `viewmath`，视图只绑定 Signal；MyGo 的 `Draw` 回调不会自动跟踪
   Signal，状态变化后必须调 `Repaint()`。
5. **新增图片格式**：先确认 Windows WIC 有编解码器，再同时改 `mygo.json`、`SetOpenFileExtensions`
   与 `viewer.LoadForDisplay` 的解码错误提示。三处不一致会被 `cmd/vlite-go/tools_test.go` 的漂移守卫拦截。
6. **不要修改 `legacy/rust/`**：它是可恢复备份，改动都发生在 Go 主线。
7. **底座不得依赖具体工具**：`internal/shell/` 只依赖 `internal/core` + `internal/tools` +
   `internal/fluent` + MyGo，工具经注册表注入。
8. **垂直切片边界**：切片的 `domain/` 不得 import `ui/` 或 MyGo；`ui/` 不得 import 宿主或底座。
9. **UI 统一走 Fluent 令牌**：只用 `s.Palette.*` 语义令牌，轻微选中色用 `s.LightDark`，禁止页面里
   散落硬编码色值。设置页浅/深切换必须经 `mygo.Theme.SetSource` 同步到所有原生窗口
   （`applyTheme` + `SetThemeHandler`）。
10. **提交前闸门**：`gofmt -l .`、上面那条显式列包的 `go vet`、`go test ./...`、`go build ./...`；
    CI 同闸门。`platform/wic` 与 `platform/comutil` 不进 vet——COM vtable 调用必须把 `uintptr`
    转成指针，`go vet` 的 unsafeptr 检查无法建模这类调用，由各自测试守护。
11. **版本号唯一来源**：只改 `internal/core/version.go` 与 `mygo.json` 两处；UI 与文档不另写硬编码版本号。
    正式版为 `X.Y.Z`；同一补丁线的热修复小版本写 `X.Y.Z-N`（N 为递增数字，如 `0.1.5-2`，此时 `BuildTag` 留空），
    发布流水线不把它标 prerelease，`internal/update` 按 `0.1.5-3 > 0.1.5-2 > 0.1.5 > 0.1.5-beta` 比较；
    beta/rc 等非数字后缀才是预发布。`scripts/gen_resources.ps1` 会去掉后缀生成数字 FILEVERSION。
12. **安全编码约定**：`exec.Command` 用字面量程序名（动态 exe 用 `os.StartProcess`），
    文件写入在写入点就地做 basename + 白名单 + 固定目录拼接，避免命令注入与路径穿越；
    不提交本机数据目录、日志、构建产物或临时诊断文件。

## 7. 约定与注意

- 支持 10 种图片格式：JPG / JPEG / PNG / GIF / BMP / WEBP / TIF / TIFF / ICO（优先 Windows WIC 直解）
  与 AVIF（WIC 缺 AVIF 解码器时由纯 Go `github.com/gen2brain/gav1d` 兜底，32MP 像素预算保护）。
- 图片直方图与 EXIF/GPS 详情：`viewer/domain/histogram.go`、`viewer/domain/exif.go`
  （纯逻辑，采样 BGRA/RGBA 缓存，不额外解码原图）。
- 视频格式由 `domain/playlist.go` 的 `VideoExtensions` 与 `mygo.json` 的 `fileAssociations` 同源声明，
  `extensions_test.go` 双向守卫一致。
- 所有持久化数据统一放在 `%LOCALAPPDATA%\VLite`（配置/几何/剪贴板历史在加密的 `vlite.db`，图片缓存在 `clipboard-images/`，日志 `vlite.log`）；`VLITE_DATA_DIR` 可覆盖。旧版 `config.json` / `geometry.json` / `data/*.json` 与 exe 同级目录的数据会在启动时自动迁移进 SQLite 并删除明文旧文件。`VLITE_ENCRYPTION_KEY`（base64 32 字节）可覆盖主密钥，便于测试。
- **自动更新**：只依赖 GitHub 公开仓库 `yinxuea/vlite` 的 Releases，不需要自建服务器。
  设置页「更新」分区可手动检查 / 下载 / 重启并安装；启动时自动检查由配置 `check_updates` 控制（默认开），
  只提示新版本，不自动下载或安装。客户端优先走 GitHub 网页通道：同时读 `releases/latest` 的 302 跳转与
  `releases.atom`（并发，10 秒探测上限），取其中按本包版本规则最高者（同号小版本优先于基础版），
  不消耗 REST API 的 60 次/小时/IP 匿名额度；网页通道都不可用（github.com 不可达/超时）时回退 REST API，
  此时才会受匿名限额影响；
  资产 URL 按发布约定拼装 `vlite-<tag>-x86_64-windows.zip` 与 `SHA256SUMS.txt`，下载前从后者解析 SHA-256，
  缺少校验值就拒绝安装（API 回退得到的 Release 自带 digest 时仍优先使用）。
  下载文件写到系统临时目录 `%TEMP%\VLite-updates\<版本>\`（不放应用数据目录或 exe 所在目录），校验通过后
  只从 zip 根目录取 `vlite.exe` 暂存。点「重启并安装」后宿主写入一次性令牌，并以 `--apply-update=<目标 exe>`
  `--update-token=<令牌>` 启动暂存的新版自身作为更新助手（该模式在单实例锁与正常启动之前处理），当前进程退出；
  助手校验令牌与目标后等旧进程退出，把旧 exe 改名为 `vlite.exe.old`、复制新 exe 覆盖、启动新版本；
  新版本无法创建进程时回滚旧版本。正常启动后 `.old` 先改名为 `.old.prev` 保留到下一次启动再清理，
  临时更新目录当次启动清理。
  程序目录不可写时提示手动下载；`-tags dev` 开发构建拒绝替换自身（下载仍可用）。
  左侧栏左下角是常驻更新入口（`AppState.updateFooter`）：状态点 + 短状态（尚未检查更新 / 已是最新版本 /
  发现新版本 v… / 正在下载更新 n% / 更新已就绪 / 更新失败），第二行保留 VLite 与当前版本；整张卡片可点击，
  跳到设置页「更新」分区并回到页面顶部。卡片下方按状态给快捷动作：有暂存包（下载完成或安装失败仍保留暂存包）
  时「重启更新」，已发现新版本时「下载更新」，下载失败且无暂存包时「重试下载」，安装中/下载中不显示按钮。
  文案/色调/快捷动作的纯逻辑在 `internal/shell/update.go`（`sidebarUpdateLabel` / `sidebarUpdateTone` /
  `updateInstallable` / `sidebarUpdateAction`），必测点见 `internal/shell/update_test.go`。
  真实联网冒烟：`$env:VLITE_LIVE_UPDATE_TEST='1'; go test ./internal/update ./cmd/vlite-go -run TestLive -v`
  （走 GitHub Releases 网页通道并下载约 10 MB 资产，CI 默认跳过）。
- 视频后端为 MyGo Media Foundation：原生音轨选择走 `platform/mftracks_windows.go`
  （`NativePlayer()` → `IMFMediaEngineEx` 流枚举/选择，vtable 序号与 Windows SDK 对齐）；
  内嵌字幕轨由 `domain/embedded_subtitle.go` 从 MKV（S_TEXT/UTF8、S_TEXT/ASS/SSA）与 MP4（tx3g）
  容器直接提取，与外挂字幕共用同一套富文本渲染、时间偏移与截图烧录；MF 流级内嵌字幕轨作为兜底。
  `SetRate` 按 HTML5 playbackRate 语义保持音高（实际音质取决于系统解码器）。
  外挂字幕为 `.srt/.ass/.ssa` 自解析，支持 V4+ 样式表与常用覆盖标签子集，ASS 矢量绘图/定位动画不渲染。
- **GUI 行为 CI 测不了**：双击打开、单实例转发、多显示器、全屏、拖放、真机 Mica 观感、
  文件关联注册与回滚、自动更新点「重启并安装」后的真实替换重启，必须人眼看着验。
- **主窗口关闭与外部打开**：点主窗口关闭按钮默认隐藏到托盘（配置 `close_to_tray`，默认 true；设置页「窗口 →
  关闭主窗口时隐藏到托盘」可关闭）。设为关闭时点 × 直接退出 VLite（走 `mygo.App.Quit()`，保存配置、
  退出托盘与剪贴板后台监听）；托盘不可用时关闭也直接退出。桌面/资源管理器双击文件到达已有实例时，
  若主窗口最小化或隐藏在托盘，会先 Restore/Show/Focus 主窗口再打开查看器；窗口本来可见时不打扰。
- 无窗口 UI 行为可用 `ui.NewTester` 验证（见 `internal/shell/view_test.go`、
  `internal/tools/viewer/ui/view_test.go`）。
- 各功能的实现细节与测试位置写在代码与测试里；需要历史决策背景时查 git 历史。

主线已稳定为 Go + MyGo 单二进制；需要恢复 Rust 版本时用 git 标签 `rust-pre-go-migration`。
