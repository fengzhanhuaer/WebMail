package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"webmail/internal/crypto"
	"webmail/internal/db"
)

func TestGraphMailSyncFlagsMoveDeleteAndSend(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	acc := &db.Account{
		ID:           "acc-graph-1",
		Provider:     "outlook",
		DisplayName:  "Avia Turnard",
		Email:        "dortema3423@outlook.com",
		Username:     "dortema3423@outlook.com",
		AuthMethod:   "oauth2",
		IMAPHost:     "outlook.office365.com",
		IMAPPort:     993,
		IMAPSecurity: "tls",
		SMTPHost:     "smtp.office365.com",
		SMTPPort:     587,
		SMTPSecurity: "starttls",
		SyncEnabled:  true,
	}
	if err := store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	rawEML := "From: Microsoft <no-reply@microsoft.com>\r\n" +
		"To: Avia Turnard <dortema3423@outlook.com>\r\n" +
		"Subject: Welcome to Outlook Graph\r\n" +
		"Date: Thu, 31 Dec 2026 12:00:00 +0000\r\n" +
		"Message-ID: <graph-msg-1@microsoft.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n\r\n" +
		"Hello via Microsoft Graph Mail API!"

	var (
		mimeFetches atomic.Int32
		patchHits   atomic.Int32
		moveHits    atomic.Int32
		deleteHits  atomic.Int32
		sendHits    atomic.Int32
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-graph-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == "/v1.0/me/mailFolders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "fld-inbox", "displayName": "Inbox", "totalItemCount": 1, "unreadItemCount": 1, "isHidden": false},
					{"id": "fld-trash", "displayName": "Deleted Items", "totalItemCount": 0, "unreadItemCount": 0, "isHidden": false},
					{"id": "fld-hidden", "displayName": "Sync Issues", "totalItemCount": 5, "unreadItemCount": 0, "isHidden": true},
				},
			})
		case r.Method == http.MethodGet && path == "/v1.0/me/mailFolders/inbox":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fld-inbox", "displayName": "Inbox", "totalItemCount": 1})
		case r.Method == http.MethodGet && path == "/v1.0/me/mailFolders/deleteditems":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fld-trash", "displayName": "Deleted Items", "totalItemCount": 0})
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/v1.0/me/mailFolders/") && !strings.HasSuffix(path, "/messages"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && path == "/v1.0/me/mailFolders/fld-inbox/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{
						"id":               "AAMkAGMsg1",
						"isRead":           false,
						"isDraft":          false,
						"receivedDateTime": "2026-12-31T12:00:00Z",
						"flag":             map[string]string{"flagStatus": "flagged"},
					},
				},
			})
		case r.Method == http.MethodGet && path == "/v1.0/me/messages/AAMkAGMsg1/$value":
			mimeFetches.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(rawEML))
		case r.Method == http.MethodPatch && path == "/v1.0/me/messages/AAMkAGMsg1":
			patchHits.Add(1)
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["isRead"] != true {
				t.Errorf("expected isRead=true, got %+v", payload)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && path == "/v1.0/me/messages/AAMkAGMsg1/move":
			moveHits.Add(1)
			var payload map[string]string
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload["destinationId"] != "fld-trash" {
				t.Errorf("expected destinationId=fld-trash, got %+v", payload)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"AAMkAGMsg1-moved"}`))
		case r.Method == http.MethodDelete && path == "/v1.0/me/messages/AAMkAGMsg1":
			deleteHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && path == "/v1.0/me/sendMail":
			sendHits.Add(1)
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain") {
				t.Errorf("expected Content-Type text/plain for MIME sendMail, got %q", r.Header.Get("Content-Type"))
			}
			body, _ := io.ReadAll(r.Body)
			decoded, err := base64.StdEncoding.DecodeString(string(body))
			if err != nil {
				t.Errorf("sendMail body is not valid base64: %v", err)
			}
			if !strings.Contains(string(decoded), "Subject: =?utf-8?") && !strings.Contains(string(decoded), "Graph Send Test") {
				t.Errorf("unexpected decoded MIME: %s", string(decoded))
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected Graph request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := &ClientService{
		Store:                 store,
		Vault:                 crypto.NewVault("test-secret"),
		ContactsHTTPClient:    srv.Client(),
		MicrosoftGraphBaseURL: srv.URL,
		GraphTokenOverride:    "test-graph-token",
	}

	ctx := context.Background()

	// 1. TestGraphMailConnection
	if err := svc.TestGraphMailConnection(ctx, acc); err != nil {
		t.Fatalf("TestGraphMailConnection: %v", err)
	}

	// 2. First SyncAccountViaGraph downloads folders (skipping hidden) and raw MIME message
	n, err := svc.SyncAccountViaGraph(ctx, acc, nil)
	if err != nil {
		t.Fatalf("SyncAccountViaGraph #1: %v", err)
	}
	if n != 1 || mimeFetches.Load() != 1 {
		t.Fatalf("expected 1 message fetched, got n=%d mimeFetches=%d", n, mimeFetches.Load())
	}
	if !store.AccountUsesGraphMail(acc.ID) {
		t.Fatalf("expected AccountUsesGraphMail=true after Graph sync")
	}

	folders, err := store.ListFolders(acc.ID)
	if err != nil || len(folders) != 2 {
		t.Fatalf("expected 2 visible folders (hidden skipped), got %d err=%v", len(folders), err)
	}
	inbox, err := store.GetFolderByRole(acc.ID, "inbox")
	if err != nil || inbox == nil || inbox.RemoteName != "graph:fld-inbox" {
		t.Fatalf("unexpected inbox folder: %+v err=%v", inbox, err)
	}
	trash, err := store.GetFolderByRole(acc.ID, "trash")
	if err != nil || trash == nil || trash.RemoteName != "graph:fld-trash" {
		t.Fatalf("unexpected trash folder: %+v err=%v", trash, err)
	}

	// 3. Second SyncAccount (routed directly via Graph since AccountUsesGraphMail=true) should NOT re-fetch MIME
	n2, err := svc.SyncAccount(ctx, acc, nil)
	if err != nil {
		t.Fatalf("SyncAccount #2: %v", err)
	}
	if n2 != 0 || mimeFetches.Load() != 1 {
		t.Fatalf("expected 0 new messages on incremental sync, got n2=%d mimeFetches=%d", n2, mimeFetches.Load())
	}

	msgs, total, err := store.ListMessages(db.MessageQuery{AccountID: acc.ID, FolderID: inbox.ID, Limit: 10})
	if err != nil || total != 1 || len(msgs) != 1 {
		t.Fatalf("expected 1 stored message, got total=%d len=%d err=%v", total, len(msgs), err)
	}
	if msgs[0].Subject != "Welcome to Outlook Graph" || msgs[0].IsSeen || !msgs[0].IsFlagged {
		t.Fatalf("unexpected stored message fields: %+v", msgs[0])
	}

	// 4. SetRemoteFlags routes to Graph PATCH
	seen := true
	if err := svc.SetRemoteFlags(ctx, acc, inbox, msgs[0].UID, &seen, nil); err != nil {
		t.Fatalf("SetRemoteFlags: %v", err)
	}
	if patchHits.Load() != 1 {
		t.Fatalf("expected 1 Graph PATCH hit, got %d", patchHits.Load())
	}

	// 5. MoveRemoteMessage routes to Graph POST /move
	if err := svc.MoveRemoteMessage(ctx, acc, inbox, trash, msgs[0].UID); err != nil {
		t.Fatalf("MoveRemoteMessage: %v", err)
	}
	if moveHits.Load() != 1 {
		t.Fatalf("expected 1 Graph move hit, got %d", moveHits.Load())
	}

	// Re-insert mapping to test DeleteRemoteMessage -> Graph DELETE
	_ = store.UpsertGraphMessageMapping(acc.ID, inbox.ID, msgs[0].UID, "AAMkAGMsg1")
	if err := svc.DeleteRemoteMessage(ctx, acc, inbox, msgs[0].UID); err != nil {
		t.Fatalf("DeleteRemoteMessage: %v", err)
	}
	if deleteHits.Load() != 1 {
		t.Fatalf("expected 1 Graph DELETE hit, got %d", deleteHits.Load())
	}

	// 6. SendMail routes directly to Graph /v1.0/me/sendMail with base64 MIME
	err = svc.SendMail(ctx, acc, ComposeRequest{
		AccountID: acc.ID,
		To:        []string{"friend@example.com"},
		Subject:   "Graph Send Test",
		BodyText:  "Sent through Microsoft Graph API",
	})
	if err != nil {
		t.Fatalf("SendMail via Graph: %v", err)
	}
	if sendHits.Load() != 1 {
		t.Fatalf("expected 1 Graph sendMail hit, got %d", sendHits.Load())
	}
}

func TestGraphMailSeamlessUpgradeFromExistingIMAPFolderWithoutDuplicates(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	acc := &db.Account{
		ID:           "acc-migrate-1",
		Provider:     "outlook",
		DisplayName:  "Avia Turnard",
		Email:        "dortema3423@outlook.com",
		Username:     "dortema3423@outlook.com",
		AuthMethod:   "oauth2",
		IMAPHost:     "outlook.office365.com",
		IMAPPort:     993,
		IMAPSecurity: "tls",
		SMTPHost:     "smtp.office365.com",
		SMTPPort:     587,
		SMTPSecurity: "starttls",
		SyncEnabled:  true,
	}
	if err := store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	// Pre-seed an existing IMAP INBOX folder with 1 already-synced email
	imapInbox, err := store.UpsertFolder(&db.Folder{
		ID:          "folder-imap-inbox",
		AccountID:   acc.ID,
		RemoteName:  "INBOX",
		DisplayName: "收件箱",
		Role:        "inbox",
		SortOrder:   10,
	})
	if err != nil {
		t.Fatalf("upsert imap inbox: %v", err)
	}
	if err := store.UpsertMessage(&db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID: "msg-existing-1", AccountID: acc.ID, FolderID: imapInbox.ID, UID: 42,
			Subject: "Old IMAP Mail", FromEmail: "old@example.com", IsSeen: true,
		},
		// go-message/mail's h.MessageID() strips angle brackets, whereas Graph includes "<...>"
		MessageIDHeader: "old-imap-msg@example.com",
	}); err != nil {
		t.Fatalf("upsert existing imap msg: %v", err)
	}

	newRawEML := "From: News <news@example.com>\r\n" +
		"To: Avia <dortema3423@outlook.com>\r\n" +
		"Subject: Brand New Graph Mail\r\n" +
		"Date: Thu, 31 Dec 2026 13:00:00 +0000\r\n" +
		"Message-ID: <new-graph-msg@example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n\r\n" +
		"Arrived after migrating to Graph!"

	var fetchedOldMIME, fetchedNewMIME atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "graph-inbox-id", "displayName": "Inbox", "totalItemCount": 2, "unreadItemCount": 1},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/inbox":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "graph-inbox-id"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1.0/me/mailFolders/") && !strings.HasSuffix(r.URL.Path, "/messages"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/graph-inbox-id/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{"id": "GMsgNew", "internetMessageId": "<new-graph-msg@example.com>", "isRead": false},
					{"id": "GMsgOld", "internetMessageId": "<OLD-IMAP-MSG@example.com>", "isRead": true},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/GMsgOld/$value":
			fetchedOldMIME.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/GMsgNew/$value":
			fetchedNewMIME.Add(1)
			_, _ = w.Write([]byte(newRawEML))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := &ClientService{
		Store:                 store,
		Vault:                 crypto.NewVault("test-secret"),
		ContactsHTTPClient:    srv.Client(),
		MicrosoftGraphBaseURL: srv.URL,
		GraphTokenOverride:    "test-graph-token",
	}

	n, err := svc.SyncAccountViaGraph(context.Background(), acc, nil)
	if err != nil {
		t.Fatalf("SyncAccountViaGraph upgrade: %v", err)
	}
	if n != 1 || fetchedOldMIME.Load() != 0 || fetchedNewMIME.Load() != 1 {
		t.Fatalf("expected only 1 new message fetched and 0 old re-fetched; got n=%d old=%d new=%d",
			n, fetchedOldMIME.Load(), fetchedNewMIME.Load())
	}

	// Verify ZERO duplicate folders: still exactly 1 folder, same ID, upgraded remote_name
	folders, err := store.ListFolders(acc.ID)
	if err != nil || len(folders) != 1 || folders[0].ID != imapInbox.ID || folders[0].RemoteName != "graph:graph-inbox-id" {
		t.Fatalf("expected 1 upgraded folder with id=%s, got %+v err=%v", imapInbox.ID, folders, err)
	}

	// Verify ZERO duplicate messages: total = 2 (1 existing IMAP + 1 new Graph)
	msgs, total, err := store.ListMessages(db.MessageQuery{AccountID: acc.ID, FolderID: imapInbox.ID, Limit: 10})
	if err != nil || total != 2 || len(msgs) != 2 {
		t.Fatalf("expected 2 total messages, got total=%d len=%d err=%v", total, len(msgs), err)
	}

	// Verify old IMAP UID 42 is now mapped to GMsgOld for remote Graph operations
	gid, err := store.GetGraphMessageID(acc.ID, imapInbox.ID, 42)
	if err != nil || gid != "GMsgOld" {
		t.Fatalf("expected UID 42 mapped to GMsgOld, got %q err=%v", gid, err)
	}
}
