//go:build dev

package main

import (
	"log"
	"os"

	"github.com/yinxuea/vlite-go/internal/dev/hotreload"
)

// devBuild 标记开发构建：不参与启动自动文件关联注册，
// 避免把临时目录里的热重载 exe 写成用户默认程序。
const devBuild = true

// maybeRunHotReload 在 dev 构建下把进程拆成“监督者 + 应用子进程”：
// 监督者监听源码、重建并重启；子进程跳过这里，走正常 main 流程。
// 用法：go run -tags dev ./cmd/vlite-go
func maybeRunHotReload(args []string) {
	// 子进程，或文件关联等外部入口直接拉起了热重载产物 exe：
	// 后者不能再进监督循环（会试图覆盖正在运行的自身），应走主流程交给单实例转发。
	if os.Getenv(hotreload.MarkerEnv) == "1" || hotreload.IsSupervisorOutput() {
		return
	}
	if err := hotreload.Run(hotreload.Config{}, args); err != nil {
		log.Fatalf("热重载失败: %v", err)
	}
	os.Exit(0)
}
