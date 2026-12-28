// Package shell 的路径约定：配置、日志、窗口状态、剪贴板数据全部统一放在
// %LOCALAPPDATA%\VLite（Windows 用户数据目录），不再写入 exe 运行目录。
// VLITE_DATA_DIR 环境变量（绝对路径）可覆盖默认位置，便于测试或便携场景。
package shell

import (
	"io"
	"os"
	"path/filepath"
	"time"
)

const appName = "VLite"

// DataDir 返回配置、日志、窗口状态与工具数据统一存放的目录。
func DataDir() string {
	if dir := os.Getenv("VLITE_DATA_DIR"); dir != "" && filepath.IsAbs(dir) {
		return dir
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, appName)
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, appName)
	}
	return filepath.Join(os.TempDir(), appName)
}

// ConfigPath 返回 config.json 路径。
func ConfigPath() string { return filepath.Join(DataDir(), "config.json") }

// MigrateLegacyData 把旧版写在 exe 同级目录的配置/数据/日志/几何迁到统一数据目录。
// 返回迁移的项数；0 表示无需迁移或迁移失败（失败不影响启动）。
func MigrateLegacyData() int {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	return migrateLegacyData(filepath.Dir(exe), DataDir())
}

// migrateLegacyData 是迁移的纯文件操作实现，便于测试注入目录。
// 旧版运行目录里的数据是当前正在使用的数据，因此同名项同时存在时以旧运行目录为准，
// 新目录里的旧副本先移到 legacy/ 下备份；迁移成功后旧运行目录中的项会被移走。
func migrateLegacyData(oldDir, newDir string) int {
	oldDir = filepath.Clean(oldDir)
	newDir = filepath.Clean(newDir)
	if oldDir == newDir {
		return 0
	}
	if _, err := os.Stat(oldDir); err != nil {
		return 0
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return 0
	}
	moved := 0
	for _, name := range []string{"config.json", "geometry.json"} {
		src := filepath.Join(oldDir, name)
		dst := filepath.Join(newDir, name)
		if !fileExists(src) {
			continue
		}
		if !fileExists(dst) {
			if movePath(src, dst) == nil {
				moved++
			}
			continue
		}
		if backupPath(dst, newDir, name) && movePath(src, dst) == nil {
			moved++
		}
	}
	if migrateLog(filepath.Join(oldDir, "vlite.log"), filepath.Join(newDir, "vlite.log")) {
		moved++
	}
	for _, name := range []string{"data", "clipboard-images"} {
		src := filepath.Join(oldDir, name)
		dst := filepath.Join(newDir, name)
		if !dirExists(src) {
			continue
		}
		if !dirExists(dst) {
			if movePath(src, dst) == nil {
				moved++
			}
			continue
		}
		if backupPath(dst, newDir, name) && movePath(src, dst) == nil {
			moved++
		}
	}
	return moved
}

// migrateLog 合并旧运行目录日志到新数据目录：新日志不存在时直接移动；
// 已存在时追加旧日志再删除旧文件，避免覆盖/重命名正在被其他进程打开的日志。
func migrateLog(src, dst string) bool {
	if !fileExists(src) {
		return false
	}
	if !fileExists(dst) {
		return movePath(src, dst) == nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return false
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return false
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return false
	}
	return os.Remove(src) == nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// backupPath 把 path 移到 <newDir>/legacy/ 下，保留原文件名并加时间戳避免覆盖。
func backupPath(path, newDir, name string) bool {
	legacy := filepath.Join(newDir, "legacy")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		return false
	}
	stamp := time.Now().Format("20060102-150405")
	dst := filepath.Join(legacy, name+"."+stamp)
	for i := 1; fileExists(dst) || dirExists(dst); i++ {
		dst = filepath.Join(legacy, name+"."+stamp+"-"+itoa(i))
	}
	return movePath(path, dst) == nil
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// movePath 优先 rename；跨卷等失败时递归复制后删除源。
func movePath(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyPath(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copyPath(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return copyFile(src, dst)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		if err := copyPath(filepath.Join(src, ent.Name()), filepath.Join(dst, ent.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if info, err := os.Stat(src); err == nil {
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
	return nil
}
