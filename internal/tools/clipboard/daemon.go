// 剪贴板后台常驻监听：与任何窗口无关，只要 VLite 进程在运行（哪怕关掉全部窗口）
// 就持续记录系统剪贴板。MyGo 的 OnChanged 挂在应用级隐藏窗口上，因此不依赖 UI。
package clipboard

import (
	"sync"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	clipboardui "github.com/yinxuea/vlite-go/internal/tools/clipboard/ui"
)

// Daemon 持有后台捕获状态；所有方法可在主线程调用，内部加锁以支持测试并发。
type Daemon struct {
	mu      sync.Mutex
	backend clipboardui.ClipboardBackend
	dataDir string
	load    func() store.Payload
	save    func(store.Payload)

	payload     store.Payload
	rev         uint64
	initialized bool
	off         func()
}

// StartDaemon 注册系统剪贴板监听并立即返回；Stop 在退出时注销监听。
func StartDaemon(
	backend clipboardui.ClipboardBackend,
	dataDir string,
	load func() store.Payload,
	save func(store.Payload),
) *Daemon {
	d := &Daemon{backend: backend, dataDir: dataDir, load: load, save: save}
	d.reload()
	if backend != nil {
		off, err := backend.Watch(func() { d.Capture() })
		if err != nil {
			core.Warn("剪贴板后台监听启动失败: %v", err)
		} else {
			d.off = off
			core.Info("剪贴板后台监听已启动")
		}
	}
	return d
}

// Stop 注销系统剪贴板监听。
func (d *Daemon) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.off != nil {
		d.off()
		d.off = nil
	}
}

// reload 在配置版本变化时重新载入偏好、历史与暂停状态，
// 保证设置页修改、窗口内删除/清空、托盘暂停都能即时生效而不互相覆盖。
func (d *Daemon) reload() {
	cur := store.Revision()
	if d.initialized && cur == d.rev {
		return
	}
	if d.load != nil {
		d.payload = d.load()
		d.payload.Prefs = d.payload.Prefs.Normalize()
	}
	d.rev = cur
	d.initialized = true
}

func (d *Daemon) persist() {
	if d.save != nil {
		d.save(d.payload)
	}
	d.rev = store.Revision()
}

// Capture 读取一次系统剪贴板并按偏好加入历史；返回是否新增条目。
func (d *Daemon) Capture() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reload()
	if d.backend == nil || d.payload.Paused || !d.payload.Prefs.AutoCapture {
		return false
	}
	item, err := d.backend.Snapshot()
	if err != nil {
		return false
	}
	added, _ := clipboardui.AppendCaptured(&d.payload, item, d.dataDir)
	if !added {
		return false
	}
	d.persist()
	return true
}

// Paused 返回当前后台捕获是否暂停。
func (d *Daemon) Paused() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reload()
	return d.payload.Paused
}

// SetPaused 切换捕获暂停并持久化，窗口与托盘共享同一状态。
func (d *Daemon) SetPaused(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reload()
	if d.payload.Paused == on {
		return
	}
	d.payload.Paused = on
	d.persist()
	if on {
		core.Info("剪贴板后台捕获已暂停")
	} else {
		core.Info("剪贴板后台捕获已恢复")
	}
}
