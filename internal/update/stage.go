package update

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MaxExeBytes 是暂存 exe 允许的最大解压体积（防止 zip 炸弹）。
const MaxExeBytes = 256 << 20

// StageZip 从发布 zip 中取出根目录的 vlite.exe，校验为 PE 文件后写到 outExe。
// 只读取固定名称的条目，不按压缩包里的路径落盘（无路径穿越面）。
func StageZip(zipPath, outExe string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开更新包失败: %w", err)
	}
	defer zr.Close()

	var entry *zip.File
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(name, "vlite.exe") {
			if entry != nil {
				return errors.New("更新包里有多个 vlite.exe，拒绝安装")
			}
			entry = f
		}
	}
	if entry == nil {
		return errors.New("更新包里没有找到 vlite.exe")
	}
	if entry.UncompressedSize64 > MaxExeBytes {
		return fmt.Errorf("更新包里的 vlite.exe 过大（%d 字节）", entry.UncompressedSize64)
	}
	rc, err := entry.Open()
	if err != nil {
		return fmt.Errorf("读取更新包失败: %w", err)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, MaxExeBytes+1))
	if err != nil {
		return fmt.Errorf("解压更新包失败: %w", err)
	}
	if len(data) > MaxExeBytes {
		return fmt.Errorf("更新包里的 vlite.exe 超过 %d 字节上限", MaxExeBytes)
	}
	if len(data) < 64 || !bytes.HasPrefix(data, []byte("MZ")) {
		return errors.New("更新包里的 vlite.exe 不是有效的 Windows 可执行文件")
	}

	if err := os.MkdirAll(filepath.Dir(outExe), 0o755); err != nil {
		return fmt.Errorf("创建更新目录失败: %w", err)
	}
	part := outExe + ".part"
	if err := os.WriteFile(part, data, 0o755); err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if err := os.Rename(part, outExe); err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("保存更新文件失败: %w", err)
	}
	return nil
}
