package api

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"webmail/internal/config"
	"webmail/internal/crypto"
	"webmail/internal/db"
	"webmail/internal/mail"
	"webmail/internal/oauth"
	"webmail/internal/updater"
)

const sessionCookieName = "tw_session"

// Server wires HTTP routes, auth middleware, mail services, and embedded SPA assets.
type Server struct {
	Cfg          *config.Config
	Store        *db.Store
	Vault        *crypto.Vault
	OAuth        *oauth.Manager
	Mail         *mail.ClientService
	Syncer       *mail.Syncer
	RemoteImages *mail.RemoteImageService
	Updater      *updater.Manager
	WebFS        fs.FS
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health & Auth (public)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("GET /api/oauth/{provider}/callback", s.handleOAuthCallback)

	// Protected API endpoints
	mux.HandleFunc("POST /api/auth/password", s.requireAuth(s.handleChangePassword))
	mux.HandleFunc("GET /api/providers", s.requireAuth(s.handleListProviders))
	mux.HandleFunc("GET /api/settings", s.requireAuth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.requireAuth(s.handleUpdateSettings))

	mux.HandleFunc("GET /api/accounts", s.requireAuth(s.handleListAccounts))
	mux.HandleFunc("POST /api/accounts/test", s.requireAuth(s.handleTestAccount))
	mux.HandleFunc("PUT /api/accounts/reorder", s.requireAuth(s.handleReorderAccounts))
	mux.HandleFunc("POST /api/accounts", s.requireAuth(s.handleCreateAccount))
	mux.HandleFunc("GET /api/accounts/{id}/stats", s.requireAuth(s.handleGetAccountStats))
	mux.HandleFunc("POST /api/accounts/{id}/password", s.requireAuth(s.handleGetAccountPassword))
	mux.HandleFunc("POST /api/accounts/{id}/test", s.requireAuth(s.handleTestExistingAccount))
	mux.HandleFunc("PUT /api/accounts/{id}", s.requireAuth(s.handleUpdateAccount))
	mux.HandleFunc("DELETE /api/accounts/{id}", s.requireAuth(s.handleDeleteAccount))
	mux.HandleFunc("POST /api/accounts/{id}/sync", s.requireAuth(s.handleSyncAccount))
	mux.HandleFunc("POST /api/sync", s.requireAuth(s.handleSyncAll))
	mux.HandleFunc("GET /api/oauth/{provider}/start", s.requireAuth(s.handleOAuthStart))
	mux.HandleFunc("POST /api/oauth/{provider}/test", s.requireAuth(s.handleOAuthTest))

	mux.HandleFunc("GET /api/folders/summary", s.requireAuth(s.handleFolderSummary))
	mux.HandleFunc("GET /api/messages", s.requireAuth(s.handleListMessages))
	mux.HandleFunc("POST /api/messages/mark-all-read", s.requireAuth(s.handleMarkAllRead))
	mux.HandleFunc("GET /api/messages/{id}", s.requireAuth(s.handleGetMessage))
	mux.HandleFunc("PATCH /api/messages/{id}/flags", s.requireAuth(s.handleUpdateMessageFlags))
	mux.HandleFunc("POST /api/messages/{id}/move", s.requireAuth(s.handleMoveMessage))
	mux.HandleFunc("POST /api/messages/{id}/junk", s.requireAuth(s.handleMarkJunk))
	mux.HandleFunc("DELETE /api/messages/{id}", s.requireAuth(s.handleDeleteMessage))
	mux.HandleFunc("POST /api/messages/send", s.requireAuth(s.handleSendMessage))

	mux.HandleFunc("GET /api/attachments/{id}", s.handleGetAttachment)

	mux.HandleFunc("GET /api/remote-images/whitelist", s.requireAuth(s.handleGetRemoteImageWhitelist))
	mux.HandleFunc("POST /api/remote-images/whitelist", s.requireAuth(s.handleAddRemoteImageWhitelist))
	mux.HandleFunc("DELETE /api/remote-images/whitelist", s.requireAuth(s.handleRemoveRemoteImageWhitelist))
	mux.HandleFunc("POST /api/remote-images/cache", s.requireAuth(s.handleCacheRemoteImages))
	mux.HandleFunc("DELETE /api/remote-images/cache", s.requireAuth(s.handleClearRemoteImageCache))
	mux.HandleFunc("GET /api/remote-images/file/{accountId}/{hash}", s.handleServeCachedRemoteImage)

	mux.HandleFunc("GET /api/contacts", s.requireAuth(s.handleListContacts))
	mux.HandleFunc("POST /api/contacts", s.requireAuth(s.handleCreateContact))
	mux.HandleFunc("PUT /api/contacts/{id}", s.requireAuth(s.handleUpdateContact))
	mux.HandleFunc("DELETE /api/contacts/{id}", s.requireAuth(s.handleDeleteContact))
	mux.HandleFunc("POST /api/contacts/import-from-mail", s.requireAuth(s.handleImportContactsFromMail))
	mux.HandleFunc("POST /api/contacts/sync-remote", s.requireAuth(s.handleSyncRemoteContacts))

	mux.HandleFunc("GET /api/drafts", s.requireAuth(s.handleListDrafts))
	mux.HandleFunc("POST /api/drafts", s.requireAuth(s.handleSaveDraft))
	mux.HandleFunc("DELETE /api/drafts/{id}", s.requireAuth(s.handleDeleteDraft))

	mux.HandleFunc("GET /api/events", s.requireAuth(s.handleSSE))
	mux.HandleFunc("GET /api/logs", s.requireAuth(s.handleListLogs))
	mux.HandleFunc("DELETE /api/logs", s.requireAuth(s.handleClearLogs))
	mux.HandleFunc("GET /api/system/version", s.requireAuth(s.handleSystemVersion))
	mux.HandleFunc("GET /api/system/stats", s.requireAuth(s.handleSystemStats))
	mux.HandleFunc("POST /api/system/update/check", s.requireAuth(s.handleCheckUpdate))
	mux.HandleFunc("POST /api/system/update/apply", s.requireAuth(s.handleApplyUpdate))

	// SPA Static Files Fallback
	mux.Handle("/", s.spaHandler())

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// Allow same-origin framing only for our sandboxed email iframe srcdoc
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "webmail"})
}

// resolvePublicURL returns explicit PUBLIC_URL if configured, otherwise dynamically derives
// scheme + host from reverse-proxy headers (Caddy/Nginx X-Forwarded-Proto & X-Forwarded-Host) or r.Host.
func (s *Server) resolvePublicURL(r *http.Request) string {
	if s.Cfg.PublicURL != "" {
		return s.Cfg.PublicURL
	}
	scheme := "http"
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = strings.ToLower(proto)
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		host = "localhost:" + s.Cfg.Port
	}
	return scheme + "://" + host
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	return s.Vault.VerifySession(c.Value)
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "未登录或会话已过期，请重新登录")
			return
		}
		next(w, r)
	}
}

func (s *Server) spaHandler() http.Handler {
	if s.WebFS == nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(s.WebFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "API endpoint not found")
			return
		}
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.WebFS.Open(clean); err == nil {
			stat, _ := f.Stat()
			_ = f.Close()
			if stat != nil && !stat.IsDir() {
				if clean == "index.html" {
					w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
					w.Header().Set("Pragma", "no-cache")
					w.Header().Set("Expires", "0")
				} else if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// Fallback to index.html for SPA routes
		indexFile, err := s.WebFS.Open("index.html")
		if err != nil {
			http.Error(w, "Frontend assets missing", http.StatusServiceUnavailable)
			return
		}
		defer indexFile.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		_, _ = io.Copy(w, indexFile)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024))
	return dec.Decode(dst)
}
