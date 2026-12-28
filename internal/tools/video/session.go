// 视频窗口的活动会话：同进程内复用当前视频窗口，避免换片堆叠新窗口。
package video

import "sync"

// videoSession 是仍存活的视频窗口的换片入口；open 必须在主线程执行。
type videoSession struct {
	open func(path string)
}

var (
	sessionMu     sync.Mutex
	activeSession *videoSession
)

// registerVideoSession 登记当前活动视频窗口，返回注销凭据。
func registerVideoSession(open func(path string)) *videoSession {
	s := &videoSession{open: open}
	sessionMu.Lock()
	activeSession = s
	sessionMu.Unlock()
	return s
}

// unregisterVideoSession 仅在窗口仍是当前活动会话时注销，
// 避免旧窗口关闭时误清新窗口的会话。
func unregisterVideoSession(s *videoSession) {
	if s == nil {
		return
	}
	sessionMu.Lock()
	if activeSession == s {
		activeSession = nil
	}
	sessionMu.Unlock()
}

// currentVideoSession 返回当前可复用的视频窗口会话（没有则 nil）。
func currentVideoSession() *videoSession {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return activeSession
}
