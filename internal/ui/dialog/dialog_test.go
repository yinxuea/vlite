package dialog

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMessageHelpers(t *testing.T) {
	m := Message{Title: "无法打开视频", Detail: "文件已损坏", Technical: "0xc00d36d0", ActionLabel: "查看日志", OnAction: func() {}}
	if !m.HasTechnical() || !m.HasAction() {
		t.Fatal("expected technical info and action")
	}
	empty := Message{Title: "提示", Detail: "正文", ActionLabel: "查看日志"}
	if empty.HasTechnical() || empty.HasAction() {
		t.Fatal("missing callback must not render an action")
	}
}

func TestViewShowsTechnicalOnDemand(t *testing.T) {
	opened := false
	closed := false
	m := Message{
		Title:       "无法打开视频",
		Detail:      "请检查文件是否完整",
		Technical:   "video: Media Foundation could not play the video (error 4, 0xc00d36d0)",
		Kind:        Error,
		ActionLabel: "查看日志",
		OnAction:    func() { opened = true },
	}
	tech := ui.NewSignal(false)
	tt := ui.NewTester(view(m, tech, func() { closed = true }), 460, 320)
	tt.Frame()
	if !tt.HasText("无法打开视频") || !tt.HasText("请检查文件是否完整") || !tt.HasText("技术信息") {
		t.Fatalf("dialog missing primary text: %v", tt.Texts())
	}
	if tt.HasText(m.Technical) {
		t.Fatal("technical info should be collapsed by default")
	}
	if err := tt.Click("查看日志"); err != nil || !opened {
		t.Errorf("action button: err=%v opened=%v", err, opened)
	}
	// 点「技术信息」展开原始错误，点「知道了」关闭窗口。
	tech.Set(true)
	tt.Frame()
	if !tt.HasText(m.Technical) {
		t.Fatalf("technical info should be visible when expanded: %v", tt.Texts())
	}
	if err := tt.Click("知道了"); err != nil || !closed {
		t.Errorf("primary button: err=%v closed=%v", err, closed)
	}
}

func TestViewWithoutTechnicalOrAction(t *testing.T) {
	m := Message{Title: "提示", Detail: "一切正常", Kind: Info}
	tt := ui.NewTester(view(m, ui.NewSignal(false), func() {}), 460, 320)
	tt.Frame()
	if !tt.HasText("提示") || !tt.HasText("一切正常") || !tt.HasText("知道了") {
		t.Fatalf("dialog missing text: %v", tt.Texts())
	}
	if tt.HasText("技术信息") || tt.HasText("查看日志") {
		t.Fatalf("unexpected optional controls: %v", tt.Texts())
	}
}
