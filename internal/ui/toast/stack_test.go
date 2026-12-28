package toast

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestStackPushAndCapacity(t *testing.T) {
	st := New(2)
	t0 := time.Now()
	st.PushAt(t0, "第一条")
	st.PushAt(t0.Add(time.Second), "第二条")
	st.PushAt(t0.Add(2*time.Second), "第三条")
	items := st.Items()
	if len(items) != 2 || items[0].Text != "第二条" || items[1].Text != "第三条" {
		t.Fatalf("items = %v, want [第二条 第三条]", items)
	}
	if items[0].ID == items[1].ID || items[1].ID <= items[0].ID {
		t.Errorf("IDs not increasing: %d, %d", items[0].ID, items[1].ID)
	}
	if items[0].Duration != DefaultDuration {
		t.Errorf("duration = %v, want %v", items[0].Duration, DefaultDuration)
	}
}

func TestStackExpiryAndHover(t *testing.T) {
	st := New(4)
	t0 := time.Now()
	st.PushAt(t0, "普通", WithDuration(time.Second))
	id := st.PushAt(t0, "带按钮", WithDuration(2*time.Second),
		WithActions(Action{Label: "打开截图", OnClick: func() error { return nil }}))
	if st.Tick(t0.Add(500 * time.Millisecond)) {
		t.Fatal("nothing expired yet")
	}
	if len(st.Items()) != 2 {
		t.Fatalf("items = %v", st.Items())
	}
	st.SetHovered(id, true)
	if !st.Tick(t0.Add(3*time.Second)) || len(st.Items()) != 1 || st.Items()[0].ID != id {
		t.Fatalf("hovered item should stay: %v", st.Items())
	}
	st.SetHovered(id, false)
	// 移开后重新计时，此时以当前时间为准。
	if st.Tick(time.Now().Add(time.Second)) || len(st.Items()) != 1 {
		t.Fatal("hover leave should reset expiry timer")
	}
	if !st.Tick(time.Now().Add(3*time.Second)) || len(st.Items()) != 0 {
		t.Fatal("item should expire after hover leaves")
	}
	st.Clear()
	if got := st.Version(); got == 0 {
		t.Error("version should advance")
	}
}

func TestStackViewStacksAndActions(t *testing.T) {
	st := New(3)
	clicked := ""
	st.Push("第一句")
	st.Push("截图成功", WithDuration(ActionDuration),
		WithActions(Action{Label: "打开截图", Tooltip: "默认程序", OnClick: func() error {
			clicked = "file"
			return nil
		}}, Action{Label: "打开截图文件夹", OnClick: func() error {
			return errors.New("忽略")
		}}))
	tt := ui.NewTester(st.View(88), 960, 600)
	tt.Frame()
	if !tt.HasText("第一句") || !tt.HasText("截图成功") ||
		!tt.HasText("打开截图") || !tt.HasText("打开截图文件夹") {
		t.Fatalf("toast stack missing text: %v", tt.Texts())
	}
	if err := tt.Click("打开截图"); err != nil || clicked != "file" {
		t.Errorf("action click: err=%v clicked=%q", err, clicked)
	}
	// 第一条过期后第二条仍在，且按钮随之消失。
	st.Tick(time.Now().Add(DefaultDuration + time.Second))
	tt.Frame()
	if tt.HasText("第一句") || !tt.HasText("截图成功") {
		t.Errorf("expired item should disappear: %v", tt.Texts())
	}
}
