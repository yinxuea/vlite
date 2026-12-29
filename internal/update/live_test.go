package update

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveGitHubLatest 是对真实 GitHub 公开仓库的可选冒烟测试：
// 设置 VLITE_LIVE_UPDATE_TEST=1 才运行，避免 CI 依赖外网。它验证四件事：
// 能通过网页通道（不消耗 API 额度）取到最新正式 Release、能比较版本、能选到 Windows x64 资产、
// 能从 Release 的 SHA256SUMS.txt 解析 SHA-256。
func TestLiveGitHubLatest(t *testing.T) {
	if os.Getenv("VLITE_LIVE_UPDATE_TEST") == "" {
		t.Skip("设置 VLITE_LIVE_UPDATE_TEST=1 才访问真实 GitHub API")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := NewClient("test")
	rel, err := c.LatestWeb(ctx)
	if err != nil {
		t.Fatalf("LatestWeb: %v", err)
	}
	if _, err := IsNewer(rel.Tag, "0.0.0"); err != nil {
		t.Fatalf("IsNewer(%q): %v", rel.Tag, err)
	}
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatalf("SelectAsset(%q): %v", rel.Tag, err)
	}
	digest, err := ResolveDigest(ctx, c, rel, asset)
	if err != nil {
		t.Fatalf("ResolveDigest(%q): %v", asset.Name, err)
	}
	t.Logf("latest=%s asset=%s size=%d sha256=%s", rel.Tag, asset.Name, asset.Size, digest)
}
