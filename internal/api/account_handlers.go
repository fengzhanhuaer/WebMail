package api

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"webmail/internal/applog"
	"webmail/internal/db"
	"webmail/internal/mail"
	"webmail/internal/oauth"
	"webmail/internal/provider"
)

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicURL(r)
	presets := provider.Presets()
	gmailCfg := s.OAuth.GetProviderConfig("gmail", baseURL)
	outlookCfg := s.OAuth.GetProviderConfig("outlook", baseURL)

	writeJSON(w, http.StatusOK, map[string]any{
		"presets": presets,
		"oauthStatus": map[string]any{
			"gmail":   map[string]any{"configured": gmailCfg.Configured, "redirectUri": gmailCfg.RedirectURI},
			"outlook": map[string]any{"configured": outlookCfg.Configured, "redirectUri": outlookCfg.RedirectURI},
		},
	})
}

type accountWithFolders struct {
	*db.Account
	DefaultCardDAVURL string         `json:"defaultCarddavUrl,omitempty"`
	Syncing           bool           `json:"syncing"`
	Folders           []*db.Folder   `json:"folders"`
	Shards            []db.ShardInfo `json:"shards"`
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.Store.ListAccounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	allFolders, err := s.Store.ListFolders("")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byAcc := make(map[string][]*db.Folder)
	for _, f := range allFolders {
		byAcc[f.AccountID] = append(byAcc[f.AccountID], f)
	}

	out := make([]accountWithFolders, 0, len(accounts))
	for _, a := range accounts {
		fs := byAcc[a.ID]
		if fs == nil {
			fs = []*db.Folder{}
		}
		shards, _ := s.Store.ListAccountShards(a.ID)
		if shards == nil {
			shards = []db.ShardInfo{}
		}
		out = append(out, accountWithFolders{
			Account:           a,
			DefaultCardDAVURL: provider.DefaultCardDAVURL(a.Provider, a.IMAPHost, a.Email),
			Syncing:           s.Syncer.IsSyncing(a.ID),
			Folders:           fs,
			Shards:            shards,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

type accountPayload struct {
	Provider       string `json:"provider"`
	DisplayName    string `json:"displayName"`
	Email          string `json:"email"`
	Color          string `json:"color"`
	AuthMethod     string `json:"authMethod"`
	IMAPHost       string `json:"imapHost"`
	IMAPPort       int    `json:"imapPort"`
	IMAPSecurity   string `json:"imapSecurity"`
	SMTPHost       string `json:"smtpHost"`
	SMTPPort       int    `json:"smtpPort"`
	SMTPSecurity   string `json:"smtpSecurity"`
	Username       string `json:"username"`
	Password       string `json:"password"`
	CardDAVURL     *string `json:"carddavUrl"`
	RequiresIMAPID *bool  `json:"requiresImapId"`
	SyncEnabled    *bool  `json:"syncEnabled"`
}

func (s *Server) buildCandidateAccount(p accountPayload) (*db.Account, error) {
	email := strings.TrimSpace(p.Email)
	username := strings.TrimSpace(p.Username)
	if username == "" {
		username = email
	}
	displayName := strings.TrimSpace(p.DisplayName)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}

	preset := provider.FindPreset(p.Provider)
	color := strings.TrimSpace(p.Color)
	if color == "" && preset != nil {
		color = preset.Color
	}
	if color == "" {
		color = "#0A84FF"
	}

	imapHost := strings.TrimSpace(p.IMAPHost)
	imapPort := p.IMAPPort
	imapSec := p.IMAPSecurity
	smtpHost := strings.TrimSpace(p.SMTPHost)
	smtpPort := p.SMTPPort
	smtpSec := p.SMTPSecurity
	requiresID := false

	if preset != nil {
		if imapHost == "" {
			imapHost = preset.IMAPHost
		}
		if imapPort == 0 {
			imapPort = preset.IMAPPort
		}
		if imapSec == "" {
			imapSec = string(preset.IMAPSecurity)
		}
		if smtpHost == "" {
			smtpHost = preset.SMTPHost
		}
		if smtpPort == 0 {
			smtpPort = preset.SMTPPort
		}
		if smtpSec == "" {
			smtpSec = string(preset.SMTPSecurity)
		}
		requiresID = preset.RequiresIMAPID
	}
	// Smart auto-detection for 126.com / yeah.net under 163 preset
	if p.Provider == "163" && strings.HasSuffix(strings.ToLower(email), "@126.com") && imapHost == "imap.163.com" {
		imapHost = "imap.126.com"
		smtpHost = "smtp.126.com"
	} else if p.Provider == "163" && strings.HasSuffix(strings.ToLower(email), "@yeah.net") && imapHost == "imap.163.com" {
		imapHost = "imap.yeah.net"
		smtpHost = "smtp.yeah.net"
	}

	if p.RequiresIMAPID != nil {
		requiresID = *p.RequiresIMAPID
	}
	syncEnabled := true
	if p.SyncEnabled != nil {
		syncEnabled = *p.SyncEnabled
	}
	authMethod := p.AuthMethod
	if authMethod == "" {
		authMethod = "password"
	}

	rawPass := strings.Trim(p.Password, "\r\n\t")
	if p.Provider == "qq" || (p.Provider == "gmail" && authMethod == "password") {
		// QQ Mail and Google App Passwords display 16-char auth codes with spaces (e.g. "abcd efgh ijkl mnop")
		rawPass = strings.ReplaceAll(strings.TrimSpace(rawPass), " ", "")
	}
	passEnc, err := s.Vault.Encrypt(rawPass)
	if err != nil {
		return nil, err
	}

	carddavURL := ""
	if p.CardDAVURL != nil {
		carddavURL = strings.TrimSpace(*p.CardDAVURL)
	}
	if carddavURL == "" {
		carddavURL = provider.DefaultCardDAVURL(p.Provider, imapHost, email)
	}
	if carddavURL == "" && preset != nil && preset.CardDAVURL != "" {
		carddavURL = preset.CardDAVURL
	}
	return &db.Account{
		ID:             uuid.NewString(),
		Provider:       p.Provider,
		DisplayName:    displayName,
		Email:          email,
		Color:          color,
		AuthMethod:     authMethod,
		IMAPHost:       imapHost,
		IMAPPort:       imapPort,
		IMAPSecurity:   imapSec,
		SMTPHost:       smtpHost,
		SMTPPort:       smtpPort,
		SMTPSecurity:   smtpSec,
		Username:       username,
		PasswordEnc:    passEnc,
		CardDAVURL:     carddavURL,
		RequiresIMAPID: requiresID,
		SyncEnabled:    syncEnabled,
		CreatedAt:      time.Now().UTC(),
	}, nil
}

func (s *Server) handleTestAccount(w http.ResponseWriter, r *http.Request) {
	var p accountPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(p.Email) == "" || p.Password == "" {
		writeError(w, http.StatusBadRequest, "请填写邮箱地址与密码/授权码")
		return
	}
	acc, err := s.buildCandidateAccount(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.Mail.TestConnection(ctx, acc); err != nil {
		applog.Error("imap", "邮箱连接测试失败: "+acc.Email, err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	applog.Info("imap", "邮箱连接测试成功: "+acc.Email, acc.IMAPHost)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "IMAP 连接与收件箱验证成功！"})
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var p accountPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(p.Email) == "" {
		writeError(w, http.StatusBadRequest, "邮箱地址不能为空")
		return
	}
	if p.AuthMethod != "oauth2" && p.Password == "" {
		writeError(w, http.StatusBadRequest, "密码或授权码不能为空")
		return
	}

	acc, err := s.buildCandidateAccount(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if acc.IMAPHost == "" || acc.SMTPHost == "" {
		writeError(w, http.StatusBadRequest, "请填写完整的 IMAP 与 SMTP 服务器地址")
		return
	}

	// Verify connection before persisting
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.Mail.TestConnection(ctx, acc); err != nil {
		applog.Error("imap", "添加邮箱验证失败: "+acc.Email, err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	if err := s.Store.CreateAccount(acc); err != nil {
		applog.Error("system", "保存邮箱账号失败: "+acc.Email, err.Error())
		writeError(w, http.StatusInternalServerError, "保存账号失败: "+err.Error())
		return
	}

	applog.Info("system", "已添加邮箱账号: "+acc.Email, "provider="+acc.Provider+" dbDir="+acc.DBDir)
	s.Syncer.Broadcast(mail.Event{Type: "accounts_changed", AccountID: acc.ID})
	s.Syncer.TriggerAccountSync(acc.ID)

	writeJSON(w, http.StatusCreated, map[string]any{"account": acc})
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetAccount(id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}
	var p accountPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(p.DisplayName) != "" {
		existing.DisplayName = strings.TrimSpace(p.DisplayName)
	}
	if strings.TrimSpace(p.Color) != "" {
		existing.Color = strings.TrimSpace(p.Color)
	}
	if strings.TrimSpace(p.IMAPHost) != "" {
		existing.IMAPHost = strings.TrimSpace(p.IMAPHost)
	}
	if p.IMAPPort > 0 {
		existing.IMAPPort = p.IMAPPort
	}
	if p.IMAPSecurity != "" {
		existing.IMAPSecurity = p.IMAPSecurity
	}
	if strings.TrimSpace(p.SMTPHost) != "" {
		existing.SMTPHost = strings.TrimSpace(p.SMTPHost)
	}
	if p.SMTPPort > 0 {
		existing.SMTPPort = p.SMTPPort
	}
	if p.SMTPSecurity != "" {
		existing.SMTPSecurity = p.SMTPSecurity
	}
	if strings.TrimSpace(p.Username) != "" {
		existing.Username = strings.TrimSpace(p.Username)
	}
	if strings.TrimSpace(p.AuthMethod) != "" {
		existing.AuthMethod = strings.TrimSpace(p.AuthMethod)
	}
	if p.Password != "" {
		rawPass := strings.Trim(p.Password, "\r\n\t")
		if existing.Provider == "qq" || existing.Provider == "gmail" {
			rawPass = strings.ReplaceAll(strings.TrimSpace(rawPass), " ", "")
		}
		enc, err := s.Vault.Encrypt(rawPass)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		existing.PasswordEnc = enc
		existing.LastError = ""
	}
	if p.RequiresIMAPID != nil {
		existing.RequiresIMAPID = *p.RequiresIMAPID
	}
	if p.SyncEnabled != nil {
		existing.SyncEnabled = *p.SyncEnabled
	}
	if p.CardDAVURL != nil {
		existing.CardDAVURL = strings.TrimSpace(*p.CardDAVURL)
	}

	if err := s.Store.UpdateAccount(existing); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p.Password != "" {
		_ = s.Store.UpdateAccountSyncStatus(existing.ID, nil, "")
	}
	s.Syncer.Broadcast(mail.Event{Type: "accounts_changed", AccountID: existing.ID})
	writeJSON(w, http.StatusOK, map[string]any{"account": existing})
}

func (s *Server) handleGetAccountStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	acc, err := s.Store.GetAccount(id)
	if err != nil || acc == nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}
	storage, summary, err := s.Store.GetAccountStorageAndSummary(acc.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	oauthConfigured := false
	oauthSupported := acc.Provider == "gmail" || acc.Provider == "outlook"
	if oauthSupported {
		cfg := s.OAuth.GetProviderConfig(acc.Provider, s.resolvePublicURL(r))
		oauthConfigured = cfg.Configured
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"account":           acc,
		"syncing":           s.Syncer.IsSyncing(acc.ID),
		"oauthSupported":    oauthSupported,
		"oauthConfigured":   oauthConfigured,
		"hasRefreshToken":   acc.RefreshTokenEnc != "",
		"hasPassword":       acc.PasswordEnc != "",
		"defaultCarddavUrl": provider.DefaultCardDAVURL(acc.Provider, acc.IMAPHost, acc.Email),
		"storage":           storage,
		"summary":           summary,
	})
}

func (s *Server) handleGetAccountPassword(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	acc, err := s.Store.GetAccount(id)
	if err != nil || acc == nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}
	if acc.PasswordEnc == "" {
		writeError(w, http.StatusNotFound, "该账号未保存密码或授权码（可能使用 OAuth 2.0 授权）")
		return
	}
	plain, err := s.Vault.Decrypt(acc.PasswordEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "解密保存的密码失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{"password": plain})
}

func (s *Server) handleSystemStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.Store.GetSystemStats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "获取系统总览统计失败: "+err.Error())
		return
	}
	if s.Syncer != nil {
		for i := range stats.Accounts {
			if s.Syncer.IsSyncing(stats.Accounts[i].ID) {
				stats.Accounts[i].Syncing = true
				stats.SyncingCount++
			}
		}
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleTestExistingAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetAccount(id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}

	var p accountPayload
	_ = decodeJSON(r, &p)

	candidate := *existing
	if strings.TrimSpace(p.IMAPHost) != "" {
		candidate.IMAPHost = strings.TrimSpace(p.IMAPHost)
	}
	if p.IMAPPort > 0 {
		candidate.IMAPPort = p.IMAPPort
	}
	if p.IMAPSecurity != "" {
		candidate.IMAPSecurity = p.IMAPSecurity
	}
	if strings.TrimSpace(p.Username) != "" {
		candidate.Username = strings.TrimSpace(p.Username)
	}
	if strings.TrimSpace(p.AuthMethod) != "" {
		candidate.AuthMethod = strings.TrimSpace(p.AuthMethod)
	}
	if p.RequiresIMAPID != nil {
		candidate.RequiresIMAPID = *p.RequiresIMAPID
	}
	if p.Password != "" {
		rawPass := strings.Trim(p.Password, "\r\n\t")
		if existing.Provider == "qq" || existing.Provider == "gmail" {
			rawPass = strings.ReplaceAll(strings.TrimSpace(rawPass), " ", "")
		}
		enc, err := s.Vault.Encrypt(rawPass)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		candidate.PasswordEnc = enc
		candidate.AuthMethod = "password"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.Mail.TestConnection(ctx, &candidate); err != nil {
		applog.Error("imap", "账号连接测试失败: "+candidate.Email, err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	applog.Info("imap", "账号连接测试成功: "+candidate.Email, candidate.IMAPHost)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "IMAP 连接与身份认证验证成功！"})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteAccount(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Syncer.Broadcast(mail.Event{Type: "accounts_changed", AccountID: id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleReorderAccounts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountIDs []string `json:"accountIds"`
	}
	if err := decodeJSON(r, &body); err != nil || len(body.AccountIDs) == 0 {
		writeError(w, http.StatusBadRequest, "请提供有效的账号排序列表")
		return
	}
	if err := s.Store.ReorderAccounts(body.AccountIDs); err != nil {
		writeError(w, http.StatusInternalServerError, "保存账号顺序失败: "+err.Error())
		return
	}
	s.Syncer.Broadcast(mail.Event{Type: "accounts_changed"})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	acc, err := s.Store.GetAccount(id)
	if err != nil || acc == nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}
	started := s.Syncer.TriggerAccountSync(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": started})
}

func (s *Server) handleSyncAll(w http.ResponseWriter, r *http.Request) {
	s.Syncer.SyncAllAsync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// OAuth 2.0 Start & Callback

func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	prov := r.PathValue("provider")
	accountID := r.URL.Query().Get("accountId")
	authURL, err := s.OAuth.StartAuth(prov, accountID, s.resolvePublicURL(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authUrl": authURL})
}

func (s *Server) handleOAuthTest(w http.ResponseWriter, r *http.Request) {
	prov := r.PathValue("provider")
	var body struct {
		TenantID string `json:"tenantId"`
	}
	_ = decodeJSON(r, &body)

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	report, err := s.OAuth.TestConnectivity(ctx, prov, body.TenantID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	prov := r.PathValue("provider")
	if errDesc := r.URL.Query().Get("error_description"); errDesc != "" {
		errCode := r.URL.Query().Get("error")
		applog.Error("oauth", "OAuth 服务商返回错误 ("+prov+")", errCode+": "+errDesc)
		writeOAuthCallbackPage(w, "error", errDesc)
		return
	}
	if errCode := r.URL.Query().Get("error"); errCode != "" {
		applog.Error("oauth", "OAuth 服务商返回错误 ("+prov+")", errCode)
		writeOAuthCallbackPage(w, "error", errCode)
		return
	}

	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		applog.Error("oauth", "OAuth 回调缺少 state 或 code 参数 ("+prov+")", r.URL.RawQuery)
		writeOAuthCallbackPage(w, "error", "缺少 OAuth 回调参数")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	res, err := s.OAuth.HandleCallback(ctx, prov, state, code)
	if err != nil {
		applog.Error("oauth", "OAuth 回调处理失败 ("+prov+")", err.Error())
		writeOAuthCallbackPage(w, "error", err.Error())
		return
	}

	accEnc, err := s.Vault.Encrypt(res.Token.AccessToken)
	if err != nil {
		writeOAuthCallbackPage(w, "error", "加密 Token 失败")
		return
	}
	refEnc, err := s.Vault.Encrypt(res.Token.RefreshToken)
	if err != nil {
		writeOAuthCallbackPage(w, "error", "加密 Refresh Token 失败")
		return
	}
	expiry := res.Token.Expiry
	if expiry.IsZero() {
		expiry = time.Now().Add(50 * time.Minute)
	}

	preset := provider.FindPreset(prov)
	var existing *db.Account
	if res.AccountID != "" {
		existing, _ = s.Store.GetAccount(res.AccountID)
		if existing != nil && !strings.EqualFold(strings.TrimSpace(existing.Email), strings.TrimSpace(res.Email)) {
			msg := fmt.Sprintf("授权账号不匹配：当前正在为 %s 重新授权，但登录返回的账号是 %s。请重新点击授权并选择 %s，或前往「添加邮箱」新增 %s。",
				existing.Email, res.Email, existing.Email, res.Email)
			applog.Error("oauth", "OAuth 重新授权账号不匹配 ("+prov+")", msg)
			writeOAuthCallbackPage(w, "error", msg)
			return
		}
	}
	if existing == nil {
		existing, _ = s.Store.FindAccountByEmailAndProvider(res.Email, prov)
	}

	var targetID string
	if existing != nil {
		if refEnc == "" {
			refEnc = existing.RefreshTokenEnc
		}
		_ = s.Store.UpdateAccountTokens(existing.ID, accEnc, refEnc, expiry)
		targetID = existing.ID
	} else {
		acc := &db.Account{
			ID:              uuid.NewString(),
			Provider:        prov,
			DisplayName:     res.DisplayName,
			Email:           res.Email,
			Color:           preset.Color,
			AuthMethod:      "oauth2",
			IMAPHost:        preset.IMAPHost,
			IMAPPort:        preset.IMAPPort,
			IMAPSecurity:    string(preset.IMAPSecurity),
			SMTPHost:        preset.SMTPHost,
			SMTPPort:        preset.SMTPPort,
			SMTPSecurity:    string(preset.SMTPSecurity),
			Username:        res.Email,
			AccessTokenEnc:  accEnc,
			RefreshTokenEnc: refEnc,
			TokenExpiry:     &expiry,
			SyncEnabled:     true,
			CreatedAt:       time.Now().UTC(),
		}
		if err := s.Store.CreateAccount(acc); err != nil {
			writeOAuthCallbackPage(w, "error", "保存账号失败")
			return
		}
		targetID = acc.ID
	}

	applog.Info("oauth", "OAuth 2.0 授权成功: "+res.Email, "provider="+prov)
	s.OAuth.InvalidateGraphCache(targetID)
	s.Syncer.Broadcast(mail.Event{Type: "accounts_changed", AccountID: targetID})
	s.Syncer.TriggerAccountSync(targetID)

	writeOAuthCallbackPage(w, "success", res.Email)
}

func writeOAuthCallbackPage(w http.ResponseWriter, status, msg string) {
	isOK := status == "success"
	title := "OAuth 2.0 授权成功"
	subtitle := "账号已完成授权并开始后台同步，您可以关闭此页面返回 WebMail。"
	accent := "#16a34a"
	icon := "✓"
	if !isOK {
		title = "OAuth 2.0 授权失败"
		subtitle = "请返回 WebMail 重试授权或检查运行日志。"
		accent = "#dc2626"
		icon = "✕"
	}

	payloadJSON, _ := json.Marshal(map[string]any{
		"type":    "webmail:oauth_result",
		"status":  status,
		"message": msg,
		"ts":      time.Now().UnixMilli(),
	})
	_ = oauth.BuildCallbackRedirect

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>%s - WebMail</title>
  <style>
    body { margin: 0; min-height: 100dvh; display: flex; align-items: center; justify-content: center; background: #f4f6fa; color: #0f172a; font-family: "PingFang SC", "Microsoft YaHei", -apple-system, sans-serif; padding: 20px; box-sizing: border-box; }
    .card { width: min(440px, 100%%); background: #fff; border: 1px solid #dbe2ee; border-radius: 16px; padding: 28px 24px; text-align: center; box-shadow: 0 12px 36px rgba(15,23,42,0.08); }
    .badge { width: 48px; height: 48px; border-radius: 999px; margin: 0 auto 14px; display: flex; align-items: center; justify-content: center; font-size: 22px; font-weight: 700; color: #fff; background: %s; }
    h1 { margin: 0 0 8px; font-size: 18px; }
    p { margin: 0 0 12px; font-size: 13px; color: #475569; line-height: 1.6; word-break: break-word; }
    .detail { background: #f8fafc; border: 1px solid #e2e8f0; border-radius: 10px; padding: 10px 12px; font-size: 12px; color: #334155; margin-bottom: 18px; word-break: break-all; }
    .actions { display: flex; gap: 10px; justify-content: center; flex-wrap: wrap; }
    a, button { appearance: none; border: 1px solid #cbd5e1; background: #fff; color: #0f172a; padding: 8px 16px; border-radius: 10px; font-size: 13px; font-weight: 600; text-decoration: none; cursor: pointer; }
    .primary { background: #0b6ef3; border-color: #0b6ef3; color: #fff; }
  </style>
</head>
<body>
  <div class="card">
    <div class="badge">%s</div>
    <h1>%s</h1>
    <p>%s</p>
    <div class="detail">%s</div>
    <div class="actions">
      <button type="button" class="primary" onclick="window.close()">关闭此页面</button>
      <a href="/">返回 WebMail</a>
    </div>
  </div>
  <script>
    (function () {
      try { window.history.replaceState({}, '', '/'); } catch (e) {}
      var payload = %s;
      var notifiedOpener = false;
      try {
        if (window.opener && !window.opener.closed) {
          window.opener.postMessage(payload, window.location.origin);
          notifiedOpener = true;
        }
      } catch (e) {}
      try {
        if (typeof BroadcastChannel !== 'undefined') {
          var bc = new BroadcastChannel('webmail_oauth');
          bc.postMessage(payload);
          bc.close();
        }
      } catch (e) {}
      try {
        localStorage.setItem('webmail_oauth_event', JSON.stringify(payload));
      } catch (e) {}
      if (payload.status === 'success') {
        setTimeout(function () { window.close(); }, notifiedOpener ? 600 : 900);
      }
    })();
  </script>
</body>
</html>`,
		html.EscapeString(title),
		accent,
		icon,
		html.EscapeString(title),
		html.EscapeString(subtitle),
		html.EscapeString(msg),
		string(payloadJSON),
	)
}
