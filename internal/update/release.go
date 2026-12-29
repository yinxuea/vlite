package update

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// Repo 是 VLite 的 GitHub 公开仓库（owner/name）。
	Repo = "yinxuea/vlite"
	// DefaultAPIBase 是 GitHub REST API 根地址。
	DefaultAPIBase = "https://api.github.com"
	// AssetSuffix 是发布流水线产出的 Windows x64 绿色包命名后缀。
	AssetSuffix = "-x86_64-windows.zip"
	// ChecksumAssetName 是发布流水线附带的校验和文件名。
	ChecksumAssetName = "SHA256SUMS.txt"

	maxReleaseJSONBytes = 2 << 20
	maxChecksumBytes    = 256 << 10
)

var (
	// ErrNoRelease 表示仓库还没有正式 Release（或 GitHub 返回 404）。
	ErrNoRelease = errors.New("仓库还没有发布任何正式版本")
	// ErrNoAsset 表示最新 Release 里没有匹配当前平台的安装包。
	ErrNoAsset = errors.New("最新版本没有提供 Windows x64 安装包")
	// ErrRateLimited 表示触发了 GitHub API 的匿名请求限流。
	ErrRateLimited = errors.New("GitHub API 请求过于频繁")
	// ErrNoChecksum 表示发布资产缺少可用的 SHA-256 校验值。
	ErrNoChecksum = errors.New("发布资产缺少 SHA-256 校验值，已停止自动更新")
)

// Asset 是 Release 里的一个下载资产。
type Asset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"browser_download_url"`
	// Digest 是 GitHub 提供的摘要（形如 "sha256:<hex>"）；旧资产可能为空。
	Digest string `json:"digest"`
}

// Release 是 GitHub Release 的最小字段集合（只解码更新需要的部分）。
type Release struct {
	Tag         string  `json:"tag_name"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	HTMLURL     string  `json:"html_url"`
	PublishedAt string  `json:"published_at"`
	Prerelease  bool    `json:"prerelease"`
	Draft       bool    `json:"draft"`
	Assets      []Asset `json:"assets"`
}

// Client 是访问 GitHub 公开 API 的最小客户端。
type Client struct {
	HTTP      *http.Client
	APIBase   string
	Repo      string
	UserAgent string
}

// NewClient 创建查询 yinxuea/vlite Releases 的客户端。version 用于 User-Agent。
func NewClient(version string) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 20 * time.Second, CheckRedirect: checkRedirect},
		APIBase:   DefaultAPIBase,
		Repo:      Repo,
		UserAgent: "VLite/" + version + " (+https://github.com/" + Repo + ")",
	}
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: checkRedirect}
}

// checkRedirect 拒绝把 HTTPS 请求重定向到明文 HTTP（或过多跳转）。
// 下载的包仍会再做 SHA-256 校验，这里只是纵深防御。
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("重定向次数过多")
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("拒绝重定向到非 HTTPS 地址: %s", req.URL.Redacted())
	}
	return nil
}

// clientWithSecureRedirect 返回一个保留原 Transport/Timeout 但强制 HTTPS 重定向策略的客户端副本。
func clientWithSecureRedirect(c *http.Client) *http.Client {
	if c == nil {
		return &http.Client{CheckRedirect: checkRedirect}
	}
	if c.CheckRedirect != nil {
		return c
	}
	cp := *c
	cp.CheckRedirect = checkRedirect
	return &cp
}

func (c *Client) apiBase() string {
	if c != nil && c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return DefaultAPIBase
}

func (c *Client) repo() string {
	if c != nil && c.Repo != "" {
		return c.Repo
	}
	return Repo
}

func (c *Client) userAgent() string {
	if c != nil && c.UserAgent != "" {
		return c.UserAgent
	}
	return "VLite"
}

type apiError struct {
	StatusCode int
	Message    string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("GitHub API 返回 HTTP %d：%s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("GitHub API 返回 HTTP %d", e.StatusCode)
}

// Latest 读取仓库最新的正式 Release（GitHub 的 releases/latest 不含草稿与预发布）。
func (c *Client) Latest(ctx context.Context) (Release, error) {
	url := c.apiBase() + "/repos/" + c.repo() + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Release{}, fmt.Errorf("构造版本查询请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", c.userAgent())

	resp, err := clientWithSecureRedirect(c.httpClient()).Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("无法连接 GitHub：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &msg)
		switch resp.StatusCode {
		case http.StatusNotFound:
			return Release{}, fmt.Errorf("%w：%s", ErrNoRelease, msg.Message)
		case http.StatusForbidden, http.StatusTooManyRequests:
			return Release{}, fmt.Errorf("%w（HTTP %d）：%s", ErrRateLimited, resp.StatusCode, msg.Message)
		}
		return Release{}, &apiError{StatusCode: resp.StatusCode, Message: msg.Message}
	}

	data, err := readLimit(resp.Body, maxReleaseJSONBytes)
	if err != nil {
		return Release{}, fmt.Errorf("读取 Release 响应失败: %w", err)
	}
	var rel Release
	if err := json.Unmarshal(data, &rel); err != nil {
		return Release{}, fmt.Errorf("解析 Release 响应失败: %w", err)
	}
	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.Tag) == "" {
		return Release{}, ErrNoRelease
	}
	return rel, nil
}

// SelectAsset 在 Release 里挑选当前平台（Windows x64 zip）的资产。
// 优先精确匹配流水线命名 vlite-<tag>-x86_64-windows.zip，缺失时回退到任意同后缀资产。
func SelectAsset(rel Release) (Asset, error) {
	exact := "vlite-" + strings.ToLower(strings.TrimSpace(rel.Tag)) + AssetSuffix
	var fallback *Asset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if a.DownloadURL == "" {
			continue
		}
		name := strings.ToLower(a.Name)
		if name == exact {
			return *a, nil
		}
		if fallback == nil && strings.HasSuffix(name, AssetSuffix) {
			fallback = a
		}
	}
	if fallback != nil {
		return *fallback, nil
	}
	return Asset{}, ErrNoAsset
}

// ResolveDigest 返回资产的 SHA-256（小写 hex）。
// 优先使用 GitHub API 的 digest 字段；缺失时回退读取 Release 附带的 SHA256SUMS.txt。
func ResolveDigest(ctx context.Context, c *Client, rel Release, asset Asset) (string, error) {
	if d, ok := NormalizeDigest(asset.Digest); ok {
		return d, nil
	}
	sums, err := c.FetchChecksums(ctx, rel)
	if err != nil {
		if errors.Is(err, ErrNoChecksum) {
			return "", fmt.Errorf("%w（%s）", ErrNoChecksum, asset.Name)
		}
		return "", err
	}
	if d, ok := NormalizeDigest(sums[strings.ToLower(asset.Name)]); ok {
		return d, nil
	}
	return "", fmt.Errorf("%w（%s 不在 %s 中）", ErrNoChecksum, asset.Name, ChecksumAssetName)
}

// FetchChecksums 下载 Release 附带的 SHA256SUMS.txt 并解析为「小写文件名 → hex」。
func (c *Client) FetchChecksums(ctx context.Context, rel Release) (map[string]string, error) {
	var checksumAsset *Asset
	for i := range rel.Assets {
		if strings.EqualFold(rel.Assets[i].Name, ChecksumAssetName) {
			checksumAsset = &rel.Assets[i]
			break
		}
	}
	if checksumAsset == nil || checksumAsset.DownloadURL == "" {
		return nil, ErrNoChecksum
	}
	if err := requireHTTPS(checksumAsset.DownloadURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumAsset.DownloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造校验和请求失败: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := clientWithSecureRedirect(c.httpClient()).Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载校验和失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载校验和失败：HTTP %d", resp.StatusCode)
	}
	data, err := readLimit(resp.Body, maxChecksumBytes)
	if err != nil {
		return nil, fmt.Errorf("读取校验和失败: %w", err)
	}
	return ParseChecksums(string(data)), nil
}

// ParseChecksums 解析 sha256sum 风格文本（"<hex>  <name>" 或 "<hex> *<name>"）。
// 返回的键为小写文件名；无法识别的行忽略。
func ParseChecksums(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hexPart, ok := NormalizeDigest(fields[0])
		if !ok {
			continue
		}
		name := strings.TrimPrefix(strings.Join(fields[1:], " "), "*")
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out[strings.ToLower(name)] = hexPart
	}
	return out
}

// NormalizeDigest 把 "sha256:<hex>" 或裸 hex 规范成 64 位小写 hex。
func NormalizeDigest(s string) (string, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return s, true
}

func readLimit(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("响应超过 %d 字节上限", limit)
	}
	return data, nil
}
