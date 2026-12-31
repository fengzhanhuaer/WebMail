package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"webmail/internal/db"
	"webmail/internal/mail"
)

// Minimal valid 1x1 PNG bytes
var tinyPNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

func loginTestCookies(t *testing.T, h http.Handler) []*http.Cookie {
	t.Helper()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"compose-pass-123"}`))
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	return loginRec.Result().Cookies()
}

func seedTestAccount(t *testing.T, srv *Server, provider, email string) *db.Account {
	t.Helper()
	acc := &db.Account{
		ID:           uuid.NewString(),
		Provider:     provider,
		DisplayName:  email,
		Email:        email,
		Color:        "#0A84FF",
		AuthMethod:   "password",
		IMAPHost:     "imap.example.com",
		IMAPPort:     993,
		IMAPSecurity: "tls",
		SMTPHost:     "smtp.example.com",
		SMTPPort:     465,
		SMTPSecurity: "tls",
		Username:     email,
		SyncEnabled:  true,
		CreatedAt:    time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}
	return acc
}

func TestRemoteImagePerAccountPartitionedCacheAndStats(t *testing.T) {
	var hits atomic.Int32
	imgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(tinyPNG)
	}))
	defer imgServer.Close()

	srv := newTestServer(t)
	remoteSvc := mail.NewRemoteImageService(srv.Store)
	remoteSvc.HTTPClient = imgServer.Client()
	srv.RemoteImages = remoteSvc
	srv.Mail.RemoteImages = remoteSvc
	t.Cleanup(remoteSvc.Stop)

	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	accA := seedTestAccount(t, srv, "gmail", "alice@gmail.com")
	accB := seedTestAccount(t, srv, "qq", "bob@qq.com")

	imgURL := imgServer.URL + "/assets/logo.png"
	imgHost := mail.ExtractURLHost(imgURL)

	// 1. Before whitelisting, allowOnce=false must block without fetching
	cacheBody, _ := json.Marshal(map[string]any{
		"accountId":   accA.ID,
		"urls":        []string{imgURL},
		"senderEmail": "news@example.com",
		"allowOnce":   false,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/remote-images/cache", bytes.NewReader(cacheBody))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cache blocked check failed: %d %s", rec.Code, rec.Body.String())
	}
	var cacheResp struct {
		Resolved map[string]string `json:"resolved"`
		Blocked  []string          `json:"blocked"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &cacheResp)
	if len(cacheResp.Resolved) != 0 || len(cacheResp.Blocked) != 1 || hits.Load() != 0 {
		t.Fatalf("expected remote image blocked with 0 fetches, got resolved=%v blocked=%v hits=%d", cacheResp.Resolved, cacheResp.Blocked, hits.Load())
	}

	// 2. Add host domain to whitelist
	wlBody, _ := json.Marshal(map[string]any{
		"domains": []string{imgHost},
		"kind":    db.WhitelistKindDomain,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/remote-images/whitelist", bytes.NewReader(wlBody))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("add whitelist failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Now allowOnce=false automatically downloads & caches into Account A's isolated directory
	req = httptest.NewRequest(http.MethodPost, "/api/remote-images/cache", bytes.NewReader(cacheBody))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cache whitelisted failed: %d %s", rec.Code, rec.Body.String())
	}
	cacheResp.Resolved = nil
	cacheResp.Blocked = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &cacheResp)
	localURL := cacheResp.Resolved[imgURL]
	if localURL == "" || !strings.HasPrefix(localURL, "/api/remote-images/file/"+accA.ID+"/") {
		t.Fatalf("expected per-account signed local URL, got %q", localURL)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream fetch, got %d", hits.Load())
	}

	// 4. Verify partitioned per-account path: <DataDir>/accounts/<accA.DBDir>/remote_images/<domain>/<h0:2>/<hash>.png
	urlHash := mail.HashRemoteImageURL(imgURL)
	entry, err := srv.Store.GetAccountRemoteImageCache(accA.ID, urlHash)
	if err != nil || entry == nil {
		t.Fatalf("expected account A cache DB entry, err=%v", err)
	}
	if other, _ := srv.Store.GetAccountRemoteImageCache(accB.ID, urlHash); other != nil {
		t.Fatalf("expected account B cache to stay isolated and empty")
	}
	expectedRel := "remote_images/" + imgHost + "/" + urlHash[0:2] + "/" + urlHash + ".png"
	if entry.StoragePath != expectedRel {
		t.Fatalf("expected partitioned path %q, got %q", expectedRel, entry.StoragePath)
	}
	diskPath := filepath.Join(srv.Cfg.DataDir, "accounts", accA.DBDir, filepath.FromSlash(entry.StoragePath))
	if st, err := os.Stat(diskPath); err != nil || st.Size() != int64(len(tinyPNG)) {
		t.Fatalf("expected cached file on disk at %s, err=%v", diskPath, err)
	}

	// 5. Repeat request hits local disk without calling upstream again
	req = httptest.NewRequest(http.MethodPost, "/api/remote-images/cache", bytes.NewReader(cacheBody))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if hits.Load() != 1 {
		t.Fatalf("expected local cache reuse (hits=1), got %d", hits.Load())
	}

	// 6. Serve cached image WITHOUT cookies using signed token (sandboxed srcdoc iframe behavior)
	imgReq := httptest.NewRequest(http.MethodGet, localURL, nil)
	imgRec := httptest.NewRecorder()
	h.ServeHTTP(imgRec, imgReq)
	if imgRec.Code != http.StatusOK || !bytes.Equal(imgRec.Body.Bytes(), tinyPNG) {
		t.Fatalf("expected 200 and matching PNG bytes, got %d", imgRec.Code)
	}

	// 7. Tampered token without cookie must be rejected with 401
	badImgReq := httptest.NewRequest(http.MethodGet, "/api/remote-images/file/"+accA.ID+"/"+urlHash+"?t=r1.9999999999.deadbeef", nil)
	badImgRec := httptest.NewRecorder()
	h.ServeHTTP(badImgRec, badImgReq)
	if badImgRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered token, got %d", badImgRec.Code)
	}

	// 8. Account storage stats API reports per-account remote image count, bytes, and shard details
	statsReq := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accA.ID+"/stats", nil)
	for _, c := range cookies {
		statsReq.AddCookie(c)
	}
	statsRec := httptest.NewRecorder()
	h.ServeHTTP(statsRec, statsReq)
	if statsRec.Code != http.StatusOK {
		t.Fatalf("account stats failed: %d %s", statsRec.Code, statsRec.Body.String())
	}
	var statsPayload struct {
		Storage db.AccountStorageStats `json:"storage"`
		Summary db.AccountSummaryStats `json:"summary"`
	}
	_ = json.Unmarshal(statsRec.Body.Bytes(), &statsPayload)
	if statsPayload.Storage.RemoteImagesCount != 1 || statsPayload.Storage.RemoteImagesBytes != int64(len(tinyPNG)) {
		t.Fatalf("unexpected account A remote image stats: %+v", statsPayload.Storage)
	}
	if statsPayload.Storage.TotalBytes <= 0 || len(statsPayload.Storage.Shards) == 0 {
		t.Fatalf("expected positive storage bytes and shard list, got %+v", statsPayload.Storage)
	}

	// 9. Background sync auto-download stores into Account B's isolated directory
	if err := srv.Store.AddRemoteImageWhitelist([]string{"trusted.org"}, db.WhitelistKindSender); err != nil {
		t.Fatalf("add sender whitelist: %v", err)
	}
	img2URL := imgServer.URL + "/banner/hero.png"
	remoteSvc.EnqueueAutoDownloadForMessage(accB.ID, `<p><img src="`+img2URL+`"></p>`, "bot@mail.trusted.org")
	img2Hash := mail.HashRemoteImageURL(img2URL)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if e, _ := srv.Store.GetAccountRemoteImageCache(accB.ID, img2Hash); e != nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if e, _ := srv.Store.GetAccountRemoteImageCache(accB.ID, img2Hash); e == nil {
		t.Fatalf("expected background worker to auto-download into account B")
	}

	// 10. Clearing only Account A's cache leaves Account B's cached image untouched
	delReq := httptest.NewRequest(http.MethodDelete, "/api/remote-images/cache?accountId="+accA.ID, nil)
	for _, c := range cookies {
		delReq.AddCookie(c)
	}
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("clear account A cache failed: %d", delRec.Code)
	}
	if _, err := os.Stat(diskPath); !os.IsNotExist(err) {
		t.Fatalf("expected account A disk cache removed, stat err=%v", err)
	}
	if e, _ := srv.Store.GetAccountRemoteImageCache(accB.ID, img2Hash); e == nil {
		t.Fatalf("expected account B cache to remain intact")
	}
}

func TestContactsCRUDAndImportFromMail(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	acc := seedTestAccount(t, srv, "gmail", "me@gmail.com")
	folder, err := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: acc.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	if err != nil {
		t.Fatalf("upsert folder: %v", err)
	}
	if err := srv.Store.UpsertMessage(&db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID:        uuid.NewString(),
			AccountID: acc.ID,
			FolderID:  folder.ID,
			UID:       1,
			Subject:   "项目进度",
			FromName:  "Alice Chen",
			FromEmail: "alice@partner.com",
			To:        []db.Address{{Name: "Me", Email: "me@gmail.com"}, {Name: "Bob Li", Email: "bob@partner.com"}},
			Date:      time.Now().UTC(),
		},
		BodyText: "Hi team",
	}); err != nil {
		t.Fatalf("upsert message: %v", err)
	}

	// 1. Create manual contact
	createReq := httptest.NewRequest(http.MethodPost, "/api/contacts", bytes.NewBufferString(`{"name":"老王","email":"wang@company.com","groupName":"同事","notes":"后端负责人"}`))
	for _, c := range cookies {
		createReq.AddCookie(c)
	}
	createRec := httptest.NewRecorder()
	h.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create contact failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Contact db.Contact `json:"contact"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	if created.Contact.ID == "" || created.Contact.Email != "wang@company.com" {
		t.Fatalf("unexpected created contact: %+v", created.Contact)
	}

	// 2. Import contacts from local synced messages (skips own email me@gmail.com)
	impReq := httptest.NewRequest(http.MethodPost, "/api/contacts/import-from-mail", nil)
	for _, c := range cookies {
		impReq.AddCookie(c)
	}
	impRec := httptest.NewRecorder()
	h.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import contacts failed: %d %s", impRec.Code, impRec.Body.String())
	}
	var impResp struct {
		Imported int          `json:"imported"`
		Contacts []db.Contact `json:"contacts"`
	}
	_ = json.Unmarshal(impRec.Body.Bytes(), &impResp)
	if impResp.Imported != 2 || len(impResp.Contacts) != 3 {
		t.Fatalf("expected 2 imported and 3 total contacts, got imported=%d total=%d", impResp.Imported, len(impResp.Contacts))
	}

	// 3. Search contacts by query & update manual contact
	updReq := httptest.NewRequest(http.MethodPut, "/api/contacts/"+created.Contact.ID, bytes.NewBufferString(`{"name":"王经理","email":"wang@company.com","groupName":"核心团队","notes":"架构师"}`))
	for _, c := range cookies {
		updReq.AddCookie(c)
	}
	updRec := httptest.NewRecorder()
	h.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update contact failed: %d %s", updRec.Code, updRec.Body.String())
	}

	// Auto-collect interaction should NOT overwrite manually edited name "王经理"
	_ = srv.Store.RecordContactInteraction("Wang", "wang@company.com", true)
	got, _ := srv.Store.GetContact(created.Contact.ID)
	if got == nil || got.Name != "王经理" || got.SendCount != 1 {
		t.Fatalf("expected manual name preserved and sendCount=1, got %+v", got)
	}

	// 4. Delete contact
	delReq := httptest.NewRequest(http.MethodDelete, "/api/contacts/"+created.Contact.ID, nil)
	for _, c := range cookies {
		delReq.AddCookie(c)
	}
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete contact failed: %d", delRec.Code)
	}
	if gone, _ := srv.Store.GetContact(created.Contact.ID); gone != nil {
		t.Fatalf("expected contact deleted")
	}
}

func TestSubdomainMatchingAndExtraction(t *testing.T) {
	if !db.DomainMatchesRule("avatars.githubusercontent.com", "githubusercontent.com") {
		t.Fatalf("expected subdomain match")
	}
	if db.DomainMatchesRule("evilgithubusercontent.com", "githubusercontent.com") {
		t.Fatalf("unexpected suffix false positive")
	}

	urls := mail.ExtractRemoteImageURLs(`
		<style>.bg { background: url("https://cdn.example.com/bg.png?a=1&amp;b=2"); }</style>
		<img src="https://img.example.com/pic.jpg" />
		<img src="/api/attachments/123?inline=1" />
	`)
	if len(urls) != 2 {
		t.Fatalf("expected 2 remote URLs, got %v", urls)
	}
}

func TestReorderAccountsPersistsOrder(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	a1 := seedTestAccount(t, srv, "outlook", "first@live.com")
	a2 := seedTestAccount(t, srv, "gmail", "second@gmail.com")
	a3 := seedTestAccount(t, srv, "qq", "third@qq.com")

	body, _ := json.Marshal(map[string]any{"accountIds": []string{a3.ID, a1.ID, a2.ID}})
	req := httptest.NewRequest(http.MethodPut, "/api/accounts/reorder", bytes.NewReader(body))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder failed: %d %s", rec.Code, rec.Body.String())
	}

	accs, err := srv.Store.ListAccounts()
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accs) != 3 || accs[0].ID != a3.ID || accs[1].ID != a1.ID || accs[2].ID != a2.ID {
		t.Fatalf("expected order [%s, %s, %s], got [%s, %s, %s]", a3.ID, a1.ID, a2.ID, accs[0].ID, accs[1].ID, accs[2].ID)
	}
}

func TestInlineAttachmentSignedTokenAndBackgroundURLs(t *testing.T) {
	// 1. Background attribute URL extraction
	urls := mail.ExtractRemoteImageURLs(`<body background="https://paper.example.com/bg.jpg"><td background="https://cdn.example.com/tile.png">hi</td></body>`)
	if len(urls) != 2 {
		t.Fatalf("expected 2 remote background URLs, got %v", urls)
	}

	// 2. GET /api/messages/{id} signs inline attachment URLs so sandboxed srcdoc iframe can load them without cookies
	srv := newTestServer(t)
	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	acc := seedTestAccount(t, srv, "qiye163", "user@ieslab.cn")
	folder, err := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: acc.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	if err != nil {
		t.Fatalf("upsert folder: %v", err)
	}

	attDir := filepath.Join(srv.Cfg.DataDir, "accounts", acc.DBDir, "attachments")
	attID := uuid.NewString()
	bucket := strings.ToLower(attID[:2])
	_ = os.MkdirAll(filepath.Join(attDir, bucket), 0o700)
	relPath := "attachments/" + bucket + "/" + attID + "_bg.png"
	if err := os.WriteFile(filepath.Join(attDir, bucket, attID+"_bg.png"), tinyPNG, 0o600); err != nil {
		t.Fatalf("write att: %v", err)
	}

	msgID := uuid.NewString()
	if err := srv.Store.UpsertMessage(&db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID:        msgID,
			AccountID: acc.ID,
			FolderID:  folder.ID,
			UID:       99,
			Subject:   "带信纸背景的邮件",
			FromName:  "刘志利",
			FromEmail: "liuzhili@ieslab.cn",
			Date:      time.Now().UTC(),
		},
		BodyHTML: `<html><body background="/api/attachments/` + attID + `?inline=1"><p>Hello</p></body></html>`,
		Attachments: []db.Attachment{
			{
				ID:          attID,
				MessageID:   msgID,
				Filename:    "bg.png",
				ContentType: "image/png",
				ContentID:   "stationery_bg@ieslab",
				IsInline:    true,
				SizeBytes:   int64(len(tinyPNG)),
				StoragePath: relPath,
			},
		},
	}); err != nil {
		t.Fatalf("upsert message: %v", err)
	}

	// Fetch message detail (authenticated)
	req := httptest.NewRequest(http.MethodGet, "/api/messages/"+msgID, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get message failed: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Message db.MessageDetail `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode msg: %v", err)
	}
	prefix := "/api/attachments/" + attID + "?inline=1&t="
	idx := strings.Index(payload.Message.BodyHTML, prefix)
	if idx < 0 {
		t.Fatalf("expected signed inline attachment URL in BodyHTML, got %q", payload.Message.BodyHTML)
	}
	rest := payload.Message.BodyHTML[idx:]
	signedURL := rest[:strings.IndexByte(rest, '"')]

	// Fetch signed inline attachment WITHOUT cookies (sandboxed srcdoc iframe!)
	attReq := httptest.NewRequest(http.MethodGet, signedURL, nil)
	attRec := httptest.NewRecorder()
	h.ServeHTTP(attRec, attReq)
	if attRec.Code != http.StatusOK || !bytes.Equal(attRec.Body.Bytes(), tinyPNG) {
		t.Fatalf("expected 200 and matching inline image bytes without cookies, got %d", attRec.Code)
	}

	// Unsigned request without cookies must be rejected with 401
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/attachments/"+attID+"?inline=1", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned attachment without cookie, got %d", unauthRec.Code)
	}
}

func TestSystemStatsAggregatesAcrossAccounts(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	a1 := seedTestAccount(t, srv, "gmail", "one@gmail.com")
	a2 := seedTestAccount(t, srv, "qq", "two@qq.com")

	f1, err := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: a1.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	if err != nil {
		t.Fatalf("f1: %v", err)
	}
	f2, err := srv.Store.UpsertFolder(&db.Folder{
		ID: uuid.NewString(), AccountID: a2.ID, RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox", SortOrder: 10,
	})
	if err != nil {
		t.Fatalf("f2: %v", err)
	}

	if err := srv.Store.UpsertMessage(&db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID: uuid.NewString(), AccountID: a1.ID, FolderID: f1.ID, UID: 1,
			Subject: "Msg 1", FromEmail: "x@example.com", Date: time.Now().UTC(), IsSeen: false,
		},
		BodyText: "hello one",
	}); err != nil {
		t.Fatalf("m1: %v", err)
	}
	if err := srv.Store.UpsertMessage(&db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID: uuid.NewString(), AccountID: a2.ID, FolderID: f2.ID, UID: 1,
			Subject: "Msg 2", FromEmail: "y@example.com", Date: time.Now().UTC(), IsSeen: true,
		},
		BodyText: "hello two",
	}); err != nil {
		t.Fatalf("m2: %v", err)
	}
	_ = srv.Store.RefreshFolderCounts(a1.ID, f1.ID)
	_ = srv.Store.RefreshFolderCounts(a2.ID, f2.ID)
	_, _ = srv.Store.UpsertManualContact(&db.Contact{Name: "测试人", Email: "contact@example.com"})
	_ = srv.Store.AddRemoteImageWhitelist([]string{"github.com"}, db.WhitelistKindSender)

	req := httptest.NewRequest(http.MethodGet, "/api/system/stats", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("system stats failed: %d %s", rec.Code, rec.Body.String())
	}

	var stats db.SystemStats
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.AccountCount != 2 || len(stats.Accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %+v", stats)
	}
	if stats.TotalMessages != 2 || stats.UnreadMessages != 1 {
		t.Fatalf("expected 2 messages (1 unread), got total=%d unread=%d", stats.TotalMessages, stats.UnreadMessages)
	}
	if stats.ContactsCount != 1 || stats.WhitelistRulesCount != 1 {
		t.Fatalf("expected 1 contact & 1 whitelist rule, got contacts=%d whitelist=%d", stats.ContactsCount, stats.WhitelistRulesCount)
	}
	if stats.TotalBytes <= 0 || stats.MasterDBBytes <= 0 || stats.MailDBBytes <= 0 {
		t.Fatalf("expected positive storage bytes, got %+v", stats)
	}
}

func TestAccountPasswordRevealRequiresAuth(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	enc, err := srv.Vault.Encrypt("my-16digit-auth-code")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	acc := &db.Account{
		ID: uuid.NewString(), Provider: "qq", DisplayName: "QQ", Email: "12345@qq.com",
		Color: "#12B7F5", AuthMethod: "password", IMAPHost: "imap.qq.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qq.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "12345@qq.com",
		PasswordEnc: enc, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	// Unauthenticated must be rejected with 401
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/accounts/"+acc.ID+"/password", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session cookie, got %d", unauthRec.Code)
	}

	// Authenticated returns decrypted password with no-store header
	req := httptest.NewRequest(http.MethodPost, "/api/accounts/"+acc.ID+"/password", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	var payload struct {
		Password string `json:"password"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	if payload.Password != "my-16digit-auth-code" {
		t.Fatalf("unexpected decrypted password: %q", payload.Password)
	}
}
