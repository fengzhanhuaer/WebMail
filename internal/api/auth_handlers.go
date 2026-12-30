package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"webmail/internal/crypto"
)

const (
	authUsernameKey    = "auth_username"
	authPasswordKey    = "auth_password_hash"
	authEnvHashKey     = "auth_env_fingerprint"
)

// InitAuth ensures login username and password are initialized from config/docker-compose.
// If AUTH_USERNAME or AUTH_PASSWORD changes in docker-compose.yml / env, credentials update automatically on restart.
func (s *Server) InitAuth() error {
	username := strings.TrimSpace(s.Cfg.AuthUsername)
	if username == "" {
		username = "admin"
	}
	password := s.Cfg.AuthPassword
	if password == "" {
		password = "admin123"
	}

	sum := sha256.Sum256([]byte(username + "\x00" + password))
	envFingerprint := hex.EncodeToString(sum[:])

	storedHash, err := s.Store.GetSetting(authPasswordKey)
	if err != nil {
		return err
	}
	storedEnvFP, _ := s.Store.GetSetting(authEnvHashKey)

	if storedHash == "" || storedEnvFP != envFingerprint {
		hash, err := crypto.HashPassword(password)
		if err != nil {
			return fmt.Errorf("hash auth password: %w", err)
		}
		if err := s.Store.SetSetting(authUsernameKey, username); err != nil {
			return err
		}
		if err := s.Store.SetSetting(authPasswordKey, hash); err != nil {
			return err
		}
		if err := s.Store.SetSetting(authEnvHashKey, envFingerprint); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	isSecure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((14 * 24 * time.Hour).Seconds()),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	authenticated := s.isAuthenticated(r)
	resp := map[string]any{
		"authenticated": authenticated,
	}
	if authenticated {
		u, _ := s.Store.GetSetting(authUsernameKey)
		resp["username"] = u
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	storedUser, err := s.Store.GetSetting(authUsernameKey)
	if err != nil || storedUser == "" {
		writeError(w, http.StatusInternalServerError, "登录账号未初始化")
		return
	}
	storedHash, err := s.Store.GetSetting(authPasswordKey)
	if err != nil || storedHash == "" {
		writeError(w, http.StatusInternalServerError, "登录密码未初始化")
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	inputUser := strings.TrimSpace(body.Username)
	userMatch := subtle.ConstantTimeCompare([]byte(strings.ToLower(inputUser)), []byte(strings.ToLower(storedUser))) == 1
	passMatch := crypto.VerifyPassword(storedHash, body.Password)
	if !userMatch || !passMatch {
		writeError(w, http.StatusUnauthorized, "账号或密码不正确")
		return
	}

	tok, err := s.Vault.SignSession(14 * 24 * time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	s.setSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": storedUser})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewUsername     string `json:"newUsername"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(body.NewPassword) < 6 {
		writeError(w, http.StatusBadRequest, "新密码长度至少 6 位")
		return
	}
	hash, _ := s.Store.GetSetting(authPasswordKey)
	if !crypto.VerifyPassword(hash, body.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "当前密码不正确")
		return
	}
	if u := strings.TrimSpace(body.NewUsername); u != "" {
		if err := s.Store.SetSetting(authUsernameKey, u); err != nil {
			writeError(w, http.StatusInternalServerError, "保存账号失败")
			return
		}
	}
	newHash, err := crypto.HashPassword(body.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}
	if err := s.Store.SetSetting(authPasswordKey, newHash); err != nil {
		writeError(w, http.StatusInternalServerError, "保存失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicURL(r)
	gmailCfg := s.OAuth.GetProviderConfig("gmail", baseURL)
	outlookCfg := s.OAuth.GetProviderConfig("outlook", baseURL)
	username, _ := s.Store.GetSetting(authUsernameKey)

	syncInterval := s.Cfg.SyncIntervalSeconds
	if raw, err := s.Store.GetSetting("sync_interval_seconds"); err == nil && raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 30 {
			syncInterval = v
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"username":            username,
		"publicUrl":           baseURL,
		"syncIntervalSeconds": syncInterval,
		"oauth": map[string]any{
			"gmail": map[string]any{
				"clientId":    gmailCfg.ClientID,
				"hasSecret":   gmailCfg.ClientSecret != "",
				"redirectUri": gmailCfg.RedirectURI,
				"configured":  gmailCfg.Configured,
			},
			"outlook": map[string]any{
				"clientId":    outlookCfg.ClientID,
				"hasSecret":   outlookCfg.ClientSecret != "",
				"tenantId":    outlookCfg.TenantID,
				"redirectUri": outlookCfg.RedirectURI,
				"configured":  outlookCfg.Configured,
			},
		},
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SyncIntervalSeconds *int `json:"syncIntervalSeconds"`
		Gmail               *struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		} `json:"gmail"`
		Outlook *struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
			TenantID     string `json:"tenantId"`
		} `json:"outlook"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	if body.SyncIntervalSeconds != nil && *body.SyncIntervalSeconds >= 30 {
		_ = s.Store.SetSetting("sync_interval_seconds", strconv.Itoa(*body.SyncIntervalSeconds))
	}
	if body.Gmail != nil {
		if err := s.OAuth.SaveProviderConfig("gmail", body.Gmail.ClientID, body.Gmail.ClientSecret, ""); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.Outlook != nil {
		if err := s.OAuth.SaveProviderConfig("outlook", body.Outlook.ClientID, body.Outlook.ClientSecret, body.Outlook.TenantID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	s.handleGetSettings(w, r)
}
