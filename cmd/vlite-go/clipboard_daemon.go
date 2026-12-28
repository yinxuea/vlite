package main

import (
	"github.com/yinxuea/vlite-go/internal/shell"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard"
	clipboardstore "github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	clipboardui "github.com/yinxuea/vlite-go/internal/tools/clipboard/ui"
)

var clipboardDaemon *clipboard.Daemon

// startClipboardDaemon 启动进程级剪贴板后台监听，不随窗口关闭而停止。
func startClipboardDaemon() {
	clipboardDaemon = clipboard.StartDaemon(
		clipboardui.MyGoBackend{},
		shell.DataDir(),
		func() clipboardstore.Payload {
			if shellState == nil {
				return clipboardstore.Payload{}
			}
			return clipboardstore.Load(shellState.Config())
		},
		saveClipboardPayload,
	)
}
