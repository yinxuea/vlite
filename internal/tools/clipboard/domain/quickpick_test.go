package domain

import (
	"strings"
	"testing"
	"time"
)

func TestQuickPickHotkeys(t *testing.T) {
	if got := HotkeyAccelerator(DefaultPrefs().QuickPickHotkey); got != "Alt+V" {
		t.Fatalf("default accelerator = %q, want Alt+V", got)
	}
	if got := HotkeyAccelerator(QuickPickHotkeyOff); got != "" {
		t.Fatalf("off accelerator = %q, want empty", got)
	}
	cur := QuickPickHotkeyOff
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		cur = NextQuickPickHotkey(cur)
		seen[cur] = true
		if HotkeyLabel(cur) == "已关闭" && cur != QuickPickHotkeyOff {
			t.Errorf("no label for %s", cur)
		}
	}
	if len(seen) != 5 {
		t.Fatalf("hotkey cycle = %v, want 5 options", seen)
	}
	if !MatchesQuickPickHotkey("ALT+V", "alt+v") {
		t.Fatal("hotkey match should be case-insensitive")
	}
}

func TestQuickPickEntriesLimitAndPinned(t *testing.T) {
	h := &History{}
	now := time.Now()
	for i := 0; i < 20; i++ {
		h.Add(&Entry{Kind: KindText, Text: "item-" + itoa(i), At: now.Add(time.Duration(i) * time.Second)}, 100)
	}
	h.SetPin(map[string]bool{h.Entries[10].ID: true, h.Entries[11].ID: true, h.Entries[12].ID: true, h.Entries[13].ID: true}, true)
	got := QuickPickEntries(h, "", SortRecent)
	if len(got) != QuickPickLimit {
		t.Fatalf("len = %d, want %d", len(got), QuickPickLimit)
	}
	// 固定项最多 3 条排在最前。
	for i := 0; i < QuickPickPinnedLimit; i++ {
		if !got[i].Pinned {
			t.Fatalf("entry[%d] should be pinned", i)
		}
	}
	if got[QuickPickPinnedLimit].Pinned {
		t.Fatal("pinned limit exceeded")
	}
	filtered := QuickPickEntries(h, "item-1", SortRecent)
	if len(filtered) == 0 {
		t.Fatal("search should match")
	}
	for _, e := range filtered {
		if !strings.HasPrefix(e.Text, "item-1") {
			t.Errorf("unexpected match %q", e.Text)
		}
	}
}
