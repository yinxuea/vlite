// 工具装配：唯一需要同时认识所有工具切片的地方。
// 加新工具 = 在 buildRegistry 加一条 Descriptor、在 buildOpeners 加一个 opener。
package main

import (
	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/shell"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard"
	clipboardstore "github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	"github.com/yinxuea/vlite-go/internal/tools/video"
	videodomain "github.com/yinxuea/vlite-go/internal/tools/video/domain"
	"github.com/yinxuea/vlite-go/internal/tools/viewer"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

func buildRegistry() *tools.Registry {
	return tools.NewRegistry(viewer.Descriptor(), video.Descriptor(), clipboard.Descriptor())
}

func buildOpeners() map[string]tools.Opener {
	return map[string]tools.Opener{
		"images": viewer.NewOpener(viewer.OpenerDeps{
			ViewW: viewW, ViewH: viewH,
			ShortcutOverrides: func() map[string]string {
				if shellState == nil {
					return nil
				}
				return shellState.Config().ShortcutOverrides
			},
			ViewerPrefs: func() domain.ViewerPrefs {
				if shellState == nil {
					return domain.DefaultPrefs()
				}
				return domain.GetPrefs(shellState.Config())
			},
			SavePrefs: func(p domain.ViewerPrefs) {
				if shellState == nil {
					return
				}
				cfg := shellState.Config()
				domain.UpdatePrefs(&cfg, func(dst *domain.ViewerPrefs) { *dst = p })
				_ = shellState.SetConfig(cfg)
			},
			NoteOpened:       noteOpened,
			RestoreGeometry:  shell.RestoreGeometry,
			RememberGeometry: shell.RememberGeometry,
		}),
		"video": video.NewOpener(video.OpenerDeps{
			ShortcutOverrides: func() map[string]string {
				if shellState == nil {
					return nil
				}
				return shellState.Config().ShortcutOverrides
			},
			VideoPrefs: func() videodomain.VideoPrefs {
				if shellState == nil {
					return videodomain.DefaultPrefs()
				}
				return videodomain.GetPrefs(shellState.Config())
			},
			SavePrefs: func(p videodomain.VideoPrefs) {
				if shellState == nil {
					return
				}
				cfg := shellState.Config()
				videodomain.UpdatePrefs(&cfg, func(dst *videodomain.VideoPrefs) { *dst = p })
				_ = shellState.SetConfig(cfg)
			},
			NoteOpened: noteOpened,
			OpenPath: func(path string) {
				if openByToolFn != nil {
					openByToolFn("video", path)
				}
			},
			RestoreGeometry:  shell.RestoreGeometry,
			RememberGeometry: shell.RememberGeometry,
		}),
		"clipboard": clipboard.NewOpener(clipboard.OpenerDeps{
			ShortcutOverrides: func() map[string]string {
				if shellState == nil {
					return nil
				}
				return shellState.Config().ShortcutOverrides
			},
			LoadPayload: func() clipboardstore.Payload {
				if shellState == nil {
					return clipboardstore.Payload{}
				}
				return clipboardstore.Load(shellState.Config())
			},
			SavePayload:      saveClipboardPayload,
			DataDir:          shell.DataDir,
			QuickPickFn:      triggerQuickPick,
			RestoreGeometry:  shell.RestoreGeometry,
			RememberGeometry: shell.RememberGeometry,
		}),
	}
}

// saveClipboardPayload 把剪贴板状态写回底座配置并落盘；窗口与后台 Daemon 共用。
func saveClipboardPayload(p clipboardstore.Payload) {
	if shellState == nil {
		return
	}
	cfg := shellState.Config()
	if err := clipboardstore.Save(&cfg, p); err != nil {
		core.Error("保存剪贴板历史失败: %v", err)
		return
	}
	_ = shellState.SetConfig(cfg)
}
