package update

import "testing"

func TestParseHelperArgs(t *testing.T) {
	if _, ok := ParseHelperArgs(nil); ok {
		t.Error("no args should not be helper mode")
	}
	if _, ok := ParseHelperArgs([]string{"--open=images", "a.png"}); ok {
		t.Error("normal args should not be helper mode")
	}
	req, ok := ParseHelperArgs([]string{"--apply-update=C:\\Apps\\vlite.exe", "--update-wait-pid=1234", "--update-token=0123456789abcdef0123456789abcdef"})
	if !ok {
		t.Fatal("helper flag should enable helper mode")
	}
	if req.Target != `C:\Apps\vlite.exe` || req.WaitPID != 1234 || req.Token != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("req = %+v", req)
	}
	// 带 = 的路径要完整保留。
	req, ok = ParseHelperArgs([]string{`--apply-update=C:\dir with=equals\vlite.exe`})
	if !ok || req.Target != `C:\dir with=equals\vlite.exe` || req.WaitPID != 0 {
		t.Fatalf("req = %+v, ok=%v", req, ok)
	}
	// 只有标志没有值：仍然进入助手模式，由 RunApplyHelper 报错，不能误当普通启动。
	req, ok = ParseHelperArgs([]string{"--apply-update"})
	if !ok || req.Target != "" {
		t.Fatalf("bare flag should be helper mode with empty target: %+v, ok=%v", req, ok)
	}
	// 非法 pid 忽略，不 panic。
	req, ok = ParseHelperArgs([]string{"--apply-update=C:\\vlite.exe", "--update-wait-pid=abc"})
	if !ok || req.WaitPID != 0 {
		t.Fatalf("bad pid should be ignored: %+v", req)
	}
	// 超出 uint32 的 pid 忽略。
	req, ok = ParseHelperArgs([]string{"--apply-update=C:\\vlite.exe", "--update-wait-pid=999999999999"})
	if !ok || req.WaitPID != 0 {
		t.Fatalf("out-of-range pid should be ignored: %+v", req)
	}
}
