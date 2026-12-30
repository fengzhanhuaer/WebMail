package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"webmail/internal/config"
	"webmail/internal/crypto"
	"webmail/internal/db"
	"webmail/internal/mail"
	"webmail/internal/oauth"
)

func newTestServerWithShardLimit(t *testing.T, maxShardBytes int64) *Server {
	t.Helper()
	dir := t.TempDir()
	store, err := db.OpenWithShardLimit(dir, maxShardBytes)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{
		Port:                "8080",
		DataDir:             dir,
		PublicURL:           "",
		MasterKey:           "test-master-key-0123456789abcdef0123456789abcdef",
		AuthUsername:        "admin",
		AuthPassword:        "compose-pass-123",
		MaxMailDBMB:         2048,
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

func newTestServer(t *testing.T) *Server {
	return newTestServerWithShardLimit(t, db.DefaultMaxShardBytes)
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

func TestAuthLoginAndMultiAccountIsolatedDBs(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// 1. Master DB exists at <DataDir>/master.db
	if _, err := os.Stat(filepath.Join(srv.Cfg.DataDir, "master.db")); err != nil {
		t.Fatalf("expected master.db to exist: %v", err)
	}

	// 2. Initial status should be unauthenticated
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

	// 3a. Wrong credentials must be rejected
	badBody := bytes.NewBufferString(`{"username":"admin","password":"wrong"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", badBody)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", rec.Code)
	}

	// 3b. Login with compose-configured username & password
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

	// 4. Seed two separate accounts (QQ + 163) to verify isolated per-account DBs & unified inbox
	accQQ := &db.Account{
		ID: uuid.NewString(), Provider: "qq", DisplayName: "我的QQ邮箱", Email: "demo@qq.com",
		Color: "#12B7F5", AuthMethod: "password", IMAPHost: "imap.qq.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qq.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "demo@qq.com",
		SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	acc163 := &db.Account{
		ID: uuid.NewString(), Provider: "163", DisplayName: "我的163邮箱", Email: "work@163.com",
		Color: "#D92B2B", AuthMethod: "password", IMAPHost: "imap.163.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.163.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "work@163.com",
		SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(accQQ); err != nil {
		t.Fatalf("create qq account: %v", err)
	}
	if err := srv.Store.CreateAccount(acc163); err != nil {
		t.Fatalf("create 163 account: %v", err)
	}

	// Verify both accounts have independent directories, meta.db, and mail_0001.db
	for _, acc := range []*db.Account{accQQ, acc163} {
		accDir := filepath.Join(srv.Cfg.DataDir, "accounts", acc.DBDir)
		for _, fn := range []string{"meta.db", "mail_0001.db"} {
			if _, err := os.Stat(filepath.Join(accDir, fn)); err != nil {
				t.Fatalf("expected isolated %s for %s: %v", fn, acc.Email, err)
			}
		}
	}

	folderQQ, _ := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: accQQ.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	folder163, _ := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: acc163.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})

	attDirQQ, _ := srv.Store.AccountAttachmentsDir(accQQ.ID)
	rawQQ := []byte("From: Alice <alice@163.com>\r\n" +
		"To: demo@qq.com\r\n" +
		"Subject: =?UTF-8?B?5Zyo5a625Y+R56Wo5a6h5qC46YCa55+l?=\r\n" + // "在家发票审核通知"
		"Date: Tue, 29 Dec 2026 10:00:00 +0800\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"你好，请查收本月的报销发票与 Docker 部署文档。\r\n")
	parsedQQ, err := mail.ParseRawMessage(rawQQ, attDirQQ, accQQ.ID, folderQQ.ID, 42)
	if err != nil {
		t.Fatalf("parse raw qq: %v", err)
	}
	if err := srv.Store.UpsertMessage(parsedQQ); err != nil {
		t.Fatalf("upsert qq msg: %v", err)
	}
	_ = srv.Store.RefreshFolderCounts(accQQ.ID, folderQQ.ID)

	attDir163, _ := srv.Store.AccountAttachmentsDir(acc163.ID)
	raw163 := []byte("From: Bob <bob@outlook.com>\r\n" +
		"To: work@163.com\r\n" +
		"Subject: Docker Cluster Report\r\n" +
		"Date: Wed, 30 Dec 2026 11:00:00 +0800\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Monthly Docker infrastructure update.\r\n")
	parsed163, _ := mail.ParseRawMessage(raw163, attDir163, acc163.ID, folder163.ID, 7)
	if err := srv.Store.UpsertMessage(parsed163); err != nil {
		t.Fatalf("upsert 163 msg: %v", err)
	}
	_ = srv.Store.RefreshFolderCounts(acc163.ID, folder163.ID)

	// 5. Unified inbox search for "Docker" must aggregate results across BOTH account DBs sorted newest-first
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
	if listResp.Total != 2 || len(listResp.Messages) != 2 {
		t.Fatalf("expected 2 unified search results for Docker, got %+v", listResp)
	}
	if listResp.Messages[0].AccountEmail != "work@163.com" {
		t.Fatalf("expected newer 163 message first, got %s", listResp.Messages[0].AccountEmail)
	}

	// 6. Short 2-char Chinese query ("发票") should match QQ account via LIKE fallback
	req = httptest.NewRequest(http.MethodGet, "/api/messages?view=unified:inbox&q=%E5%8F%91%E7%A5%A8", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if listResp.Total != 1 || listResp.Messages[0].AccountEmail != "demo@qq.com" {
		t.Fatalf("expected 1 search result for 发票 from qq, got %+v", listResp)
	}
}

func TestAccountDBShardingRolloverAndCrossShardSearch(t *testing.T) {
	// Use a small 64KB shard limit in unit test to trigger real automatic rollover (default in prod is 2GB)
	srv := newTestServerWithShardLimit(t, 64*1024)

	acc := &db.Account{
		ID: uuid.NewString(), Provider: "gmail", DisplayName: "Big Archive", Email: "archive@gmail.com",
		Color: "#EA4335", AuthMethod: "oauth2", IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "archive@gmail.com",
		SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}
	folder, err := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: acc.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	if err != nil {
		t.Fatalf("upsert folder: %v", err)
	}

	// Insert 6 emails with ~28KB distinct body each -> must automatically roll over across multiple shards
	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	for i := 1; i <= 6; i++ {
		padding := strings.Repeat(fmt.Sprintf("block-%02d-payload-data-", i), 1200)
		msg := &db.MessageDetail{
			MessageSummary: db.MessageSummary{
				ID:        uuid.NewString(),
				AccountID: acc.ID,
				FolderID:  folder.ID,
				UID:       uint32(i),
				Subject:   fmt.Sprintf("Sharded Message #%d KeywordShard%d", i, i),
				FromName:  "Sender",
				FromEmail: "sender@example.com",
				To:        []db.Address{{Email: acc.Email}},
				Snippet:   fmt.Sprintf("Snippet %d", i),
				Date:      baseTime.Add(time.Duration(i) * time.Hour),
				SizeBytes: int64(len(padding)),
				IsSeen:    i%2 == 0,
			},
			BodyText: padding,
		}
		if err := srv.Store.UpsertMessage(msg); err != nil {
			t.Fatalf("upsert msg %d: %v", i, err)
		}
	}
	if err := srv.Store.RefreshFolderCounts(acc.ID, folder.ID); err != nil {
		t.Fatalf("refresh folder counts: %v", err)
	}

	shards, err := srv.Store.ListAccountShards(acc.ID)
	if err != nil {
		t.Fatalf("list shards: %v", err)
	}
	if len(shards) < 2 {
		t.Fatalf("expected automatic shard rollover to create >= 2 shards, got %d (%+v)", len(shards), shards)
	}

	// Verify only the latest shard is active and older shards are sealed on disk
	activeCount := 0
	accDir, _ := srv.Store.AccountDirPath(acc.ID)
	for _, sh := range shards {
		if sh.IsActive {
			activeCount++
		}
		if _, err := os.Stat(filepath.Join(accDir, sh.FileName)); err != nil {
			t.Fatalf("shard file %s missing on disk: %v", sh.FileName, err)
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active shard, got %d", activeCount)
	}

	// Verify cross-shard folder counts (6 total, 3 unread)
	updatedFolder, _ := srv.Store.GetFolderInAccount(acc.ID, folder.ID)
	if updatedFolder.TotalCount != 6 || updatedFolder.UnreadCount != 3 {
		t.Fatalf("expected total=6 unread=3 across shards, got total=%d unread=%d", updatedFolder.TotalCount, updatedFolder.UnreadCount)
	}

	// Verify cross-shard FTS5 search finds both the oldest message (in sealed mail_0001.db) and newest (in active shard)
	resOld, totalOld, err := srv.Store.ListMessages(db.MessageQuery{AccountID: acc.ID, Search: "KeywordShard1"})
	if err != nil || totalOld != 1 || len(resOld) != 1 {
		t.Fatalf("expected to find KeywordShard1 in sealed shard, got total=%d err=%v", totalOld, err)
	}
	resNew, totalNew, err := srv.Store.ListMessages(db.MessageQuery{AccountID: acc.ID, Search: "KeywordShard6"})
	if err != nil || totalNew != 1 || len(resNew) != 1 {
		t.Fatalf("expected to find KeywordShard6 in active shard, got total=%d err=%v", totalNew, err)
	}

	// Verify updating flag on an older message in a sealed shard works and updates unread count
	seenTrue := true
	if err := srv.Store.UpdateMessageFlags(acc.ID, resOld[0].ID, &seenTrue, nil); err != nil {
		t.Fatalf("update flag on sealed shard: %v", err)
	}
	updatedFolder, _ = srv.Store.GetFolderInAccount(acc.ID, folder.ID)
	if updatedFolder.UnreadCount != 2 {
		t.Fatalf("expected unread=2 after marking sealed shard msg seen, got %d", updatedFolder.UnreadCount)
	}
}

func TestResolvePublicURLBehindReverseProxy(t *testing.T) {
	srv := newTestServer(t)

	// Behind Caddy reverse proxy without PUBLIC_URL env set
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.Host = "mail.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := srv.resolvePublicURL(req); got != "https://mail.example.com" {
		t.Fatalf("expected https://mail.example.com, got %q", got)
	}

	// Explicit PUBLIC_URL overrides headers
	srv.Cfg.PublicURL = "https://override.example.com"
	if got := srv.resolvePublicURL(req); got != "https://override.example.com" {
		t.Fatalf("expected override URL, got %q", got)
	}
}
