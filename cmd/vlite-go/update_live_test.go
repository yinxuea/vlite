package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/update"
)

// TestLiveDownloadAndStage 是对真实 GitHub Release 的可选端到端冒烟测试：
// 设置 VLITE_LIVE_UPDATE_TEST=1 才运行（会下载约 9 MB 到临时目录，用完即删）。
// 验证：Latest → 资产选择 → SHA-256 解析 → 下载校验 → zip 暂存真实 vlite.exe。
func TestLiveDownloadAndStage(t *testing.T) {
	if os.Getenv("VLITE_LIVE_UPDATE_TEST") == "" {
		t.Skip("设置 VLITE_LIVE_UPDATE_TEST=1 才下载真实 Release 资产")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	rel, asset, newer, err := fetchLatestRelease(ctx)
	if err != nil {
		t.Fatalf("fetchLatestRelease: %v", err)
	}
	if !newer {
		t.Logf("当前版本 %s 已不低于最新版 %s，仍验证该资产的下载与暂存", core.Version, rel.Tag)
		// 直接下载最新版以覆盖下载链路。
		asset, err = update.SelectAsset(rel)
		if err != nil {
			t.Fatalf("SelectAsset: %v", err)
		}
	}
	staged, err := downloadAndStage(ctx, &pendingRelease{release: rel, asset: asset}, nil)
	if err != nil {
		t.Fatalf("downloadAndStage: %v", err)
	}
	// 文件落在系统临时目录 %TEMP%\VLite-updates 下；测试结束清掉所属版本目录。
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(staged)) })
	info, err := os.Stat(staged)
	if err != nil {
		t.Fatalf("stat staged: %v", err)
	}
	if info.Size() < 1<<20 {
		t.Fatalf("staged exe too small: %d bytes", info.Size())
	}
	f, err := os.Open(staged)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var head [2]byte
	if _, err := f.Read(head[:]); err != nil || string(head[:]) != "MZ" {
		t.Fatalf("staged exe is not a PE file: %q, %v", head[:], err)
	}
	t.Logf("latest=%s staged=%s size=%d", rel.Tag, staged, info.Size())
}
