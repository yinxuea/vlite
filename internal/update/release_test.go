package update

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const sampleReleaseJSON = `{
  "tag_name": "v0.2.0",
  "name": "VLite v0.2.0",
  "body": "更新说明",
  "html_url": "https://github.com/yinxuea/vlite/releases/tag/v0.2.0",
  "published_at": "2026-12-29T00:00:00Z",
  "prerelease": false,
  "draft": false,
  "assets": [
    {"name": "SHA256SUMS.txt", "size": 100, "browser_download_url": "https://example.invalid/SHA256SUMS.txt", "digest": ""},
    {"name": "vlite-v0.2.0-x86_64-windows.zip", "size": 123, "browser_download_url": "https://example.invalid/vlite-v0.2.0-x86_64-windows.zip", "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
    {"name": "vlite-v0.2.0-aarch64-windows.zip", "size": 456, "browser_download_url": "https://example.invalid/vlite-v0.2.0-aarch64-windows.zip", "digest": ""}
  ]
}`

func TestClientLatest(t *testing.T) {
	var gotPath, gotAccept, gotUA, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		gotUA = r.Header.Get("User-Agent")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleReleaseJSON))
	}))
	defer srv.Close()

	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, Repo: Repo, UserAgent: "VLite/test"}
	rel, err := c.Latest(context.Background())
	if err != nil {
		t.Fatalf("Latest error: %v", err)
	}
	if gotPath != "/repos/yinxuea/vlite/releases/latest" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Errorf("Accept = %q", gotAccept)
	}
	if gotUA != "VLite/test" {
		t.Errorf("User-Agent = %q", gotUA)
	}
	if gotVersion != "2022-11-28" {
		t.Errorf("X-GitHub-Api-Version = %q", gotVersion)
	}
	if rel.Tag != "v0.2.0" || rel.Name != "VLite v0.2.0" || rel.Body != "更新说明" {
		t.Errorf("release = %+v", rel)
	}
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatalf("SelectAsset error: %v", err)
	}
	if asset.Name != "vlite-v0.2.0-x86_64-windows.zip" {
		t.Errorf("selected asset = %q", asset.Name)
	}
	if asset.Size != 123 || asset.Digest == "" {
		t.Errorf("asset = %+v", asset)
	}
}

func TestClientLatestErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"not found", http.StatusNotFound, `{"message":"Not Found"}`, ErrNoRelease},
		{"rate limited", http.StatusForbidden, `{"message":"API rate limit exceeded"}`, ErrRateLimited},
		{"too many requests", http.StatusTooManyRequests, `{"message":"slow down"}`, ErrRateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := &Client{HTTP: srv.Client(), APIBase: srv.URL}
			_, err := c.Latest(context.Background())
			if !errors.Is(err, tc.want) {
				t.Fatalf("Latest error = %v, want %v", err, tc.want)
			}
		})
	}

	// 非 404/限流的错误只带状态码与 message。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"message":"bad gateway"}`))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL}
	_, err := c.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "bad gateway") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClientLatestRejectsDraftAndPrerelease(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"v0.2.0","draft":true}`,
		`{"tag_name":"v0.2.0","prerelease":true}`,
		`{"tag_name":"","draft":false}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		c := &Client{HTTP: srv.Client(), APIBase: srv.URL}
		if _, err := c.Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
			t.Errorf("body %s: err = %v, want ErrNoRelease", body, err)
		}
		srv.Close()
	}
}

func TestSelectAsset(t *testing.T) {
	rel := Release{Assets: []Asset{
		{Name: "vlite-v0.2.0-x86_64-windows.zip", DownloadURL: "https://example.invalid/win"},
	}}
	if got, err := SelectAsset(rel); err != nil || got.Name != "vlite-v0.2.0-x86_64-windows.zip" {
		t.Fatalf("SelectAsset = %+v, %v", got, err)
	}
	// 没有下载地址的资产不能被选中。
	rel.Assets[0].DownloadURL = ""
	if _, err := SelectAsset(rel); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("err = %v, want ErrNoAsset", err)
	}
	// 大小写不敏感，但只匹配 Windows x64 zip。
	rel.Assets = []Asset{{Name: "VLITE-V0.2.0-X86_64-WINDOWS.ZIP", DownloadURL: "https://example.invalid/win"}}
	if _, err := SelectAsset(rel); err != nil {
		t.Fatalf("case-insensitive asset should match: %v", err)
	}
	rel.Assets = []Asset{{Name: "vlite-v0.2.0-arm64-windows.zip", DownloadURL: "https://example.invalid/arm"}}
	if _, err := SelectAsset(rel); !errors.Is(err, ErrNoAsset) {
		t.Fatalf("err = %v, want ErrNoAsset", err)
	}
	// 有多个同后缀资产时优先精确的 vlite-<tag>-x86_64-windows.zip，而不是列表里的第一个。
	rel.Tag = "v0.2.0"
	rel.Assets = []Asset{
		{Name: "other-v0.2.0-x86_64-windows.zip", DownloadURL: "https://example.invalid/other"},
		{Name: "vlite-v0.2.0-x86_64-windows.zip", DownloadURL: "https://example.invalid/exact"},
	}
	if got, err := SelectAsset(rel); err != nil || got.DownloadURL != "https://example.invalid/exact" {
		t.Fatalf("exact asset should win: %+v, %v", got, err)
	}
}

func TestLatestWebUsesReleaseRedirect(t *testing.T) {
	var hitsMu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsMu.Lock()
		hits[r.URL.Path]++
		hitsMu.Unlock()
		switch r.URL.Path {
		case "/yinxuea/vlite/releases/latest":
			http.Redirect(w, r, "/yinxuea/vlite/releases/tag/v0.2.0", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo, UserAgent: "VLite/test"}
	rel, err := c.LatestWeb(context.Background())
	if err != nil {
		t.Fatalf("LatestWeb error: %v", err)
	}
	if rel.Tag != "v0.2.0" || rel.Name != "VLite v0.2.0" {
		t.Errorf("release = %+v", rel)
	}
	if want := srv.URL + "/yinxuea/vlite/releases/tag/v0.2.0"; rel.HTMLURL != want {
		t.Errorf("HTMLURL = %q, want %q", rel.HTMLURL, want)
	}
	hitsMu.Lock()
	gotHits := map[string]int{}
	for k, v := range hits {
		gotHits[k] = v
	}
	hitsMu.Unlock()
	if gotHits["/yinxuea/vlite/releases/latest"] != 1 || gotHits["/yinxuea/vlite/releases.atom"] != 1 || len(gotHits) != 2 {
		t.Errorf("expected exactly redirect + atom endpoints (no API) to be hit, got %v", gotHits)
	}
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatalf("SelectAsset error: %v", err)
	}
	if asset.Name != "vlite-v0.2.0-x86_64-windows.zip" {
		t.Errorf("asset = %+v", asset)
	}
	wantURL := srv.URL + "/yinxuea/vlite/releases/download/v0.2.0/vlite-v0.2.0-x86_64-windows.zip"
	if asset.DownloadURL != wantURL {
		t.Errorf("asset URL = %q, want %q", asset.DownloadURL, wantURL)
	}
	sum, ok := findAsset(rel, ChecksumAssetName)
	if !ok || sum.DownloadURL != srv.URL+"/yinxuea/vlite/releases/download/v0.2.0/SHA256SUMS.txt" {
		t.Errorf("checksum asset = %+v, ok=%v", sum, ok)
	}
}

// 同号小版本（0.1.5-2）必须胜过基础版 v0.1.5，即使 GitHub 的 latest 跳转还指向基础版。
func TestLatestWebPrefersIterationOverBase(t *testing.T) {
	atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><link rel="alternate" href="https://github.com/yinxuea/vlite/releases/tag/v0.1.5"/></entry>
  <entry><link rel="alternate" href="https://github.com/yinxuea/vlite/releases/tag/v0.1.5-2"/></entry>
</feed>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/yinxuea/vlite/releases/latest":
			http.Redirect(w, r, "/yinxuea/vlite/releases/tag/v0.1.5", http.StatusFound)
		case "/yinxuea/vlite/releases.atom":
			_, _ = w.Write([]byte(atom))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo}
	rel, err := c.LatestWeb(context.Background())
	if err != nil {
		t.Fatalf("LatestWeb error: %v", err)
	}
	if rel.Tag != "v0.1.5-2" {
		t.Fatalf("tag = %q, want v0.1.5-2", rel.Tag)
	}
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatal(err)
	}
	if asset.Name != "vlite-v0.1.5-2-x86_64-windows.zip" {
		t.Errorf("asset name = %q", asset.Name)
	}
	if asset.DownloadURL != srv.URL+"/yinxuea/vlite/releases/download/v0.1.5-2/vlite-v0.1.5-2-x86_64-windows.zip" {
		t.Errorf("asset URL = %q", asset.DownloadURL)
	}
}

func TestLatestWebFallsBackToAtom(t *testing.T) {
	atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><title>beta</title><link rel="alternate" type="text/html" href="https://github.com/yinxuea/vlite/releases/tag/v0.2.0-beta"/></entry>
  <entry><title>old</title><link rel="alternate" type="text/html" href="https://github.com/yinxuea/vlite/releases/tag/v0.1.9"/></entry>
  <entry><title>new</title><link rel="alternate" type="text/html" href="https://github.com/yinxuea/vlite/releases/tag/v0.1.10"/></entry>
  <entry><title>older</title><link rel="alternate" type="text/html" href="https://github.com/yinxuea/vlite/releases/tag/v0.1.5"/></entry>
</feed>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/yinxuea/vlite/releases/latest":
			http.NotFound(w, r)
		case "/yinxuea/vlite/releases.atom":
			w.Header().Set("Content-Type", "application/atom+xml")
			_, _ = w.Write([]byte(atom))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo}
	rel, err := c.LatestWeb(context.Background())
	if err != nil {
		t.Fatalf("LatestWeb error: %v", err)
	}
	// 预发布不算正式更新；按 SemVer 取最高（0.1.10 > 0.1.9），而不是按字符串或条目顺序。
	if rel.Tag != "v0.1.10" {
		t.Fatalf("tag = %q, want v0.1.10", rel.Tag)
	}
}

func TestLatestWebNoRelease(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo}
	if _, err := c.LatestWeb(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("err = %v, want ErrNoRelease", err)
	}
}

// github.com 网页通道不可达时回退 REST API（即使 API 有匿名限额，能取到就用）。
func TestLatestWebFallsBackToAPIWhenWebUnavailable(t *testing.T) {
	var apiHits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/yinxuea/vlite/releases/latest" {
			apiHits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(sampleReleaseJSON))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo}
	rel, err := c.LatestWeb(context.Background())
	if err != nil {
		t.Fatalf("LatestWeb error: %v", err)
	}
	if apiHits != 1 {
		t.Errorf("API fallback hits = %d, want 1", apiHits)
	}
	if rel.Tag != "v0.2.0" {
		t.Fatalf("tag = %q, want v0.2.0", rel.Tag)
	}
	// API 回退保留了 size 与 digest。
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatal(err)
	}
	if asset.Size != 123 || asset.Digest == "" {
		t.Errorf("asset from API fallback = %+v, want size+digest", asset)
	}
}

func TestLatestWebResolveDigestFromSums(t *testing.T) {
	h := strings.Repeat("e", 64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/yinxuea/vlite/releases/latest":
			http.Redirect(w, r, "/yinxuea/vlite/releases/tag/v0.2.0", http.StatusFound)
		case "/yinxuea/vlite/releases/download/v0.2.0/SHA256SUMS.txt":
			_, _ = w.Write([]byte(h + "  vlite-v0.2.0-x86_64-windows.zip\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL, WebBase: srv.URL, Repo: Repo}
	rel, err := c.LatestWeb(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	asset, err := SelectAsset(rel)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := ResolveDigest(context.Background(), c, rel, asset)
	if err != nil || digest != h {
		t.Fatalf("ResolveDigest = %q, %v; want %q", digest, err, h)
	}
}

func TestTagFromReleasePath(t *testing.T) {
	cases := []struct {
		path string
		tag  string
		ok   bool
	}{
		{"/yinxuea/vlite/releases/tag/v0.2.0", "v0.2.0", true},
		{"/yinxuea/vlite/releases/tag/v0.2.0/", "v0.2.0", true},
		{"/yinxuea/vlite/releases/tag/v0.2.0%2Bbuild", "v0.2.0+build", true},
		{"/yinxuea/vlite/releases", "", false},
		{"/yinxuea/vlite/releases/tag/", "", false},
	}
	for _, c := range cases {
		tag, ok := tagFromReleasePath(c.path)
		if ok != c.ok || tag != c.tag {
			t.Errorf("tagFromReleasePath(%q) = %q, %v; want %q, %v", c.path, tag, ok, c.tag, c.ok)
		}
	}
}

func findAsset(rel Release, name string) (Asset, bool) {
	for _, a := range rel.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

func TestCheckRedirectRejectsHTTPSDowngrade(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain"))
	}))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRedirect(req, nil); err == nil {
		t.Error("redirect to plain HTTP should be rejected")
	}
	// 通过受控客户端实际跟随一次 http 重定向：必须被 CheckRedirect 拒绝。
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL, http.StatusFound)
	}))
	defer tlsSrv.Close()
	c := tlsSrv.Client()
	c.CheckRedirect = checkRedirect
	if _, err := c.Get(tlsSrv.URL); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Errorf("downgrade redirect error = %v, want HTTPS rejection", err)
	}
}

func TestNormalizeDigest(t *testing.T) {
	hex64 := strings.Repeat("AB", 32)
	got, ok := NormalizeDigest("sha256:" + hex64)
	if !ok || got != strings.ToLower(hex64) {
		t.Fatalf("NormalizeDigest = %q, %v", got, ok)
	}
	if _, ok := NormalizeDigest("sha256:abc"); ok {
		t.Error("short digest should be rejected")
	}
	if _, ok := NormalizeDigest(""); ok {
		t.Error("empty digest should be rejected")
	}
	if _, ok := NormalizeDigest(strings.Repeat("zz", 32)); ok {
		t.Error("non-hex digest should be rejected")
	}
}

func TestParseChecksums(t *testing.T) {
	h1 := strings.Repeat("a", 64)
	h2 := strings.Repeat("b", 64)
	text := h1 + "  vlite-v0.2.0-x86_64-windows.zip\r\n" +
		h2 + " *SHA256SUMS.txt\n" +
		"# comment\n" +
		"not a checksum line\n"
	got := ParseChecksums(text)
	if got["vlite-v0.2.0-x86_64-windows.zip"] != h1 {
		t.Errorf("zip digest = %q", got["vlite-v0.2.0-x86_64-windows.zip"])
	}
	if got["sha256sums.txt"] != h2 {
		t.Errorf("sums digest = %q", got["sha256sums.txt"])
	}
	if len(got) != 2 {
		t.Errorf("len = %d, want 2: %v", len(got), got)
	}
}

func TestResolveDigestPrefersAssetDigest(t *testing.T) {
	h := strings.Repeat("c", 64)
	rel := Release{Assets: []Asset{{Name: "vlite-x.zip", Digest: "sha256:" + h}}}
	got, err := ResolveDigest(context.Background(), &Client{}, rel, rel.Assets[0])
	if err != nil || got != h {
		t.Fatalf("ResolveDigest = %q, %v", got, err)
	}
}

func TestResolveDigestFallsBackToChecksumAsset(t *testing.T) {
	h := strings.Repeat("d", 64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/SHA256SUMS.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(h + "  vlite-v0.2.0-x86_64-windows.zip\n"))
	}))
	defer srv.Close()
	rel := Release{Assets: []Asset{
		{Name: "vlite-v0.2.0-x86_64-windows.zip", DownloadURL: srv.URL + "/vlite.zip"},
		{Name: "SHA256SUMS.txt", DownloadURL: srv.URL + "/SHA256SUMS.txt"},
	}}
	c := &Client{HTTP: srv.Client()}
	got, err := ResolveDigest(context.Background(), c, rel, rel.Assets[0])
	if err != nil || got != h {
		t.Fatalf("ResolveDigest = %q, %v", got, err)
	}
}

func TestResolveDigestMissingChecksum(t *testing.T) {
	rel := Release{Assets: []Asset{{Name: "vlite-v0.2.0-x86_64-windows.zip", DownloadURL: "https://example.invalid/vlite.zip"}}}
	_, err := ResolveDigest(context.Background(), &Client{}, rel, rel.Assets[0])
	if !errors.Is(err, ErrNoChecksum) {
		t.Fatalf("err = %v, want ErrNoChecksum", err)
	}
}

func TestDecodeReleaseJSONLimit(t *testing.T) {
	// 响应超过上限时 Latest 报错，而不是把大响应读进内存。
	big := `{"tag_name":"v0.2.0","body":"` + strings.Repeat("x", maxReleaseJSONBytes+10) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), APIBase: srv.URL}
	if _, err := c.Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("err = %v, want size limit error", err)
	}
}

func TestReleaseJSONShape(t *testing.T) {
	// 确保测试夹具本身可被标准库解码，避免夹具漂移。
	var rel Release
	if err := json.Unmarshal([]byte(sampleReleaseJSON), &rel); err != nil {
		t.Fatalf("sample JSON invalid: %v", err)
	}
	if len(rel.Assets) != 3 {
		t.Fatalf("assets = %d", len(rel.Assets))
	}
}
