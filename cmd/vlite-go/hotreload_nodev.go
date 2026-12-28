//go:build !dev

package main

// devBuild 标记非开发构建（发布/普通 go build），可参与启动自动文件关联注册。
const devBuild = false

// maybeRunHotReload 在正式构建中是空操作，热重载链路不进发布包。
func maybeRunHotReload([]string) {}
