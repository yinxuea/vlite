package update

import (
	"os"
	"path/filepath"
)

// UpdatesDir 是更新压缩包与暂存 exe 的固定目录：系统临时目录下的 VLite-updates。
// 不放在应用数据目录（%LOCALAPPDATA%\VLite）或 exe 所在目录；系统清理临时文件后暂存丢失时，
// 安装前会提示更新包已不存在并允许重新下载。
func UpdatesDir() string {
	return filepath.Join(os.TempDir(), "VLite-updates")
}
