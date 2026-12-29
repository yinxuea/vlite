package update

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// Repo 是 VLite 的 GitHub 公开仓库（owner/name）。
	Repo = "yinxuea/vlite"
	// DefaultAPIBase 是 GitHub REST API 根地址。
	DefaultAPIBase = "https://api.github.com"
	// DefaultWebBase 是 GitHub 网页根地址（releases/latest、releases.atom 与资产下载都走这里）。
	DefaultWebBase = "https://github.com"
	// AssetSuffix 是发布流水线产出的 Windows x64 绿色包命名后缀。
	AssetSuffix = "-x86_64-windows.zip"
	// ChecksumAssetName 是发布流水线附带的校验和文件名。
	ChecksumAssetName = "SHA256SUMS.txt"

	maxReleaseJSONBytes = 2 << 20
	maxChecksumBytes    = 256 << 10
	maxAtomBytes        = 2 << 20
	// webProbeTimeout 是网页通道（releases/latest 跳转 + releases.atom）的探测时限。
	// 两者并发，超时后回退 API；这样 github.com 被阻断时不会把整体检查拖到 40 秒以上。
	webProbeTimeout = 10 * time.Second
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
	HTTP    *http.Client
	APIBase string
	// WebBase 是网页通道根地址（默认 https://github.com），测试可指向 httptest TLS 服务。
	WebBase   string
	Repo      string
	UserAgent string
}

// NewClient 创建查询 yinxuea/vlite Releases 的客户端。version 用于 User-Agent。
func NewClient(version string) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 20 * time.Second, CheckRedirect: checkRedirect},
		APIBase:   DefaultAPIBase,
		WebBase:   DefaultWebBase,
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

func (c *Client) webBase() string {
	if c != nil && c.WebBase != "" {
		return strings.TrimRight(c.WebBase, "/")
	}
	return DefaultWebBase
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

// LatestWeb 优先通过 GitHub 的网页通道获取最新正式 Release 的 tag，不消耗 GitHub REST API 额度：
// 同时读 /releases/latest 的 302 跳转与 /releases.atom，任一成功即可，并取两者中按本包版本规则更高者。
// 同时看 Atom 是为了让「同号小版本」（0.1.5-2）能稳定胜过基础版 v0.1.5，而不依赖 GitHub 对 latest 的排序。
// GitHub 匿名 REST API 只有 60 次/小时/IP，共享出口很容易用满；网页通道没有这个限制。
// 网页通道都不可用（github.com 被网络环境阻断/超时）时回退 REST API：两个域名的可达性并不总是一致，
// 此时优先保证能检查到版本，而不是死守「不调用 API」。
// 返回的 Release 不带 API 的 size / digest / body：资产按发布流水线约定拼出 zip 与 SHA256SUMS.txt，
// 校验值在下载前从 SHA256SUMS.txt 解析（ResolveDigest 的既有回退路径）。
func (c *Client) LatestWeb(ctx context.Context) (Release, error) {
	webCtx, cancel := context.WithTimeout(ctx, webProbeTimeout)
	defer cancel()
	type probeResult struct {
		tag string
		err error
	}
	redirCh := make(chan probeResult, 1)
	atomCh := make(chan probeResult, 1)
	go func() {
		tag, err := c.latestTagFromRedirect(webCtx)
		redirCh <- probeResult{tag: tag, err: err}
	}()
	go func() {
		tag, err := c.latestTagFromAtom(webCtx)
		atomCh <- probeResult{tag: tag, err: err}
	}()
	redirRes := <-redirCh
	atomRes := <-atomCh
	redirTag, redirErr := redirRes.tag, redirRes.err
	atomTag, atomErr := atomRes.tag, atomRes.err
	tag := ""
	if redirErr == nil {
		tag = redirTag
	}
	if atomErr == nil && (tag == "" || tagIsNewer(atomTag, tag)) {
		tag = atomTag
	}
	if tag == "" {
		// 网页通道都失败：回退 REST API（api.github.com 可能与 github.com 的可达性不同）。
		rel, apiErr := c.Latest(ctx)
		if apiErr == nil {
			return rel, nil
		}
		if errors.Is(redirErr, ErrNoRelease) && errors.Is(atomErr, ErrNoRelease) && errors.Is(apiErr, ErrNoRelease) {
			return Release{}, ErrNoRelease
		}
		if errors.Is(apiErr, ErrRateLimited) {
			return Release{}, fmt.Errorf("GitHub 网页通道不可用（releases/latest：%v；releases.atom：%v），API 回退又遇到匿名限流（%v）", redirErr, atomErr, apiErr)
		}
		return Release{}, fmt.Errorf("获取最新版本失败：releases/latest：%v；releases.atom：%v；API 回退：%v", redirErr, atomErr, apiErr)
	}
	return c.releaseForTag(tag)
}

// tagIsNewer 按本包的版本规则判断 a 是否比 b 新；无法解析的 tag 视为不比 b 新。
func tagIsNewer(a, b string) bool {
	av, err := ParseVersion(a)
	if err != nil {
		return false
	}
	bv, err := ParseVersion(b)
	if err != nil {
		return false
	}
	return av.Compare(bv) > 0
}

// latestTagFromRedirect 读取 https://github.com/<repo>/releases/latest 的 Location 里的 tag。
func (c *Client) latestTagFromRedirect(ctx context.Context) (string, error) {
	target := c.webBase() + "/" + c.repo() + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", fmt.Errorf("构造版本查询请求失败: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent())
	req.Header.Set("Accept", "text/html")
	// 只取跳转地址，不拉取整个 Release 页面。
	noFollow := *clientWithSecureRedirect(c.httpClient())
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		return "", fmt.Errorf("无法连接 GitHub：%w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusNotFound {
		return "", ErrNoRelease
	}
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("GitHub Releases 页面返回 HTTP %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", errors.New("GitHub Releases 页面没有返回跳转地址")
	}
	u, err := req.URL.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("无法解析 GitHub Releases 跳转地址: %w", err)
	}
	tag, ok := tagFromReleasePath(u.Path)
	if !ok {
		return "", ErrNoRelease
	}
	return tag, nil
}

type atomFeed struct {
	Entries []struct {
		Links []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// latestTagFromAtom 读取 releases.atom，在全部正式版本里取 SemVer 最高的一个。
// Atom 通常按时间倒序，但这里显式比较版本号，避免预发布或排序变化带来误判。
func (c *Client) latestTagFromAtom(ctx context.Context) (string, error) {
	target := c.webBase() + "/" + c.repo() + "/releases.atom"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", fmt.Errorf("构造版本查询请求失败: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent())
	req.Header.Set("Accept", "application/atom+xml")
	resp, err := clientWithSecureRedirect(c.httpClient()).Do(req)
	if err != nil {
		return "", fmt.Errorf("无法连接 GitHub：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", ErrNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub Releases Atom 返回 HTTP %d", resp.StatusCode)
	}
	data, err := readLimit(resp.Body, maxAtomBytes)
	if err != nil {
		return "", fmt.Errorf("读取 GitHub Releases Atom 失败: %w", err)
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return "", fmt.Errorf("解析 GitHub Releases Atom 失败: %w", err)
	}
	var best Version
	bestTag := ""
	for _, e := range feed.Entries {
		for _, l := range e.Links {
			tag, ok := tagFromReleaseLink(l.Href)
			if !ok {
				continue
			}
			v, err := ParseVersion(tag)
			if err != nil || v.IsPreRelease() {
				continue
			}
			if bestTag == "" || v.Compare(best) > 0 {
				best, bestTag = v, tag
			}
		}
	}
	if bestTag == "" {
		return "", ErrNoRelease
	}
	return bestTag, nil
}

// releaseForTag 按发布流水线约定拼出某 tag 的资产（不调用 GitHub API）。
func (c *Client) releaseForTag(tag string) (Release, error) {
	if _, err := ParseVersion(tag); err != nil {
		return Release{}, fmt.Errorf("远端版本号无效: %w", err)
	}
	tagEsc := url.PathEscape(tag)
	downloadBase := c.webBase() + "/" + c.repo() + "/releases/download/" + tagEsc + "/"
	assetName := "vlite-" + tag + AssetSuffix
	return Release{
		Tag:     tag,
		Name:    "VLite " + tag,
		HTMLURL: c.webBase() + "/" + c.repo() + "/releases/tag/" + tagEsc,
		Assets: []Asset{
			{Name: assetName, DownloadURL: downloadBase + url.PathEscape(assetName)},
			{Name: ChecksumAssetName, DownloadURL: downloadBase + url.PathEscape(ChecksumAssetName)},
		},
	}, nil
}

// tagFromReleasePath 从 ".../releases/tag/<tag>" 路径里取出 tag。
func tagFromReleasePath(path string) (string, bool) {
	const marker = "/releases/tag/"
	idx := strings.Index(path, marker)
	if idx < 0 {
		return "", false
	}
	tag, err := url.PathUnescape(path[idx+len(marker):])
	if err != nil {
		return "", false
	}
	tag = strings.Trim(tag, "/")
	if tag == "" {
		return "", false
	}
	return tag, true
}

func tagFromReleaseLink(href string) (string, bool) {
	u, err := url.Parse(href)
	if err != nil {
		return "", false
	}
	return tagFromReleasePath(u.Path)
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
