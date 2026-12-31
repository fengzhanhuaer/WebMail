package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-sasl"
	"golang.org/x/oauth2"

	"webmail/internal/applog"
	"webmail/internal/config"
	"webmail/internal/crypto"
	"webmail/internal/db"
)

// ProviderConfig holds runtime OAuth2 app credentials for Gmail or Outlook.
type ProviderConfig struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	TenantID     string `json:"tenantId,omitempty"`
	RedirectURI  string `json:"redirectUri"`
	Configured   bool   `json:"configured"`
}

type pendingState struct {
	Provider     string
	CodeVerifier string
	AccountID    string // optional: re-authenticating an existing account
	RedirectURI  string
	ExpiresAt    time.Time
}

type cachedGraphToken struct {
	AccessToken string
	ExpiresAt   time.Time
}

// Manager coordinates OAuth 2.0 authorization flows and token refreshes.
type Manager struct {
	cfg   *config.Config
	store *db.Store
	vault *crypto.Vault

	mu         sync.Mutex
	states     map[string]pendingState
	graphCache map[string]cachedGraphToken
}

func NewManager(cfg *config.Config, store *db.Store, vault *crypto.Vault) *Manager {
	return &Manager{
		cfg:        cfg,
		store:      store,
		vault:      vault,
		states:     make(map[string]pendingState),
		graphCache: make(map[string]cachedGraphToken),
	}
}

// InvalidateGraphCache clears cached Microsoft Graph access tokens for an account (e.g. after re-auth).
func (m *Manager) InvalidateGraphCache(accountID string) {
	if accountID == "" {
		return
	}
	prefix := accountID + "|"
	m.mu.Lock()
	for k := range m.graphCache {
		if strings.HasPrefix(k, prefix) {
			delete(m.graphCache, k)
		}
	}
	m.mu.Unlock()
}

// GetProviderConfig loads OAuth credentials from DB settings (decrypted) or falls back to env vars.
// baseURL is derived from the current HTTP request (or PUBLIC_URL) so reverse proxies like Caddy work without manual config.
func (m *Manager) GetProviderConfig(providerID, baseURL string) ProviderConfig {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(m.cfg.PublicURL), "/")
	}
	if base == "" {
		base = fmt.Sprintf("http://localhost:%s", m.cfg.Port)
	}
	redirectURI := fmt.Sprintf("%s/api/oauth/%s/callback", base, providerID)
	switch providerID {
	case "gmail":
		cid := m.getSettingOrEnv("oauth_google_client_id", m.cfg.GoogleClientID, false)
		csec := m.getSettingOrEnv("oauth_google_client_secret", m.cfg.GoogleClientSecret, true)
		return ProviderConfig{
			ClientID:     cid,
			ClientSecret: csec,
			RedirectURI:  redirectURI,
			Configured:   cid != "" && csec != "",
		}
	case "outlook":
		cid := m.getSettingOrEnv("oauth_microsoft_client_id", m.cfg.MicrosoftClientID, false)
		csec := m.getSettingOrEnv("oauth_microsoft_client_secret", m.cfg.MicrosoftClientSecret, true)
		tenant := m.getSettingOrEnv("oauth_microsoft_tenant_id", m.cfg.MicrosoftTenantID, false)
		if tenant == "" {
			tenant = "common"
		}
		return ProviderConfig{
			ClientID:     cid,
			ClientSecret: csec,
			TenantID:     tenant,
			RedirectURI:  redirectURI,
			Configured:   cid != "", // Microsoft allows public/PKCE apps without client secret or confidential web apps with secret
		}
	default:
		return ProviderConfig{RedirectURI: redirectURI}
	}
}

func (m *Manager) getSettingOrEnv(key, envFallback string, encrypted bool) string {
	val, err := m.store.GetSetting(key)
	if err == nil && val != "" {
		if encrypted {
			if dec, err := m.vault.Decrypt(val); err == nil && dec != "" {
				return dec
			}
		} else {
			return val
		}
	}
	return envFallback
}

// SaveProviderConfig persists OAuth2 client credentials in SQLite (secret encrypted).
func (m *Manager) SaveProviderConfig(providerID, clientID, clientSecret, tenantID string) error {
	switch providerID {
	case "gmail":
		if err := m.store.SetSetting("oauth_google_client_id", strings.TrimSpace(clientID)); err != nil {
			return err
		}
		if clientSecret != "" {
			enc, err := m.vault.Encrypt(strings.TrimSpace(clientSecret))
			if err != nil {
				return err
			}
			if err := m.store.SetSetting("oauth_google_client_secret", enc); err != nil {
				return err
			}
		}
	case "outlook":
		if err := m.store.SetSetting("oauth_microsoft_client_id", strings.TrimSpace(clientID)); err != nil {
			return err
		}
		if clientSecret != "" {
			enc, err := m.vault.Encrypt(strings.TrimSpace(clientSecret))
			if err != nil {
				return err
			}
			if err := m.store.SetSetting("oauth_microsoft_client_secret", enc); err != nil {
				return err
			}
		}
		if tenantID == "" {
			tenantID = "common"
		}
		if err := m.store.SetSetting("oauth_microsoft_tenant_id", strings.TrimSpace(tenantID)); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported oauth provider: %s", providerID)
	}
	return nil
}

func (m *Manager) oauth2Config(providerID, baseURL string) (*oauth2.Config, error) {
	pc := m.GetProviderConfig(providerID, baseURL)
	if !pc.Configured {
		return nil, fmt.Errorf("%s OAuth 2.0 尚未配置，请先在「设置 → OAuth 2.0 配置」中填入 Client ID / Secret", providerID)
	}

	switch providerID {
	case "gmail":
		return &oauth2.Config{
			ClientID:     pc.ClientID,
			ClientSecret: pc.ClientSecret,
			RedirectURL:  pc.RedirectURI,
			Scopes: []string{
				"https://mail.google.com/",
				"https://www.googleapis.com/auth/contacts.readonly",
				"openid",
				"email",
				"profile",
			},
			Endpoint: oauth2.Endpoint{
				AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL:  "https://oauth2.googleapis.com/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
		}, nil
	case "outlook":
		tenant := pc.TenantID
		if tenant == "" {
			tenant = "common"
		}
		return &oauth2.Config{
			ClientID:     pc.ClientID,
			ClientSecret: pc.ClientSecret,
			RedirectURL:  pc.RedirectURI,
			Scopes: []string{
				"offline_access",
				"openid",
				"email",
				"profile",
				"https://outlook.office.com/IMAP.AccessAsUser.All",
				"https://outlook.office.com/SMTP.Send",
			},
			Endpoint: oauth2.Endpoint{
				AuthURL:   fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", tenant),
				TokenURL:  fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", tenant),
				AuthStyle: oauth2.AuthStyleInParams,
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported oauth provider: %s", providerID)
	}
}

// StartAuth generates an authorization URL with state and PKCE challenge.
func (m *Manager) StartAuth(providerID, accountID, baseURL string) (string, error) {
	oc, err := m.oauth2Config(providerID, baseURL)
	if err != nil {
		return "", err
	}

	state := randomBase64URL(24)
	verifier := randomBase64URL(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	m.mu.Lock()
	// Prune expired states
	now := time.Now()
	for k, v := range m.states {
		if now.After(v.ExpiresAt) {
			delete(m.states, k)
		}
	}
	m.states[state] = pendingState{
		Provider:     providerID,
		CodeVerifier: verifier,
		AccountID:    accountID,
		RedirectURI:  oc.RedirectURL,
		ExpiresAt:    now.Add(30 * time.Minute),
	}
	m.mu.Unlock()

	applog.Info("oauth", fmt.Sprintf("发起 %s OAuth 2.0 授权", providerID), "redirect_uri="+oc.RedirectURL)

	opts := []oauth2.AuthCodeOption{
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	var loginHint string
	if accountID != "" {
		if existing, err := m.store.GetAccount(accountID); err == nil && existing != nil {
			loginHint = strings.TrimSpace(existing.Email)
		}
	}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	if providerID == "gmail" {
		opts = append(opts, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "select_account consent"))
	} else if providerID == "outlook" {
		// Request multi-resource consent (IMAP/SMTP + Microsoft Graph Contacts & Mail fallback) at authorize time.
		// Entra ID issues a refresh token valid for both resources, while the initial access token covers Outlook mail.
		fullScopes := append(append([]string{}, oc.Scopes...),
			"https://graph.microsoft.com/Contacts.Read",
			"https://graph.microsoft.com/Mail.ReadWrite",
			"https://graph.microsoft.com/Mail.Send",
		)
		opts = append(opts,
			oauth2.SetAuthURLParam("prompt", "select_account"),
			oauth2.SetAuthURLParam("scope", strings.Join(fullScopes, " ")),
		)
	}

	return oc.AuthCodeURL(state, opts...), nil
}

// CallbackResult contains exchanged tokens and detected user profile.
type CallbackResult struct {
	Provider    string
	AccountID   string
	Email       string
	DisplayName string
	Token       *oauth2.Token
}

// HandleCallback validates state, exchanges code for tokens, and identifies the user email.
func (m *Manager) HandleCallback(ctx context.Context, providerID, state, code string) (*CallbackResult, error) {
	m.mu.Lock()
	st, ok := m.states[state]
	if ok {
		delete(m.states, state)
	}
	m.mu.Unlock()

	if !ok {
		applog.Error("oauth", fmt.Sprintf("%s OAuth 回调失败：state 不存在（可能容器已重启）", providerID))
		return nil, errors.New("OAuth state 无效或容器已重启，请重新发起授权")
	}
	if time.Now().After(st.ExpiresAt) || st.Provider != providerID {
		applog.Error("oauth", fmt.Sprintf("%s OAuth 回调失败：state 已过期或服务商不匹配", providerID))
		return nil, errors.New("OAuth state 已过期，请重新发起授权")
	}

	oc, err := m.oauth2Config(providerID, "")
	if err != nil {
		return nil, err
	}
	if st.RedirectURI != "" {
		oc.RedirectURL = st.RedirectURI
	}

	applog.Info("oauth", fmt.Sprintf("正在向 %s 交换 OAuth Token…", providerID), "token_url="+oc.Endpoint.TokenURL+" redirect_uri="+oc.RedirectURL)
	exchangeOpts := []oauth2.AuthCodeOption{
		oauth2.SetAuthURLParam("code_verifier", st.CodeVerifier),
	}
	if providerID == "outlook" {
		// Microsoft Entra ID v2.0 requires a single-resource scope on /token when /authorize
		// requested multi-resource consent (outlook.office.com + graph.microsoft.com).
		exchangeOpts = append(exchangeOpts, oauth2.SetAuthURLParam("scope", strings.Join(oc.Scopes, " ")))
	}
	tok, err := oc.Exchange(ctx, code, exchangeOpts...)
	if err != nil {
		applog.Error("oauth", fmt.Sprintf("交换 %s OAuth Token 失败", providerID), err.Error())
		return nil, fmt.Errorf("交换 OAuth Token 失败: %w", err)
	}

	email, name, idClaimsDiag := extractProfileFromToken(ctx, providerID, tok)
	if idClaimsDiag != "" {
		applog.Info("oauth", fmt.Sprintf("解析 %s OAuth 身份声明: %s", providerID, email), idClaimsDiag)
	}
	if email == "" {
		return nil, errors.New("无法从 OAuth 授权信息中读取邮箱地址，请确认已授予 email/openid 权限")
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}

	return &CallbackResult{
		Provider:    providerID,
		AccountID:   st.AccountID,
		Email:       email,
		DisplayName: name,
		Token:       tok,
	}, nil
}

// EnsureAccessToken returns a valid decrypted OAuth2 access token, refreshing and persisting it if needed.
func (m *Manager) EnsureAccessToken(ctx context.Context, acc *db.Account) (string, error) {
	return m.ensureAccessToken(ctx, acc, false)
}

// ForceRefreshAccessToken bypasses the local expiry check and refreshes the OAuth2 access token
// immediately (used as a recovery path when an IMAP server rejects an otherwise-unexpired token).
func (m *Manager) ForceRefreshAccessToken(ctx context.Context, acc *db.Account) (string, error) {
	return m.ensureAccessToken(ctx, acc, true)
}

func (m *Manager) ensureAccessToken(ctx context.Context, acc *db.Account, forceRefresh bool) (string, error) {
	accessToken, err := m.vault.Decrypt(acc.AccessTokenEnc)
	if err != nil {
		return "", fmt.Errorf("decrypt access token: %w", err)
	}
	refreshToken, err := m.vault.Decrypt(acc.RefreshTokenEnc)
	if err != nil {
		return "", fmt.Errorf("decrypt refresh token: %w", err)
	}

	// Valid if not expiring within 3 minutes
	if !forceRefresh && accessToken != "" && acc.TokenExpiry != nil && time.Until(*acc.TokenExpiry) > 3*time.Minute {
		return accessToken, nil
	}
	if refreshToken == "" {
		if accessToken != "" {
			return accessToken, nil
		}
		return "", errors.New("OAuth Refresh Token 缺失，请重新授权该账号")
	}

	oc, err := m.oauth2Config(acc.Provider, "")
	if err != nil {
		return "", err
	}

	var newTok *oauth2.Token
	if acc.Provider == "outlook" {
		// Microsoft Entra ID v2.0 requires an explicit single-resource scope when refreshing
		// a multi-resource refresh token (outlook.office.com + graph.microsoft.com/Contacts.Read).
		newTok, err = m.refreshOutlookMailToken(ctx, oc, refreshToken)
	} else {
		src := oc.TokenSource(ctx, &oauth2.Token{
			AccessToken:  accessToken,
			RefreshToken: refreshToken,
			Expiry:       time.Now().Add(-time.Minute),
		})
		newTok, err = src.Token()
	}
	if err != nil {
		return "", fmt.Errorf("刷新 OAuth Token 失败: %w", err)
	}

	newRefresh := newTok.RefreshToken
	if newRefresh == "" {
		newRefresh = refreshToken
	}
	accEnc, err := m.vault.Encrypt(newTok.AccessToken)
	if err != nil {
		return "", err
	}
	refEnc, err := m.vault.Encrypt(newRefresh)
	if err != nil {
		return "", err
	}
	expiry := newTok.Expiry
	if expiry.IsZero() {
		expiry = time.Now().Add(50 * time.Minute)
	}
	if err := m.store.UpdateAccountTokens(acc.ID, accEnc, refEnc, expiry); err != nil {
		return "", err
	}
	acc.AccessTokenEnc = accEnc
	acc.RefreshTokenEnc = refEnc
	acc.TokenExpiry = &expiry

	return newTok.AccessToken, nil
}

func (m *Manager) refreshOutlookMailToken(ctx context.Context, oc *oauth2.Config, refreshToken string) (*oauth2.Token, error) {
	form := url.Values{}
	form.Set("client_id", oc.ClientID)
	if oc.ClientSecret != "" {
		form.Set("client_secret", oc.ClientSecret)
	}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("scope", strings.Join(oc.Scopes, " "))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oc.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client, _ := ctx.Value(oauth2.HTTPClient).(*http.Client)
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	_ = json.Unmarshal(bodyBytes, &tokResp)

	if resp.StatusCode != http.StatusOK || tokResp.AccessToken == "" {
		msg := tokResp.ErrorDesc
		if msg == "" {
			msg = tokResp.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, errors.New(msg)
	}

	expiry := time.Now().Add(50 * time.Minute)
	if tokResp.ExpiresIn > 0 {
		expiry = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
	}
	return &oauth2.Token{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tokResp.RefreshToken,
		TokenType:    tokResp.TokenType,
		Expiry:       expiry,
	}, nil
}

// EnsureGraphAccessToken exchanges an Outlook account's stored refresh token for a
// Microsoft Graph access token scoped to the requested Graph permissions (e.g. Contacts.Read),
// without overwriting the account's Outlook IMAP/SMTP access token.
func (m *Manager) EnsureGraphAccessToken(ctx context.Context, acc *db.Account, graphScopes ...string) (string, error) {
	if acc == nil || acc.Provider != "outlook" {
		return "", errors.New("仅支持 Outlook / Microsoft 365 账号获取 Graph Token")
	}
	refreshToken, err := m.vault.Decrypt(acc.RefreshTokenEnc)
	if err != nil || refreshToken == "" {
		return "", errors.New("OAuth Refresh Token 缺失，请重新授权该 Outlook 账号")
	}

	oc, err := m.oauth2Config("outlook", "")
	if err != nil {
		return "", err
	}
	if len(graphScopes) == 0 {
		graphScopes = []string{"https://graph.microsoft.com/Contacts.Read"}
	}
	scopeStr := strings.Join(graphScopes, " ")
	cacheKey := acc.ID + "|" + scopeStr

	m.mu.Lock()
	if cached, ok := m.graphCache[cacheKey]; ok && cached.AccessToken != "" && time.Until(cached.ExpiresAt) > 3*time.Minute {
		m.mu.Unlock()
		return cached.AccessToken, nil
	}
	m.mu.Unlock()

	form := url.Values{}
	form.Set("client_id", oc.ClientID)
	if oc.ClientSecret != "" {
		form.Set("client_secret", oc.ClientSecret)
	}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("scope", "offline_access "+scopeStr)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oc.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client, _ := ctx.Value(oauth2.HTTPClient).(*http.Client)
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求 Microsoft Graph Token 失败: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	_ = json.Unmarshal(bodyBytes, &tokResp)

	if resp.StatusCode != http.StatusOK || tokResp.AccessToken == "" {
		msg := tokResp.ErrorDesc
		if msg == "" {
			msg = tokResp.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("获取 Microsoft Graph 授权失败（请对该 Outlook 账号点击「重新授权」以授予所需 Graph 权限）: %s", msg)
	}

	// Persist rotated refresh token if Microsoft returned a new one
	if tokResp.RefreshToken != "" && tokResp.RefreshToken != refreshToken {
		if refEnc, err := m.vault.Encrypt(tokResp.RefreshToken); err == nil {
			exp := time.Now().Add(50 * time.Minute)
			if acc.TokenExpiry != nil {
				exp = *acc.TokenExpiry
			}
			_ = m.store.UpdateAccountTokens(acc.ID, acc.AccessTokenEnc, refEnc, exp)
			acc.RefreshTokenEnc = refEnc
		}
	}

	graphExpiry := time.Now().Add(50 * time.Minute)
	if tokResp.ExpiresIn > 0 {
		graphExpiry = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
	}
	m.mu.Lock()
	m.graphCache[cacheKey] = cachedGraphToken{
		AccessToken: tokResp.AccessToken,
		ExpiresAt:   graphExpiry,
	}
	m.mu.Unlock()

	return tokResp.AccessToken, nil
}

// extractProfileFromToken reads email & name from OIDC id_token JWT claims, with userinfo fallback.
// It also returns a non-secret summary of identity claims (email / preferred_username / upn) for diagnostics.
func extractProfileFromToken(ctx context.Context, providerID string, tok *oauth2.Token) (email, name, diag string) {
	if rawID, ok := tok.Extra("id_token").(string); ok && rawID != "" {
		parts := strings.Split(rawID, ".")
		if len(parts) >= 2 {
			if payload, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
				var claims map[string]any
				if json.Unmarshal(payload, &claims) == nil {
					var diagParts []string
					for _, k := range []string{"email", "preferred_username", "upn"} {
						if v, ok := claims[k].(string); ok && strings.TrimSpace(v) != "" {
							v = strings.TrimSpace(v)
							diagParts = append(diagParts, k+"="+v)
							if email == "" && strings.Contains(v, "@") {
								email = v
							}
						}
					}
					if len(diagParts) > 0 {
						diag = strings.Join(diagParts, " ")
					}
					if v, ok := claims["name"].(string); ok {
						name = strings.TrimSpace(v)
					}
				}
			}
		}
	}
	if email != "" {
		return email, name, diag
	}

	// Fallback: call Google userinfo endpoint if needed
	if providerID == "gmail" && tok.AccessToken != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v2/userinfo", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
			resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
			if err == nil {
				defer resp.Body.Close()
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				var info struct {
					Email string `json:"email"`
					Name  string `json:"name"`
				}
				if json.Unmarshal(body, &info) == nil && info.Email != "" {
					return strings.TrimSpace(info.Email), strings.TrimSpace(info.Name), diag
				}
			}
		}
	}
	return email, name, diag
}

func randomBase64URL(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// =========================================================================
// XOAUTH2 SASL mechanism (used by both Gmail & Outlook IMAP and SMTP)
// =========================================================================

type xoauth2Client struct {
	Username string
	Token    string
}

// NewXOAuth2Client creates a SASL XOAUTH2 client for IMAP/SMTP authentication.
func NewXOAuth2Client(username, accessToken string) sasl.Client {
	return &xoauth2Client{Username: username, Token: accessToken}
}

func (c *xoauth2Client) Start() (mech string, ir []byte, err error) {
	ir = []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", c.Username, c.Token))
	return "XOAUTH2", ir, nil
}

func (c *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	// Per XOAUTH2 spec, an empty response acknowledges server error JSON so server sends final error.
	if len(challenge) > 0 {
		return []byte{}, nil
	}
	return nil, nil
}

// BuildCallbackRedirect builds a clean frontend redirect URL after OAuth completes.
func BuildCallbackRedirect(status, message string) string {
	v := url.Values{}
	v.Set("oauth", status)
	if message != "" {
		v.Set("msg", message)
	}
	return "/?" + v.Encode()
}

// CheckResult reports one connectivity probe inside TestConnectivity.
type CheckResult struct {
	Name        string   `json:"name"`
	Target      string   `json:"target"`
	OK          bool     `json:"ok"`
	LatencyMs   int64    `json:"latencyMs"`
	ResolvedIPs []string `json:"resolvedIps,omitempty"`
	RemoteAddr  string   `json:"remoteAddr,omitempty"`
	IsFakeIP    bool     `json:"isFakeIp,omitempty"`
	Detail      string   `json:"detail,omitempty"`
}

// ConnectivityReport summarizes OAuth + IMAP + SMTP reachability from inside the container.
type ConnectivityReport struct {
	Provider      string        `json:"provider"`
	AllOK         bool          `json:"allOk"`
	ProxyDetected string        `json:"proxyDetected,omitempty"`
	DNSServers    []string      `json:"dnsServers,omitempty"`
	Checks        []CheckResult `json:"checks"`
}

// TestConnectivity probes OAuth discovery endpoint, IMAP server, and SMTP server for gmail or outlook.
func (m *Manager) TestConnectivity(ctx context.Context, providerID, tenantOverride string) (*ConnectivityReport, error) {
	var oidcURL, imapAddr, smtpAddr string
	var smtpTLS bool

	switch providerID {
	case "outlook":
		tenant := strings.TrimSpace(tenantOverride)
		if tenant == "" {
			tenant = m.GetProviderConfig("outlook", "").TenantID
		}
		if tenant == "" {
			tenant = "common"
		}
		oidcURL = fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0/.well-known/openid-configuration", tenant)
		imapAddr = "outlook.office365.com:993"
		smtpAddr = "smtp.office365.com:587"
		smtpTLS = false // STARTTLS on 587
	case "gmail":
		oidcURL = "https://accounts.google.com/.well-known/openid-configuration"
		imapAddr = "imap.gmail.com:993"
		smtpAddr = "smtp.gmail.com:465"
		smtpTLS = true
	default:
		return nil, fmt.Errorf("不支持的 OAuth 服务商: %s", providerID)
	}

	proxyInfo := detectProxySummary()
	dnsServers := readSystemDNSServers()
	report := &ConnectivityReport{
		Provider:      providerID,
		AllOK:         true,
		ProxyDetected: proxyInfo,
		DNSServers:    dnsServers,
		Checks:        make([]CheckResult, 0, 3),
	}

	// 1. Probe OAuth OIDC Discovery HTTPS endpoint (respects HTTP_PROXY/HTTPS_PROXY)
	httpCheck := probeHTTPS(ctx, "OAuth 授权服务", oidcURL)
	report.Checks = append(report.Checks, httpCheck)
	if !httpCheck.OK {
		report.AllOK = false
	}

	// 2. Probe IMAP server TLS connectivity
	imapCheck := probeTCPOrTLS(ctx, "IMAP 收信服务器", imapAddr, true)
	report.Checks = append(report.Checks, imapCheck)
	if !imapCheck.OK {
		report.AllOK = false
	}

	// 3. Probe SMTP server connectivity
	smtpCheck := probeTCPOrTLS(ctx, "SMTP 发信服务器", smtpAddr, smtpTLS)
	report.Checks = append(report.Checks, smtpCheck)
	if !smtpCheck.OK {
		report.AllOK = false
	}

	dnsText := strings.Join(dnsServers, ",")
	if report.AllOK {
		applog.Info("oauth", fmt.Sprintf("%s 连通性测试全部通过", providerID), fmt.Sprintf("OAuth=%dms(%v) IMAP=%dms(%v) SMTP=%dms(%v) dns=%s proxy=%s",
			httpCheck.LatencyMs, httpCheck.ResolvedIPs, imapCheck.LatencyMs, imapCheck.ResolvedIPs, smtpCheck.LatencyMs, smtpCheck.ResolvedIPs, dnsText, proxyInfo))
	} else {
		var errs []string
		for _, ch := range report.Checks {
			if !ch.OK {
				errs = append(errs, fmt.Sprintf("%s(%s ips=%v): %s", ch.Name, ch.Target, ch.ResolvedIPs, ch.Detail))
			}
		}
		applog.Error("oauth", fmt.Sprintf("%s 连通性测试发现异常 (dns=%s proxy=%s)", providerID, dnsText, proxyInfo), strings.Join(errs, "; "))
	}

	return report, nil
}

func probeHTTPS(ctx context.Context, name, targetURL string) CheckResult {
	start := time.Now()
	u, _ := url.Parse(targetURL)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	ips, fakeIP := resolveHostIPs(ctx, host)

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var dialedAddr string
	tr := http.DefaultTransport.(*http.Transport).Clone()
	baseDial := (&net.Dialer{Timeout: 8 * time.Second}).DialContext
	tr.DialContext = func(dctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := baseDial(dctx, network, addr)
		if err == nil && conn != nil {
			dialedAddr = conn.RemoteAddr().String()
		}
		return conn, err
	}
	defer tr.CloseIdleConnections()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return CheckResult{Name: name, Target: targetURL, OK: false, LatencyMs: time.Since(start).Milliseconds(), ResolvedIPs: ips, IsFakeIP: fakeIP, Detail: err.Error()}
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: tr}
	resp, err := client.Do(req)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return CheckResult{Name: name, Target: targetURL, OK: false, LatencyMs: ms, ResolvedIPs: ips, RemoteAddr: dialedAddr, IsFakeIP: fakeIP, Detail: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return CheckResult{Name: name, Target: targetURL, OK: true, LatencyMs: ms, ResolvedIPs: ips, RemoteAddr: dialedAddr, IsFakeIP: fakeIP, Detail: fmt.Sprintf("HTTP %d 正常", resp.StatusCode)}
	}
	return CheckResult{Name: name, Target: targetURL, OK: false, LatencyMs: ms, ResolvedIPs: ips, RemoteAddr: dialedAddr, IsFakeIP: fakeIP, Detail: fmt.Sprintf("HTTP %d（请检查 Tenant ID 或网络）", resp.StatusCode)}
}

func probeTCPOrTLS(ctx context.Context, name, addr string, useTLS bool) CheckResult {
	start := time.Now()
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	host, _, _ := net.SplitHostPort(addr)
	ips, fakeIP := resolveHostIPs(ctx, host)

	var conn net.Conn
	var err error
	if useTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	ms := time.Since(start).Milliseconds()
	if err != nil {
		return CheckResult{Name: name, Target: addr, OK: false, LatencyMs: ms, ResolvedIPs: ips, IsFakeIP: fakeIP, Detail: err.Error()}
	}
	remoteAddr := conn.RemoteAddr().String()
	_ = conn.Close()
	mode := "TCP"
	if useTLS {
		mode = "TLS"
	}
	return CheckResult{Name: name, Target: addr, OK: true, LatencyMs: ms, ResolvedIPs: ips, RemoteAddr: remoteAddr, IsFakeIP: fakeIP, Detail: mode + " 连接正常"}
}

func resolveHostIPs(ctx context.Context, host string) ([]string, bool) {
	if host == "" {
		return nil, false
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupHost(lookupCtx, host)
	if err != nil || len(ips) == 0 {
		return nil, false
	}
	fake := false
	for _, s := range ips {
		if isFakeIPAddr(s) {
			fake = true
		}
	}
	if len(ips) > 4 {
		ips = ips[:4]
	}
	return ips, fake
}

// isFakeIPAddr checks RFC 2544 benchmark range 198.18.0.0/15 (used by Clash/Mihomo/Sing-box Fake-IP)
// and fc00::/7 or fdfe::/16 common IPv6 fake-ip pools.
func isFakeIPAddr(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		return v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)
	}
	return len(ip) == net.IPv6len && ip[0] == 0xfc && ip[1] == 0x00
}

func readSystemDNSServers() []string {
	b, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "nameserver ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				out = append(out, fields[1])
			}
		}
	}
	return out
}

func detectProxySummary() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			if u, err := url.Parse(raw); err == nil && u.Host != "" {
				return fmt.Sprintf("%s (%s://%s)", key, u.Scheme, u.Host)
			}
			return key + " (已设置)"
		}
	}
	return "无（直连）"
}
