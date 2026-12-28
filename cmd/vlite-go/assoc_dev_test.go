package main

import "testing"

// dev 构建禁止写系统文件关联，但允许移除/还原，便于清理已写坏的关联。
func TestDevAssocBlocked(t *testing.T) {
	cases := map[string]bool{
		"register":      devBuild,
		"set-default":   devBuild,
		"unregister":    false,
		"restore:.png":  false,
		"open-settings": false,
	}
	for action, want := range cases {
		if got := devAssocBlocked(action); got != want {
			t.Errorf("devAssocBlocked(%q) = %v, want %v (devBuild=%v)", action, got, want, devBuild)
		}
	}
}
