# 安全政策

## 支持的版本

目前只有 `main` 分支的最新版本获得安全修复支持。请始终使用最新发布版。

## 报告漏洞

如果你发现安全漏洞，请**不要**公开提交 Issue 或 Pull Request。请通过 GitHub 的私有漏洞报告功能（Security 标签页的 "Report a vulnerability"）联系维护者，并提供：

- 漏洞类型与影响范围
- 复现步骤或最小示例
- 受影响版本 / 提交
- 可能的修复建议（如有）

## 响应时间

我们会尽快确认收到报告（通常 3 个工作日内），并在评估后给出修复计划。修复完成并发布后，会在安全公告中致谢报告者（除非你选择匿名）。

## 本项目的安全边界

- Windows 桌面应用，单二进制分发；配置 / 窗口几何 / 剪贴板历史统一写在 `%LOCALAPPDATA%\VLite\vlite.db`（可用 `VLITE_DATA_DIR` 覆盖），日志 `vlite.log` 与图片缓存 `clipboard-images/` 位于同目录，不写 exe 同级目录；旧运行目录数据启动时自动迁移并删除明文旧文件
- 文件关联与注册表写入仅写 HKCU；默认程序通过写 `UserChoice`（含与系统一致的校验 Hash）静默设置，写入后用 `AssocQueryStringW` 校验，系统拒绝时回退系统设置页
- 删除文件走回收站，不做不可逆删除
- 图片解码优先走 Windows WIC 直解；AVIF 在系统缺少 WIC 解码器时使用纯 Go 的 `github.com/gen2brain/gav1d` 兜底（32MP 像素预算保护）
- 设置与剪贴板内容用 AES-256-GCM 加密，主密钥由 Windows DPAPI 保护；可用 `VLITE_ENCRYPTION_KEY`（base64 32 字节）覆盖以便测试

## 安全开发约定

贡献前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [AGENTS.md](AGENTS.md) 的安全门禁章节：

- `exec.Command` 使用字面量程序名；动态 exe 用 `os.StartProcess`
- 文件写入在写入点就地做路径校验（basename + 白名单 + 固定目录拼接）
- 依赖更新走 `go.sum`，提交前通过 `go vet` / `go test` / `go build` 闸门
