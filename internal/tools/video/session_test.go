package video

import "testing"

// 活动会话只保留最近打开的视频窗口；旧窗口关闭不得误清新会话。
func TestVideoSessionRegisterAndUnregister(t *testing.T) {
	unregisterVideoSession(nil)
	if currentVideoSession() != nil {
		t.Fatal("初始不应有活动会话")
	}
	first := registerVideoSession(func(string) {})
	if currentVideoSession() != first {
		t.Fatal("首个会话未登记")
	}
	second := registerVideoSession(func(string) {})
	if currentVideoSession() != second {
		t.Fatal("新会话应替换旧会话")
	}
	unregisterVideoSession(first)
	if currentVideoSession() != second {
		t.Fatal("旧窗口注销不应清掉当前会话")
	}
	unregisterVideoSession(second)
	if currentVideoSession() != nil {
		t.Fatal("当前窗口注销后不应残留会话")
	}
}
