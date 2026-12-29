package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// MaxDownloadBytes 是单个更新包允许的最大体积（防止异常响应写满磁盘）。
const MaxDownloadBytes = 256 << 20

// DownloadFile 下载 rawURL 到 dest，并校验 SHA-256 与大小。
// 先写 dest+".part"，全部校验通过后再原子改名；任何失败都不会留下半成品。
// progress 可为空；total 未知时为 0。
func DownloadFile(ctx context.Context, client *http.Client, rawURL, dest, sha256hex string, expectedSize int64, progress func(done, total int64)) error {
	expected, ok := NormalizeDigest(sha256hex)
	if !ok {
		return errors.New("缺少有效的 SHA-256 校验值，拒绝下载")
	}
	if err := requireHTTPS(rawURL); err != nil {
		return err
	}
	if expectedSize > MaxDownloadBytes {
		return fmt.Errorf("更新包体积异常（%d 字节），超过上限", expectedSize)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("创建更新目录失败: %w", err)
	}
	part := dest + ".part"
	_ = os.Remove(part)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("构造下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "VLite")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := clientWithSecureRedirect(client).Do(req)
	if err != nil {
		return fmt.Errorf("下载更新失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新失败：HTTP %d", resp.StatusCode)
	}

	total := expectedSize
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	limit := int64(MaxDownloadBytes)
	if expectedSize > 0 {
		limit = expectedSize
	}

	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("创建更新文件失败: %w", err)
	}
	success := false
	defer func() {
		_ = f.Close()
		if !success {
			_ = os.Remove(part)
		}
	}()

	hasher := sha256.New()
	buf := make([]byte, 64<<10)
	var done int64
	reader := io.LimitReader(resp.Body, limit+1)
	for {
		n, rerr := reader.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > limit {
				return fmt.Errorf("更新包超过预期大小（%d 字节）", limit)
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return fmt.Errorf("写入更新文件失败: %w", werr)
			}
			_, _ = hasher.Write(buf[:n])
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return fmt.Errorf("下载更新中断: %w", rerr)
		}
	}
	if expectedSize > 0 && done != expectedSize {
		return fmt.Errorf("更新包大小不符：期望 %d 字节，实际 %d 字节", expectedSize, done)
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if got != expected {
		return fmt.Errorf("更新包 SHA-256 校验失败（期望 %s，实际 %s）", expected, got)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("写入更新文件失败: %w", err)
	}
	if err := os.Rename(part, dest); err != nil {
		return fmt.Errorf("保存更新文件失败: %w", err)
	}
	success = true
	return nil
}

func requireHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("更新地址不是有效的 HTTPS 地址: %s", strings.TrimSpace(raw))
	}
	return nil
}
