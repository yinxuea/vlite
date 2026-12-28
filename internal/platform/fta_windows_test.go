//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Hash 算法与真实 UserChoice 键校验：用当前用户真实存在的 UserChoice 条目
// 重算 Hash，必须与系统写的一致（算法错了 Windows 会丢弃关联）。
func TestComputeUserChoiceHashMatchesSystem(t *testing.T) {
	sid, err := currentUserSID()
	if err != nil || sid == "" {
		t.Skipf("no SID: %v", err)
	}
	exts := []string{".png", ".jpg", ".bmp", ".gif", ".txt"}
	checked := 0
	for _, ext := range exts {
		k, err := registry.OpenKey(registry.CURRENT_USER, userChoicePath(ext), registry.READ)
		if err != nil {
			continue
		}
		prog, _, _ := k.GetStringValue("ProgId")
		hash, _, _ := k.GetStringValue("Hash")
		ft, err := keyLastWriteTicks(k)
		k.Close()
		if err != nil || prog == "" || hash == "" {
			continue
		}
		got := computeUserChoiceHash(ext, sid, prog, regdateOf(ft))
		if got != hash {
			t.Errorf("%s: computed %q, system %q (prog=%q)", ext, got, hash, prog)
		}
		checked++
	}
	if checked == 0 {
		t.Skip("no UserChoice entries on this machine to verify against")
	}
	t.Logf("verified %d real UserChoice entries", checked)
}

// 端到端：在临时扩展名上走 静默设默认 → 状态可读 → 静默还原，不碰用户真实扩展名。
func TestSilentSetDefaultAndRestoreOnTempExt(t *testing.T) {
	const ext = ".vlitetestgo-selftest"
	const bare = "vlitetestgo-selftest"
	const prog = "VLite.Image"
	// 测试不依赖本机此前是否注册过 VLite.Image：临时把 command 指向一个
	// 名为 vlite*.exe 的测试文件，结束时恢复原值，避免宿主机注册表残缺导致误报。
	cmdPath := `Software\Classes\` + prog + `\shell\open\command`
	oldCmd, oldCmdFound := "", false
	if k, err := registry.OpenKey(registry.CURRENT_USER, cmdPath, registry.QUERY_VALUE); err == nil {
		oldCmd, _, _ = k.GetStringValue("")
		oldCmdFound = true
		k.Close()
	}
	cleanup := func() {
		if oldCmdFound {
			if k, _, err := registry.CreateKey(registry.CURRENT_USER, cmdPath, registry.SET_VALUE); err == nil {
				_ = k.SetStringValue("", oldCmd)
				k.Close()
			}
		} else {
			_ = registry.DeleteKey(registry.CURRENT_USER, cmdPath)
		}
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\VLite.Capabilities\FileAssociations`, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue(ext)
			k.Close()
		}
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+ext+`\OpenWithProgids`)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\Classes\`+ext)
		_ = deleteTree(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\`+ext)
	}
	cleanup()
	defer cleanup()

	fakeExe := filepath.Join(t.TempDir(), "vlite.exe")
	if err := os.WriteFile(fakeExe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, cmdPath, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("", `"`+fakeExe+`" %1`)
		k.Close()
	} else {
		t.Fatalf("create test command key: %v", err)
	}

	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\VLite.Capabilities\FileAssociations`, registry.SET_VALUE); err != nil {
		t.Skipf("capabilities not registered on this machine: %v", err)
	} else {
		_ = k.SetStringValue(ext, prog)
		k.Close()
	}
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+ext, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("", prog)
		k.Close()
	}
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+ext+`\OpenWithProgids`, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue(prog, "")
		k.Close()
	}

	failed := SetDefaultAssociations(prog, []string{ext})
	if len(failed) > 0 {
		t.Fatalf("SetDefaultAssociations failed: %v (resolved=%q)", failed, resolvedExe(ext))
	}
	st := QueryAssocStatus([]string{ext})[bare]
	if !st.HasUserChoice || !strings.EqualFold(st.UserChoiceID, prog) {
		t.Errorf("status after set = %+v, want UserChoice %s", st, prog)
	}

	// 还原到备份的 pngfile：静默写回。
	if err := RestoreDefault(ext, prog, "pngfile"); err != nil {
		t.Fatal(err)
	}
	st = QueryAssocStatus([]string{ext})[bare]
	if !st.HasUserChoice || !strings.EqualFold(st.UserChoiceID, "pngfile") {
		t.Errorf("status after restore = %+v, want UserChoice pngfile", st)
	}

	// 无备份还原：清掉 UserChoice 与我们的登记（不碰上一次还原留下的 previous）。
	if err := RestoreDefault(ext, prog, ""); err != nil {
		t.Fatal(err)
	}
	st = QueryAssocStatus([]string{ext})[bare]
	if st.HasUserChoice {
		t.Errorf("UserChoice should be cleared: %+v", st)
	}
	if strings.EqualFold(st.DefaultProgID, prog) {
		t.Errorf("Classes default should no longer point to us: %+v", st)
	}
}
