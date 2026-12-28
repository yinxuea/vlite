package clipboard

import (
	"sync"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
)

var (
	hotkeyMu      sync.Mutex
	registeredAcc string
)

// SyncGlobalHotkey 按配置同步快选小窗的全局热键；改变时注销旧热键再注册新热键。
// acc 为空（偏好 off）时只注销，不占用系统组合键。
func SyncGlobalHotkey(cfg core.ConfigWithLegacy, onTrigger func()) error {
	acc := domain.HotkeyAccelerator(store.LoadPrefs(cfg).QuickPickHotkey)
	hotkeyMu.Lock()
	defer hotkeyMu.Unlock()
	if acc == registeredAcc {
		return nil
	}
	if registeredAcc != "" {
		mygo.GlobalShortcut.Unregister(registeredAcc)
		registeredAcc = ""
	}
	if acc == "" || onTrigger == nil {
		return nil
	}
	if err := mygo.GlobalShortcut.Register(acc, onTrigger); err != nil {
		core.Warn("快选小窗热键 %s 注册失败（可能被其它程序占用）: %v", acc, err)
		return err
	}
	registeredAcc = acc
	core.Info("快选小窗全局热键已注册：%s", acc)
	return nil
}

// RegisteredHotkey 返回当前已注册的加速器字符串（供测试与诊断）。
func RegisteredHotkey() string {
	hotkeyMu.Lock()
	defer hotkeyMu.Unlock()
	return registeredAcc
}
