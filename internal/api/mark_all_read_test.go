package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"webmail/internal/db"
)

func TestMarkAllReadEndpointByFolderAccountAndUnifiedView(t *testing.T) {
	srv := newTestServerWithShardLimit(t, 2*1024*1024*1024)
	store := srv.Store

	acc1 := &db.Account{
		ID: "acc-1", Provider: "custom", DisplayName: "A1", Email: "a1@example.com",
		Username: "a1@example.com", AuthMethod: "password", IMAPHost: "imap.example.com", IMAPPort: 993,
		IMAPSecurity: "tls", SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPSecurity: "tls",
	}
	acc2 := &db.Account{
		ID: "acc-2", Provider: "custom", DisplayName: "A2", Email: "a2@example.com",
		Username: "a2@example.com", AuthMethod: "password", IMAPHost: "imap.example.com", IMAPPort: 993,
		IMAPSecurity: "tls", SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPSecurity: "tls",
	}
	for _, a := range []*db.Account{acc1, acc2} {
		if err := store.CreateAccount(a); err != nil {
			t.Fatalf("create account: %v", err)
		}
	}

	f1Inbox, _ := store.UpsertFolder(&db.Folder{ID: "f1-inbox", AccountID: "acc-1", RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox"})
	f1Junk, _ := store.UpsertFolder(&db.Folder{ID: "f1-junk", AccountID: "acc-1", RemoteName: "Junk", DisplayName: "垃圾邮件", Role: "junk"})
	f2Inbox, _ := store.UpsertFolder(&db.Folder{ID: "f2-inbox", AccountID: "acc-2", RemoteName: "INBOX", DisplayName: "收件箱", Role: "inbox"})

	seedMsg := func(id, accID, folderID string, uid uint32, seen bool) {
		if err := store.UpsertMessage(&db.MessageDetail{
			MessageSummary: db.MessageSummary{
				ID: id, AccountID: accID, FolderID: folderID, UID: uid,
				Subject: "Subj " + id, FromEmail: "sender@example.com", Date: time.Now(), IsSeen: seen,
			},
		}); err != nil {
			t.Fatalf("upsert msg %s: %v", id, err)
		}
	}
	seedMsg("m1", "acc-1", f1Inbox.ID, 1, false)
	seedMsg("m2", "acc-1", f1Inbox.ID, 2, false)
	seedMsg("m3", "acc-1", f1Junk.ID, 3, false)
	seedMsg("m4", "acc-2", f2Inbox.ID, 4, false)
	_ = store.RefreshFolderCounts("acc-1", f1Inbox.ID)
	_ = store.RefreshFolderCounts("acc-1", f1Junk.ID)
	_ = store.RefreshFolderCounts("acc-2", f2Inbox.ID)

	handler := srv.Handler()
	tok, err := srv.Vault.SignSession(time.Hour)
	if err != nil {
		t.Fatalf("sign session: %v", err)
	}
	cookie := &http.Cookie{Name: sessionCookieName, Value: tok}

	postMark := func(payload map[string]string) int {
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/messages/mark-all-read", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("mark-all-read %v returned %d: %s", payload, rr.Code, rr.Body.String())
		}
		var out struct {
			OK      bool `json:"ok"`
			Updated int  `json:"updated"`
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.Updated
	}

	// 1. Mark only f1-inbox read -> 2 messages updated, f1-junk & f2-inbox untouched
	if n := postMark(map[string]string{"folderId": f1Inbox.ID}); n != 2 {
		t.Fatalf("expected 2 updated in f1-inbox, got %d", n)
	}
	f1i, _ := store.GetFolderInAccount("acc-1", f1Inbox.ID)
	f1j, _ := store.GetFolderInAccount("acc-1", f1Junk.ID)
	if f1i.UnreadCount != 0 || f1j.UnreadCount != 1 {
		t.Fatalf("unexpected unread counts after folder mark: inbox=%d junk=%d", f1i.UnreadCount, f1j.UnreadCount)
	}

	// 2. Mark unified:inbox read -> marks remaining m4 in acc-2 inbox (1 message)
	if n := postMark(map[string]string{"view": "unified:inbox"}); n != 1 {
		t.Fatalf("expected 1 updated in unified:inbox, got %d", n)
	}

	// 3. Mark acc-1 read -> marks remaining m3 in f1-junk (1 message)
	if n := postMark(map[string]string{"accountId": "acc-1"}); n != 1 {
		t.Fatalf("expected 1 updated in acc-1, got %d", n)
	}
	f1j, _ = store.GetFolderInAccount("acc-1", f1Junk.ID)
	if f1j.UnreadCount != 0 {
		t.Fatalf("expected 0 unread in f1-junk, got %d", f1j.UnreadCount)
	}
}
