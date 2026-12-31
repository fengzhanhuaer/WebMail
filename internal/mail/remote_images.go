package mail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"webmail/internal/applog"
	"webmail/internal/db"
)

const (
	maxRemoteImageBytes   int64 = 15 << 20 // 15 MiB per remote image
	remoteImageTimeout          = 15 * time.Second
	remoteImageQueueCap         = 512
	remoteImageWorkers          = 3
	remoteImageUserAgent        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
)

var (
	reHTMLImgSrc    = regexp.MustCompile(`(?i)<img\b[^>]*?\bsrc\s*=\s*(?:"(https?://[^"]+)"|'(https?://[^']+)'|(https?://[^\s"'<>` + "`" + `]+))`)
	reHTMLBgAttr    = regexp.MustCompile(`(?i)<[a-z]+\b[^>]*?\bbackground\s*=\s*(?:"(https?://[^"]+)"|'(https?://[^']+)'|(https?://[^\s"'<>` + "`" + `]+))`)
	reCSSRemoteURL  = regexp.MustCompile(`(?i)url\(\s*(?:"(https?://[^"]+)"|'(https?://[^']+)'|(https?://[^)\s"']+))\s*\)`)
	reSafeDomainDir = regexp.MustCompile(`[^a-z0-9.-]+`)
)

// RemoteImageService downloads and caches whitelisted remote email images to per-account
// local disk using a partitioned directory structure:
//
//	<DataDir>/accounts/<db_dir>/remote_images/<safe_domain>/<hash[0:2]>/<hash><ext>
type RemoteImageService struct {
	Store      *db.Store
	HTTPClient *http.Client // Optional override (used in unit tests)

	inflightMu sync.Mutex
	inflight   map[string]*inflightDownload

	queueOnce sync.Once
	queue     chan remoteImageJob
	stopCh    chan struct{}
	stopOnce  sync.Once
}

type remoteImageJob struct {
	accountID string
	rawURL    string
}

type inflightDownload struct {
	done  chan struct{}
	entry *db.RemoteImageCacheEntry
	err   error
}

// NewRemoteImageService constructs a RemoteImageService backed by store.
func NewRemoteImageService(store *db.Store) *RemoteImageService {
	return &RemoteImageService{
		Store:    store,
		inflight: make(map[string]*inflightDownload),
		stopCh:   make(chan struct{}),
	}
}

// Stop gracefully stops background auto-download workers if started.
func (r *RemoteImageService) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		if r.stopCh != nil {
			close(r.stopCh)
		}
	})
}

func (r *RemoteImageService) ensureWorkers() {
	r.queueOnce.Do(func() {
		if r.stopCh == nil {
			r.stopCh = make(chan struct{})
		}
		r.queue = make(chan remoteImageJob, remoteImageQueueCap)
		for i := 0; i < remoteImageWorkers; i++ {
			go r.workerLoop()
		}
	})
}

func (r *RemoteImageService) workerLoop() {
	for {
		select {
		case <-r.stopCh:
			return
		case job := <-r.queue:
			ctx, cancel := context.WithTimeout(context.Background(), remoteImageTimeout)
			_, _ = r.EnsureCached(ctx, job.accountID, job.rawURL)
			cancel()
		}
	}
}

// EnqueueAutoDownloadForMessage scans bodyHTML for remote image URLs and enqueues any
// URL whose host (or senderEmail domain) matches the whitelist for per-account local caching.
func (r *RemoteImageService) EnqueueAutoDownloadForMessage(accountID, bodyHTML, senderEmail string) {
	if r == nil || r.Store == nil || accountID == "" || strings.TrimSpace(bodyHTML) == "" {
		return
	}
	rules, err := r.Store.ListRemoteImageWhitelist()
	if err != nil || len(rules) == 0 {
		return
	}
	urls := ExtractRemoteImageURLs(bodyHTML)
	if len(urls) == 0 {
		return
	}

	var toFetch []string
	for _, rawURL := range urls {
		host := ExtractURLHost(rawURL)
		if host == "" {
			continue
		}
		if db.MatchRemoteImageRules(rules, host, senderEmail) {
			toFetch = append(toFetch, rawURL)
		}
	}
	if len(toFetch) == 0 {
		return
	}

	r.ensureWorkers()
	for _, rawURL := range toFetch {
		select {
		case r.queue <- remoteImageJob{accountID: accountID, rawURL: rawURL}:
		default:
			// Queue full; will be cached on demand when user opens the email
			return
		}
	}
}

// HashRemoteImageURL computes the canonical SHA-256 hex digest for a remote image URL.
func HashRemoteImageURL(rawURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawURL)))
	return hex.EncodeToString(sum[:])
}

// ExtractURLHost returns the normalized lowercase hostname for an http(s) URL.
func ExtractURLHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	return db.NormalizeWhitelistDomain(u.Hostname())
}

// ExtractRemoteImageURLs extracts deduplicated http(s) image URLs from HTML <img> src
// attributes and inline/style CSS url(...) declarations.
func ExtractRemoteImageURLs(bodyHTML string) []string {
	if bodyHTML == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		u := strings.TrimSpace(html.UnescapeString(raw))
		if u == "" || len(u) > 4096 {
			return
		}
		if ExtractURLHost(u) == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}

	for _, m := range reHTMLImgSrc.FindAllStringSubmatch(bodyHTML, -1) {
		for _, g := range m[1:] {
			if g != "" {
				add(g)
				break
			}
		}
	}
	for _, m := range reHTMLBgAttr.FindAllStringSubmatch(bodyHTML, -1) {
		for _, g := range m[1:] {
			if g != "" {
				add(g)
				break
			}
		}
	}
	for _, m := range reCSSRemoteURL.FindAllStringSubmatch(bodyHTML, -1) {
		for _, g := range m[1:] {
			if g != "" {
				add(g)
				break
			}
		}
	}
	return out
}

// BuildPartitionedStoragePath constructs a balanced relative storage path partitioned by
// domain and a single level of SHA-256 prefix bucket (256 buckets per domain):
//
//	remote_images/<safe_domain>/<hash[0:2]>/<hash><ext>
func BuildPartitionedStoragePath(domain, urlHash, ext string) string {
	safeDom := sanitizeDomainDir(domain)
	ext = sanitizeImageExt(ext)
	return path.Join("remote_images", safeDom, urlHash[0:2], urlHash+ext)
}

func sanitizeDomainDir(domain string) string {
	d := db.NormalizeWhitelistDomain(domain)
	d = reSafeDomainDir.ReplaceAllString(d, "_")
	d = strings.Trim(d, "._-")
	if d == "" {
		return "unknown"
	}
	if len(d) > 80 {
		d = d[:80]
	}
	return d
}

func sanitizeImageExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	switch e {
	case ".jpg", ".jpeg":
		return ".jpg"
	case ".png", ".gif", ".webp", ".svg", ".ico", ".bmp", ".avif":
		return e
	default:
		return ".bin"
	}
}

func extForImage(contentType, rawURL string) string {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch strings.ToLower(mediaType) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return ".ico"
	case "image/bmp":
		return ".bmp"
	case "image/avif":
		return ".avif"
	}
	if u, err := url.Parse(rawURL); err == nil {
		if e := sanitizeImageExt(path.Ext(u.Path)); e != ".bin" {
			return e
		}
	}
	return ".bin"
}

// EnsureCached returns the per-account local cache entry for rawURL, downloading and storing
// the image into <DataDir>/accounts/<db_dir>/remote_images/<domain>/<h0:2>/<hash><ext>
// if not yet cached.
func (r *RemoteImageService) EnsureCached(ctx context.Context, accountID, rawURL string) (*db.RemoteImageCacheEntry, error) {
	if strings.TrimSpace(accountID) == "" {
		return nil, errors.New("缺少邮箱账号 ID")
	}
	cleanURL := strings.TrimSpace(rawURL)
	host := ExtractURLHost(cleanURL)
	if host == "" {
		return nil, errors.New("无效的远程图片地址")
	}

	urlHash := HashRemoteImageURL(cleanURL)

	// Fast path: already cached in account's meta.db and file exists on disk
	if entry, err := r.Store.GetAccountRemoteImageCache(accountID, urlHash); err == nil && entry != nil {
		if diskPath, err := r.Store.ResolveAccountRemoteImagePath(accountID, entry.StoragePath); err == nil {
			if st, err := os.Stat(diskPath); err == nil && !st.IsDir() && st.Size() > 0 {
				return entry, nil
			}
		}
	}

	flightKey := accountID + ":" + urlHash

	// Singleflight deduplication per (account, URL hash)
	r.inflightMu.Lock()
	if r.inflight == nil {
		r.inflight = make(map[string]*inflightDownload)
	}
	if existing, ok := r.inflight[flightKey]; ok {
		r.inflightMu.Unlock()
		select {
		case <-existing.done:
			return existing.entry, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &inflightDownload{done: make(chan struct{})}
	r.inflight[flightKey] = flight
	r.inflightMu.Unlock()

	entry, err := r.downloadAndStore(ctx, accountID, cleanURL, host, urlHash)

	r.inflightMu.Lock()
	flight.entry = entry
	flight.err = err
	close(flight.done)
	delete(r.inflight, flightKey)
	r.inflightMu.Unlock()

	return entry, err
}

func (r *RemoteImageService) httpClient() *http.Client {
	if r.HTTPClient != nil {
		return r.HTTPClient
	}
	dialer := &net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if isConfiguredProxyAddr(addr) {
				return dialer.DialContext(ctx, network, addr)
			}
			return safeDialRemoteImage(ctx, dialer, network, addr)
		},
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   remoteImageTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if !strings.EqualFold(req.URL.Scheme, "http") && !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("invalid redirect scheme")
			}
			return nil
		},
	}
}

// safeDialRemoteImage blocks direct connections to loopback, RFC1918 private, and link-local
// addresses to prevent SSRF, while allowing Clash Fake-IP (198.18.0.0/15) and proxy tunnels.
func safeDialRemoteImage(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal") {
		return nil, fmt.Errorf("blocked local host: %s", host)
	}

	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ipAddr := range ips {
		if isBlockedPrivateIP(ipAddr.IP) {
			lastErr = fmt.Errorf("blocked private ip %s for host %s", ipAddr.IP.String(), host)
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no routable IP for %s", host)
	}
	return nil, lastErr
}

func isConfiguredProxyAddr(addr string) bool {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		raw := strings.TrimSpace(os.Getenv(key))
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		proxyHostPort := u.Host
		if _, _, err := net.SplitHostPort(proxyHostPort); err != nil {
			if strings.EqualFold(u.Scheme, "https") {
				proxyHostPort = net.JoinHostPort(u.Hostname(), "443")
			} else {
				proxyHostPort = net.JoinHostPort(u.Hostname(), "80")
			}
		}
		if strings.EqualFold(proxyHostPort, addr) {
			return true
		}
	}
	return false
}

func isBlockedPrivateIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.IsPrivate() {
		return true
	}
	return false
}

func (r *RemoteImageService) downloadAndStore(ctx context.Context, accountID, rawURL, host, urlHash string) (*db.RemoteImageCacheEntry, error) {
	// Reject SSRF targets up front even when an outbound HTTP proxy is configured (skip when test HTTPClient override is set)
	if r.HTTPClient == nil {
		if err := validatePublicImageHost(host); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", remoteImageUserAgent)
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8")

	resp, err := r.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载远程图片失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("远程图片返回状态 %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取远程图片失败: %w", err)
	}
	if int64(len(data)) > maxRemoteImageBytes {
		return nil, errors.New("远程图片超过大小限制 (15MB)")
	}
	if len(data) == 0 {
		return nil, errors.New("远程图片内容为空")
	}

	ct := normalizeImageContentType(resp.Header.Get("Content-Type"), data)
	if ct == "" {
		return nil, fmt.Errorf("非图片内容类型: %s", resp.Header.Get("Content-Type"))
	}

	ext := extForImage(ct, rawURL)
	storagePath := BuildPartitionedStoragePath(host, urlHash, ext)
	diskPath, err := r.Store.ResolveAccountRemoteImagePath(accountID, storagePath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(diskPath), 0o700); err != nil {
		return nil, fmt.Errorf("创建图片缓存目录失败: %w", err)
	}

	// Atomic write via temp file in same directory
	tmpPath := diskPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return nil, fmt.Errorf("写入本地缓存失败: %w", err)
	}
	if err := os.Rename(tmpPath, diskPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("保存本地缓存失败: %w", err)
	}

	entry := &db.RemoteImageCacheEntry{
		AccountID:   accountID,
		URLHash:     urlHash,
		URL:         rawURL,
		Domain:      host,
		ContentType: ct,
		SizeBytes:   int64(len(data)),
		StoragePath: storagePath,
		FetchedAt:   time.Now().UTC(),
	}
	if err := r.Store.UpsertAccountRemoteImageCache(accountID, entry); err != nil {
		return nil, err
	}
	applog.Info("media", fmt.Sprintf("已自动缓存远程图片 (%s)", host), fmt.Sprintf("account=%s path=%s size=%dB", accountID, storagePath, len(data)))
	return entry, nil
}

func validatePublicImageHost(host string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return fmt.Errorf("blocked local host: %s", host)
	}
	if ip := net.ParseIP(h); ip != nil && isBlockedPrivateIP(ip) {
		return fmt.Errorf("blocked private ip: %s", host)
	}
	return nil
}

func normalizeImageContentType(headerCT string, data []byte) string {
	mediaType, _, _ := mime.ParseMediaType(headerCT)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if strings.HasPrefix(mediaType, "image/") {
		return mediaType
	}
	sniffed := strings.ToLower(http.DetectContentType(data))
	if strings.HasPrefix(sniffed, "image/") {
		return sniffed
	}
	// Check SVG XML payload when CDN sends text/plain or application/octet-stream
	trimmed := strings.TrimSpace(string(data[:min(len(data), 512)]))
	if strings.Contains(strings.ToLower(trimmed), "<svg") {
		return "image/svg+xml"
	}
	return ""
}
