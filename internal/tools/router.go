// Package host 是宿主外壳：CLI 路由与「按 id 分发」。对应 Rust 的
// src/main.rs::parse_open_arg + src/tool_registry.rs。纯路由逻辑可无窗口单测；
// MyGo 的 OnOpenFile / 单实例接线在 cmd/vlite-go 的 main 包里。
//
// 工具元数据在 tool.go 的 Registry 里集中声明，本文件只做解析，不自带硬编码工具表。
package tools

import (
	"path/filepath"
	"strings"
)

// OpenRequest 是一次打开请求，对应 Rust 的 OpenRequest{path, tool, disabled}。
type OpenRequest struct {
	Path     string
	Tool     string // 目标工具 id："images" / "" 表示按扩展名推断
	Disabled bool
	Reason   string // 禁用提示文案
}

// defaultRegistry 供包级便捷函数使用；显式装配的宿主可自建 Registry 并调其方法。
var defaultRegistry = BuiltinRegistry()

// ParseOpenArgsWith 用指定注册表解析命令行参数，等价于 Rust parse_open_arg。
//   - ProgID / 别名命中工具 → 按该工具打开，余下第一个非命令参数作文件
//   - 未命中但参数是已注册扩展名的文件 → 推断工具（只选能打开的）
//   - 命中已禁用工具 → Disabled=true，带可见提示
func ParseOpenArgsWith(reg *Registry, args []string) OpenRequest {
	var req OpenRequest
	var tool *Tool
	var filepathArg string

	for _, arg := range args {
		if strings.HasPrefix(arg, "--open=") {
			id := strings.TrimPrefix(arg, "--open=")
			if t, ok := reg.ByID(id); ok {
				tt := t
				tool = &tt
			}
			continue
		}
		if t, ok := reg.ByCommand(arg); ok {
			tt := t
			tool = &tt
			continue
		}
		if filepathArg == "" && looksLikeFile(arg) {
			filepathArg = arg
		}
	}

	if tool != nil && !tool.Enabled {
		req.Disabled = true
		name := tool.Name
		if name == "" {
			name, _ = reg.KnownToolName(tool.ID)
		}
		if name == "" {
			name = tool.ID
		}
		req.Reason = "工具 " + name + " 未启用（构建时未打开）"
		req.Tool = tool.ID
		req.Path = filepathArg
		return req
	}

	if tool != nil {
		req.Tool = tool.ID
	} else if filepathArg != "" {
		if t, ok := reg.ByExtension(filepathArg); ok {
			req.Tool = t.ID
		}
	}
	req.Path = filepathArg
	return req
}

// ParseOpenArgs 用内置注册表解析，保持原有包级 API 不变。
func ParseOpenArgs(args []string) OpenRequest {
	return ParseOpenArgsWith(defaultRegistry, args)
}

// ClaimableExtensions 返回当前启用工具能接管的扩展名（不带点）。
// 首次启动只接管真能打开的类型，绝不挂没实现的能力。
func ClaimableExtensions() []string { return defaultRegistry.ClaimableExtensions() }

// KnownToolName 是注册表 KnownToolName 的包级便捷包装。
func KnownToolName(cmd string) (string, bool) { return defaultRegistry.KnownToolName(cmd) }

// looksLikeFile 粗判一个参数是不是文件路径（含扩展名且非空）。
// 真机会用 OS 侧存在性确认，这里只做路由层的字符串判断。
func looksLikeFile(arg string) bool {
	if arg == "" || strings.HasPrefix(arg, "-") {
		return false
	}
	return filepath.Ext(arg) != ""
}
