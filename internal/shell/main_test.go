package shell

import (
	"os"
	"testing"
)

// TestMain 把所有 shell 测试的数据目录隔离到临时目录，
// 避免 AppState.Save / 几何记忆等测试写入真实的 %LOCALAPPDATA%\VLite。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vlite-shell-test-")
	if err != nil {
		panic(err)
	}
	old, had := os.LookupEnv("VLITE_DATA_DIR")
	_ = os.Setenv("VLITE_DATA_DIR", dir)
	code := m.Run()
	if had {
		_ = os.Setenv("VLITE_DATA_DIR", old)
	} else {
		_ = os.Unsetenv("VLITE_DATA_DIR")
	}
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
