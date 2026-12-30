package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"thunderweb/internal/config"
	"thunderweb/internal/crypto"
	"thunderweb/internal/db"
	"thunderweb/internal/mail"
	"thunderweb/internal/oauth"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{
		Port:                "8080",
		DataDir:             dir,
		PublicURL:           "http://localhost:8080",
		MasterKey:           "test-master-key-0123456789abcdef0123456789abcdef",
		AuthUsername:        "admin",
		AuthPassword:        "compose-pass-123",
		SyncIntervalSeconds: 180,
		MicrosoftTenantID:   "common",
	}
	vault := crypto.NewVault(cfg.MasterKey)
	oauthMgr := oauth.NewManager(cfg, store, vault)
	mailSvc := &mail.ClientService{Store: store, Vault: vault, OAuth: oauthMgr}
	syncer := mail.NewSyncer(mailSvc, 3*time.Minute)

	srv := &Server{
		Cfg:    cfg,
		Store:  store,
		Vault:  vault,
		OAuth:  oauthMgr,
		Mail:   mailSvc,
		Syncer: syncer,
	}
	if err := srv.InitAuth(); err != nil {
		t.Fatalf("init auth: %v", err)
	}
	return srv
}

func TestCryptoEncryptDecryptAndSession(t *testing.T) {
	v := crypto.NewVault("super-secret-master-key-1234567890")
	enc, err := v.Encrypt("my-qq-auth-code-1234")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	dec, err := v.Decrypt(enc)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != "my-qq-auth-code-1234" {
		t.Fatalf("expected decrypted match, got %q", dec)
	}

	tok, err := v.SignSession(time.Hour)
	if err != nil {
		t.Fatalf("sign session: %v", err)
	}
	if !v.VerifySession(tok) {
		t.Fatalf("expected valid session token")
	}
	if v.VerifySession(tok + "tampered") {
		t.Fatalf("expected tampered token to fail")
	}
}

func TestAuthSetupLoginAndMessageSearch(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// 1. Initial status should be unauthenticated
	req := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status code: %d", rec.Code)
	}
	var st map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st["authenticated"] != false {
		t.Fatalf("unexpected auth status: %+v", st)
	}

	// 2a. Wrong credentials must be rejected
	badBody := bytes.NewBufferString(`{"username":"admin","password":"wrong"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", badBody)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", rec.Code)
	}

	// 2b. Login with compose-configured username & password
	body := bytes.NewBufferString(`{"username":"admin","password":"compose-pass-123"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", body)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie")
	}

	// 3. Seed an account, folder, and Chinese + English messages to test Unified Inbox & FTS5 search
	acc := &db.Account{
		ID:           uuid.NewString(),
		Provider:     "qq",
		DisplayName:  "我的QQ邮箱",
		Email:        "demo@qq.com",
		Color:        "#12B7F5",
		AuthMethod:   "password",
		IMAPHost:     "imap.qq.com",
		IMAPPort:     993,
		IMAPSecurity: "tls",
		SMTPHost:     "smtp.qq.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		Username:     "demo@qq.com",
		SyncEnabled:  true,
		CreatedAt:    time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}
	folder, err := srv.Store.UpsertFolder(&db.Folder{
		ID:          uuid.NewString(),
		AccountID:   acc.ID,
		RemoteName:  "INBOX",
		DisplayName: "收件箱",
		Role:        "inbox",
		SortOrder:   10,
	})
	if err != nil {
		t.Fatalf("upsert folder: %v", err)
	}

	rawEmail := []byte("From: Alice <alice@163.com>\r\n" +
		"To: demo@qq.com\r\n" +
		"Subject: =?UTF-8?B?5Zyo5a625Y+R56Wo5a6h5qC46YCa55+l?=\r\n" + // "在家发票审核通知"
		"Date: Tue, 29 Dec 2026 10:00:00 +0800\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"你好，请查收本月的报销发票与 Docker 部署文档。\r\n")

	parsed, err := mail.ParseRawMessage(rawEmail, srv.Cfg.DataDir, acc.ID, folder.ID, 42)
	if err != nil {
		t.Fatalf("parse raw: %v", err)
	}
	if err := srv.Store.UpsertMessage(parsed); err != nil {
		t.Fatalf("upsert message: %v", err)
	}
	_ = srv.Store.RefreshFolderCounts(folder.ID)

	// 4. Query unified inbox via HTTP with cookie
	req = httptest.NewRequest(http.MethodGet, "/api/messages?view=unified:inbox&q=Docker", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list messages failed: %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Messages []db.MessageSummary `json:"messages"`
		Total    int                 `json:"total"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if listResp.Total != 1 || len(listResp.Messages) != 1 {
		t.Fatalf("expected 1 search result for Docker, got %+v", listResp)
	}

	// 5. Short 2-char Chinese query ("发票") should also match via LIKE fallback
	req = httptest.NewRequest(http.MethodGet, "/api/messages?view=unified:inbox&q=%E5%8F%91%E7%A5%A8", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if listResp.Total != 1 {
		t.Fatalf("expected 1 search result for 发票, got %d", listResp.Total)
	}
}
