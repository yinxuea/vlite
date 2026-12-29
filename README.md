# VLite

Windows 上的轻量图片查看器工具底座，当前主线为 **Go + MyGo**（GPU 自绘，纯 Go、无 cgo）。

- 底座窗口：工作台 / 最近文件 / 设置 / 文件关联 / 工具页，采用 Windows 11 Fluent（WinUI）风格
- 系统托盘：底座常驻通知区域，左键打开/激活主窗口（最小化或隐藏时恢复并置前），右键菜单直达工作台 / 最近文件 / 设置 / 已启用工具与剪贴板控制；关闭主窗口默认隐藏到托盘（可在设置页「窗口」改为直接退出），托盘菜单可退出
- 图片查看器：WIC 直解、缩放档位、小图不放大、平移、取色 HUD、翻页、快捷键、幻灯片、缩略图条、导航图、EXIF 方向、拖放打开、另存为 / 复制到 / 重命名 / 删除到回收站等
- 视频播放器：播放列表、进度预览、字幕（外挂与内嵌）、音轨选择、截图与字幕烧录、时间书签、倍速与迷你模式等
- 剪贴板：后台常驻系统托盘，关闭所有窗口仍持续记录文本 / 链接 / 文件 / 图片（支持开机自启，`--autostart` 静默驻留）；搜索筛选、时间与排序、固定、多选批量复制、右键菜单、双击复制、删除/清空可撤销、置顶、拖入文件与图片另存；详情页支持 `F2` 编辑文本 / 链接 / 文件路径并保存，Markdown / HTML / RTF / JSON / CSV / 日志 / YAML / TOML / INI / XML·SVG / SQL / 字幕（SRT·VTT·ASS）/ 代码自动渲染并可切换源码，复制单个 `.md/.html/.rtf/.txt/.json/.csv/.log/.log.1/.jsonl/.ndjson/.out/.err/.access/.yaml/.yml/.toml/.ini/.cfg/.conf/.env/.xml/.svg/.sql/.srt/.vtt/.ass/.docx/.xlsx/.pptx` 等文档文件时可直接预览渲染结果；日志支持普通行式（时间戳+级别）、Spring Boot / Logback、log4j、logfmt、JSON 日志 / JSON Lines、Docker json-file、Android logcat、syslog、Kubernetes CRI、Serilog、Apache/Nginx 访问日志与 IIS W3C（级别徽标着色：FATAL/ERROR 红、WARN 黄、INFO 蓝、SUCCESS 绿、DEBUG 青、TRACE 灰；正文 SQL 关键字/字符串/数字/注释与 JSON 键语法高亮；结构化字段 pid/app/thread/logger/duration 着色展示；堆栈续行归组），字幕按时间轴卡片展示；`Alt+V` 全局呼出 Win+V 风格置顶快选小窗（搜索 / ↑↓ 选择 / 单击或 Enter 即复制并关闭 / 顶部「钉住」后失焦不消失）；`vlite.exe clipboard` 或从底座工具页打开
- 数据存储：所有配置、窗口几何、剪贴板历史与图片密钥统一存进 `%LOCALAPPDATA%\VLite\vlite.db`（纯 Go SQLite，WAL + 事务 + 索引）；设置与剪贴板内容用 AES-256-GCM 加密，主密钥由 Windows DPAPI 保护。剪贴板支持全文搜索、分页、按类型/时间/常用排序查询，历史总预算 20MB 并自动淘汰最旧未固定条目；旧版 `config.json` / `geometry.json` / `data/*.json` 会在启动时自动迁移进 SQLite。
- 单二进制分发：配置 / 日志 / 窗口几何 / 剪贴板数据统一写在 `%LOCALAPPDATA%\VLite`（可用 `VLITE_DATA_DIR` 覆盖为任意绝对路径），不写入软件运行目录；旧版写在 exe 同级目录的数据会在启动时自动迁移
- 自动更新：设置页「更新」从 GitHub 公开仓库 `yinxuea/vlite` 的 Releases 检查新版本（优先走 Releases 页面通道，不占用 REST API 匿名限额；页面不可达时回退 API）、下载绿色包到系统临时目录 `%TEMP%\VLite-updates` 并校验 SHA-256，点「重启并安装」后由更新助手替换当前 exe 并重启（启动失败自动回滚）；左侧栏左下角常驻更新入口，显示是否最新/发现新版本/下载进度/更新已就绪/更新失败，点击跳到更新设置，并按状态直接给「下载更新」「重试下载」或「重启更新」快捷按钮；启动时自动检查只提示、不自动下载或安装，可在设置页关闭

## 界面预览

| 底座工作台 | 图片查看器 |
|---|---|
| ![VLite 工作台](docs/images/dashboard.png) | ![VLite 图片查看器](docs/images/viewer.png) |

> 当前版本见 `internal/core/version.go` 的 `core.Version`（与 `mygo.json` 同步）。原 Rust/GPUI 版本已归档到 `legacy/rust/`，详见 [AGENTS.md](AGENTS.md)。

## 环境要求

- Windows 10/11（WIC 直解依赖 Windows API，项目只做 Windows）
- Go 1.27.3（见 `go.mod`）
- MyGo `v1.0.0-beta.15`（见 `go.mod`）

## 构建与运行

```bash
# 编译全部包
go build ./...

# 发布用：纯 Go 单二进制（无 cgo）
CGO_ENABLED=0 go build -o vlite.exe ./cmd/vlite-go

# 全量测试（Windows 上 WIC 测试真实执行）
go test ./...

# 格式 / 静态检查（提交前闸门，见 AGENTS.md 第 10 条）
gofmt -l .
go vet ./internal/core ./internal/fluent ./internal/platform ./internal/tools ./internal/shell \
      ./internal/dev/... ./internal/tools/viewer/... ./internal/tools/video ./internal/update ./cmd/vlite-go
```

开发热重载（改源码自动重建重启）：

```bat
dev.bat
```

或等价命令：

```bash
go run -tags dev ./cmd/vlite-go
```

打包（`mygo build` 读根目录 `mygo.json`，产物在 `dist/`）：

```bash
mygo build
```

Windows 图标资源由 `cmd/vlite-go/vlite_resources.syso` 提供（图标 + DPI manifest + 版本信息），
裸 `go build` / `go run -tags dev` 也会自动链接。改了图标或版本号后需重新生成：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/gen_resources.ps1
```

## 文档

- [AGENTS.md](AGENTS.md) — 仓库入口与开发约定（**开发者先读**）
- [CHANGELOG.md](CHANGELOG.md) — 变更记录
- [CONTRIBUTING.md](CONTRIBUTING.md) — 贡献指南

## 许可

[MIT](LICENSE)
