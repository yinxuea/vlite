package domain

import (
	"math"
	"testing"
)

// 书签新增/移除按 ±1 秒吸附，去重、排序与上限都生效。
func TestToggleBookmark(t *testing.T) {
	var list []Bookmark
	var added bool
	for _, at := range []float64{12.4, 45, 90} {
		list, added = ToggleBookmark(list, at, 120)
		if !added {
			t.Fatalf("at %.1f should add bookmark", at)
		}
	}
	want := []float64{12.4, 45, 90}
	if len(list) != len(want) {
		t.Fatalf("list = %+v, want %v", list, want)
	}
	for i, w := range want {
		if math.Abs(list[i].Seconds-w) > 0.01 {
			t.Errorf("[%d] = %.2f, want %.2f", i, list[i].Seconds, w)
		}
	}
	if list[0].Clock() != "0:12" || list[2].Clock() != "1:30" {
		t.Errorf("clock = %q / %q", list[0].Clock(), list[2].Clock())
	}
	// 在 12.4 附近 ±1 秒切换：先移除，再新增 12.8。
	list, added = ToggleBookmark(list, 12.8, 120)
	if added || len(list) != 2 || list[0].Seconds != 45 || list[1].Seconds != 90 {
		t.Fatalf("near 12.4 should remove it: added=%v list=%+v", added, list)
	}
	list, added = ToggleBookmark(list, 12.8, 120)
	if !added || len(list) != 3 || math.Abs(list[0].Seconds-12.8) > 0.01 {
		t.Fatalf("toggle add again: added=%v list=%+v", added, list)
	}
	// 非法时间不改动列表。
	if _, ok := ToggleBookmark(list, math.NaN(), 120); ok {
		t.Error("NaN should not add")
	}
	if _, ok := ToggleBookmark(list, -1, 120); ok {
		t.Error("negative should not add")
	}
}

// SanitizeBookmarks 清理非法条目、超出时长、重复与超额；上限保留靠后的最近标记。
func TestSanitizeBookmarks(t *testing.T) {
	list := []Bookmark{
		{Seconds: math.NaN()}, {Seconds: -5}, {Seconds: 200},
		{Seconds: 30}, {Seconds: 30.04}, {Seconds: 10}, {Seconds: 50},
	}
	got := SanitizeBookmarks(list, 120, 2)
	if len(got) != 2 || got[0].Seconds != 30 || got[1].Seconds != 50 {
		t.Fatalf("SanitizeBookmarks = %+v", got)
	}
	if got := SanitizeBookmarks(list, 120, 0); got != nil {
		t.Errorf("limit 0 = %+v", got)
	}
	if BookmarkIndexNear(got, 30.3, 1) != 0 || BookmarkIndexNear(got, 12, 1) != -1 {
		t.Error("BookmarkIndexNear mismatch")
	}
}

// NextBookmark 双向跳转并回绕，跳过当前位置吸附范围内的书签。
func TestNextBookmark(t *testing.T) {
	list := []Bookmark{{Seconds: 10}, {Seconds: 30}, {Seconds: 60}}
	if b, ok := NextBookmark(list, 10, 1, 1); !ok || b.Seconds != 30 {
		t.Errorf("from 10 forward = %+v, %v", b, ok)
	}
	if b, ok := NextBookmark(list, 90, 1, 1); !ok || b.Seconds != 10 {
		t.Errorf("from 90 wrap forward = %+v, %v", b, ok)
	}
	if b, ok := NextBookmark(list, 10, -1, 1); !ok || b.Seconds != 60 {
		t.Errorf("from 10 wrap backward = %+v, %v", b, ok)
	}
	if b, ok := NextBookmark(list, 40, -1, 1); !ok || b.Seconds != 30 {
		t.Errorf("from 40 backward = %+v, %v", b, ok)
	}
	if b, ok := NextBookmark(list, 20, 0, 1); ok || b.Seconds != 0 {
		t.Errorf("dir 0 = %+v, %v", b, ok)
	}
	if _, ok := NextBookmark(nil, 10, 1, 1); ok {
		t.Error("empty list should return false")
	}
}

// BookmarkRatios 把秒数映射为 [0,1] 比例，时长未知时为空。
func TestBookmarkRatios(t *testing.T) {
	list := []Bookmark{{Seconds: 0}, {Seconds: 30}, {Seconds: 60}, {Seconds: 120}}
	got := BookmarkRatios(list, 120)
	if len(got) != 4 || got[0] != 0 || got[2] != 0.5 || got[3] != 1 {
		t.Fatalf("BookmarkRatios = %v", got)
	}
	if got := BookmarkRatios(list, 0); len(got) != 0 {
		t.Errorf("unknown duration = %v", got)
	}
}
