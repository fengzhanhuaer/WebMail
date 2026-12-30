package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"webmail/internal/db"
	"webmail/internal/mail"
)

const (
	maxCacheBatchURLs     = 60
	cacheBatchConcurrency = 6
	remoteImgTokenTTL     = 24 * time.Hour
)

func (s *Server) remoteImageSvc() *mail.RemoteImageService {
	if s.RemoteImages != nil {
		return s.RemoteImages
	}
	if s.Mail != nil && s.Mail.RemoteImages != nil {
		return s.Mail.RemoteImages
	}
	s.RemoteImages = mail.NewRemoteImageService(s.Store)
	return s.RemoteImages
}

func (s *Server) writeWhitelistState(w http.ResponseWriter) {
	rules, err := s.Store.ListRemoteImageWhitelist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, _ := s.Store.GetRemoteImageCacheStats()
	writeJSON(w, http.StatusOK, map[string]any{
		"rules": rules,
		"cache": stats,
	})
}

func (s *Server) handleGetRemoteImageWhitelist(w http.ResponseWriter, r *http.Request) {
	s.writeWhitelistState(w)
}

func (s *Server) handleAddRemoteImageWhitelist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Domain  string   `json:"domain"`
		Domains []string `json:"domains"`
		Kind    string   `json:"kind"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	var list []string
	if strings.TrimSpace(body.Domain) != "" {
		list = append(list, body.Domain)
	}
	list = append(list, body.Domains...)

	var normalized []string
	for _, raw := range list {
		if d := db.NormalizeWhitelistDomain(raw); d != "" {
			normalized = append(normalized, d)
		}
	}
	if len(normalized) == 0 {
		writeError(w, http.StatusBadRequest, "请输入有效的域名")
		return
	}

	if err := s.Store.AddRemoteImageWhitelist(normalized, body.Kind); err != nil {
		writeError(w, http.StatusInternalServerError, "保存白名单失败: "+err.Error())
		return
	}
	s.writeWhitelistState(w)
}

func (s *Server) handleRemoveRemoteImageWhitelist(w http.ResponseWriter, r *http.Request) {
	domain := strings.TrimSpace(r.URL.Query().Get("domain"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if domain == "" {
		writeError(w, http.StatusBadRequest, "缺少域名参数")
		return
	}
	if err := s.Store.RemoveRemoteImageWhitelist(domain, kind); err != nil {
		writeError(w, http.StatusInternalServerError, "移除白名单失败: "+err.Error())
		return
	}
	s.writeWhitelistState(w)
}

func (s *Server) handleClearRemoteImageCache(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get("accountId"))
	var prev db.RemoteImageCacheStats
	var err error
	if accountID != "" {
		prev, err = s.Store.ClearAccountRemoteImageCache(accountID)
	} else {
		prev, err = s.Store.ClearAllRemoteImageCaches()
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "清理本地图片缓存失败: "+err.Error())
		return
	}
	var current db.RemoteImageCacheStats
	if accountID != "" {
		current, _ = s.Store.GetAccountRemoteImageCacheStats(accountID)
	} else {
		current, _ = s.Store.GetRemoteImageCacheStats()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"deletedCount": prev.Count,
		"freedBytes":   prev.TotalBytes,
		"cache":        current,
	})
}

// handleCacheRemoteImages downloads (or reuses locally cached) remote images into the
// target email account's isolated directory and returns signed local file URLs that work
// inside the strictly sandboxed email iframe.
func (s *Server) handleCacheRemoteImages(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountID   string   `json:"accountId"`
		URLs        []string `json:"urls"`
		SenderEmail string   `json:"senderEmail"`
		AllowOnce   bool     `json:"allowOnce"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	accountID := strings.TrimSpace(body.AccountID)
	if accountID == "" {
		writeError(w, http.StatusBadRequest, "缺少邮箱账号 ID")
		return
	}
	acc, err := s.Store.GetAccount(accountID)
	if err != nil || acc == nil {
		writeError(w, http.StatusNotFound, "邮箱账号不存在")
		return
	}

	rules, err := s.Store.ListRemoteImageWhitelist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Deduplicate and filter allowed URLs
	seen := make(map[string]struct{}, len(body.URLs))
	allowed := make([]string, 0, len(body.URLs))
	blocked := make([]string, 0)

	for _, raw := range body.URLs {
		u := strings.TrimSpace(raw)
		if u == "" || len(u) > 4096 {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}

		host := mail.ExtractURLHost(u)
		if host == "" {
			continue
		}
		if !body.AllowOnce && !db.MatchRemoteImageRules(rules, host, body.SenderEmail) {
			blocked = append(blocked, u)
			continue
		}
		allowed = append(allowed, u)
		if len(allowed) >= maxCacheBatchURLs {
			break
		}
	}

	resolved := make(map[string]string, len(allowed))
	failed := make([]string, 0)

	if len(allowed) > 0 {
		svc := s.remoteImageSvc()
		sem := make(chan struct{}, cacheBatchConcurrency)
		var mu sync.Mutex
		var wg sync.WaitGroup

		for _, targetURL := range allowed {
			wg.Add(1)
			go func(u string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
				defer cancel()
				entry, err := svc.EnsureCached(ctx, accountID, u)
				mu.Lock()
				defer mu.Unlock()
				if err != nil || entry == nil {
					failed = append(failed, u)
					return
				}
				tok := s.Vault.SignResource("rimg:"+accountID+":"+entry.URLHash, remoteImgTokenTTL)
				resolved[u] = fmt.Sprintf("/api/remote-images/file/%s/%s?t=%s", accountID, entry.URLHash, tok)
			}(targetURL)
		}
		wg.Wait()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"resolved": resolved,
		"blocked":  blocked,
		"failed":   failed,
	})
}

func (s *Server) handleServeCachedRemoteImage(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue("accountId"))
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	if accountID == "" || !isValidSHA256Hex(hash) {
		http.NotFound(w, r)
		return
	}

	// Accept either logged-in session cookie OR a valid HMAC resource token (needed inside sandboxed srcdoc iframe)
	token := strings.TrimSpace(r.URL.Query().Get("t"))
	if !s.isAuthenticated(r) && !s.Vault.VerifyResource("rimg:"+accountID+":"+hash, token) {
		writeError(w, http.StatusUnauthorized, "未授权访问本地缓存图片")
		return
	}

	entry, err := s.Store.GetAccountRemoteImageCache(accountID, hash)
	if err != nil || entry == nil {
		http.NotFound(w, r)
		return
	}
	diskPath, err := s.Store.ResolveAccountRemoteImagePath(accountID, entry.StoragePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(diskPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	ct := entry.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	_, _ = io.Copy(w, f)
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
