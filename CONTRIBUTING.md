# 贡献指南

感谢你考虑为 VLite 做贡献。项目只做 Windows，当前主线是 Go + MyGo。动手前请先读 [AGENTS.md](AGENTS.md)，它是仓库入口与硬性约定的唯一权威来源。

## 开始之前

- 环境：Windows 10/11、Go 1.27.3（见 `go.mod`）、MyGo `v1.0.0-beta.15`。
- UI 改动前先读技能 `.agents/skills/vlite-fluent-ui/SKILL.md`，统一走 Fluent 主题令牌，不要在页面里散落硬编码色值。
- 版本号只改 `internal/core/version.go` 与 `mygo.json` 两处（由 `cmd/vlite-go/version_test.go` 守卫）；未发布的改动不提前改版本号。

## 开发流程

1. 从 `main` 建分支（如 `feat/xxx`、`fix/xxx`）。
2. 本地开发可用 `dev.bat` 热重载；改源码自动重建重启。
3. 提交前必须通过闸门（与 CI 一致）：

```bash
gofmt -l .                                      # 应无输出
go vet ./internal/core ./internal/fluent ./internal/platform ./internal/tools ./internal/shell \
      ./internal/dev/... ./internal/tools/viewer/... ./internal/tools/video ./cmd/vlite-go
go test ./...
go build ./...
```

> `internal/platform/wic` 与 `internal/platform/comutil` 不进 `go vet`：COM vtable 调用必须把 `uintptr` 转成指针，`go vet` 的 unsafeptr 检查无法建模这类调用；由各自测试守护。

4. 提交信息用约定式格式：`feat:` / `fix:` / `docs:` / `refactor:` / `build:` / `chore:` 等，例如 `feat(viewer): 增加导航图`。
5. 发起 Pull Request，说明改动内容与验证方式；CI 为绿才能合并。

## 架构边界（务必遵守）

- **解码必须走 WIC 直解**（`internal/platform/wic`），不要退回 `ui.DecodeBitmapScaled`。
- **`internal/core` 保持纯领域**：不得依赖 MyGo / Win32 / 解码库。
- **状态与绘制分离**：几何放 `viewmath`，视图只绑定 Signal；状态变化后必须 `Repaint()`。
- **底座不得依赖具体工具**：`internal/shell/` 只依赖 `internal/core` + `internal/tools`；工具经注册表注入。
- **垂直切片**：新工具放 `internal/tools/<id>/`，自带 `descriptor.go` + `opener.go`；`domain/` 不得 import `ui/` 或 MyGo，`ui/` 不得 import 宿主或底座。
- **文件关联三处一致**：新增扩展名必须同时反映在 viewer domain、注册表和 `mygo.json`，`cmd/vlite-go/tools_test.go` 的漂移守卫会拦截不一致。
- **不要修改 `legacy/rust/`**：它是可恢复备份，所有改动都应发生在 Go 主线。

## 安全开发约定

- `exec.Command` 使用字面量程序名；动态 exe 用 `os.StartProcess`，避免命令注入。
- 文件写入在写入点就地做路径校验（basename + 白名单 + 固定目录拼接）。
- 不要提交本机数据目录、日志、构建产物或临时诊断文件（见 `.gitignore`）。

## 报告问题

用 GitHub Issues 提交，附上复现步骤、系统版本与相关日志（`vlite.log`）。
