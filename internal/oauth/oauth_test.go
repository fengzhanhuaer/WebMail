package oauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/oauth2"

	"webmail/internal/config"
	"webmail/internal/crypto"
	"webmail/internal/db"
)

func TestOutlookOAuthUsesSingleRequestAuthStyleInParamsAndSingleResourceScope(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	vault := crypto.NewVault("test-master-secret")
	cfg := &config.Config{
		DataDir:               dir,
		MicrosoftClientID:     "test-ms-client-id",
		MicrosoftClientSecret: "test-ms-secret",
		MicrosoftTenantID:     "common",
	}
	mgr := NewManager(cfg, store, vault)

	// 1. Verify AuthStyleInParams is explicitly set on both providers (prevents AuthStyleAutoDetect double-submission of one-time codes)
	for _, prov := range []string{"outlook", "gmail"} {
		if prov == "gmail" {
			cfg.GoogleClientID = "g-cid"
			cfg.GoogleClientSecret = "g-sec"
		}
		oc, err := mgr.oauth2Config(prov, "https://mail.example.com")
		if err != nil {
			t.Fatalf("oauth2Config(%s): %v", prov, err)
		}
		if oc.Endpoint.AuthStyle != oauth2.AuthStyleInParams {
			t.Fatalf("expected AuthStyleInParams for %s, got %v", prov, oc.Endpoint.AuthStyle)
		}
	}

	// 2. Verify StartAuth includes multi-resource consent (Outlook mail + Graph Contacts.Read)
	authURLStr, err := mgr.StartAuth("outlook", "", "https://mail.example.com")
	if err != nil {
		t.Fatalf("StartAuth: %v", err)
	}
	parsedAuth, err := url.Parse(authURLStr)
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	authScope := parsedAuth.Query().Get("scope")
	if !strings.Contains(authScope, "https://outlook.office.com/IMAP.AccessAsUser.All") ||
		!strings.Contains(authScope, "https://graph.microsoft.com/Contacts.Read") ||
		!strings.Contains(authScope, "https://graph.microsoft.com/Mail.ReadWrite") ||
		!strings.Contains(authScope, "https://graph.microsoft.com/Mail.Send") {
		t.Fatalf("expected multi-resource scope (IMAP + Graph Contacts/Mail) in authorize URL, got %q", authScope)
	}
	state := parsedAuth.Query().Get("state")
	if state == "" {
		t.Fatalf("missing state")
	}

	// 3. Mock Microsoft /token endpoint and verify exactly 1 POST with client_id in form body and single-resource scope
	var hits atomic.Int32
	fakeIDPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"user@live.com","name":"Test User"}`))
	fakeJWT := "eyJhbGciOiJub25lIn0." + fakeIDPayload + ".sig"

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n > 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"AADSTS70000: The code has expired."}`))
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("expected no Basic Authorization header with AuthStyleInParams, got %q", r.Header.Get("Authorization"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.Form.Get("client_id") != "test-ms-client-id" {
			t.Errorf("expected client_id in POST body, got %q", r.Form.Get("client_id"))
		}
		tokScope := r.Form.Get("scope")
		if !strings.Contains(tokScope, "https://outlook.office.com/IMAP.AccessAsUser.All") {
			t.Errorf("expected outlook IMAP scope on /token exchange, got %q", tokScope)
		}
		if strings.Contains(tokScope, "graph.microsoft.com") {
			t.Errorf("must NOT mix graph.microsoft.com into /token exchange scope, got %q", tokScope)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "Bearer",
			"access_token":  "ms-access-token",
			"refresh_token": "ms-refresh-token",
			"expires_in":    3600,
			"id_token":      fakeJWT,
		})
	}))
	defer tokenSrv.Close()

	// Route oauth2.Exchange to our test token server via custom HTTP transport
	client := tokenSrv.Client()
	origTransport := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "login.microsoftonline.com") {
			u, _ := url.Parse(tokenSrv.URL)
			req2 := req.Clone(req.Context())
			req2.URL.Scheme = u.Scheme
			req2.URL.Host = u.Host
			return origTransport.RoundTrip(req2)
		}
		return origTransport.RoundTrip(req)
	})
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)

	res, err := mgr.HandleCallback(ctx, "outlook", state, "one-time-code-123")
	if err != nil {
		t.Fatalf("HandleCallback failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 /token request, got %d", hits.Load())
	}
	if res.Email != "user@live.com" || res.Token.RefreshToken != "ms-refresh-token" {
		t.Fatalf("unexpected callback result: %+v", res)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestOutlookEnsureAccessTokenRefreshesWithSingleResourceScope(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(dir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	vault := crypto.NewVault("test-master-secret")
	cfg := &config.Config{
		DataDir:               dir,
		MicrosoftClientID:     "test-ms-client-id",
		MicrosoftClientSecret: "test-ms-secret",
		MicrosoftTenantID:     "common",
	}
	mgr := NewManager(cfg, store, vault)

	oldAccEnc, _ := vault.Encrypt("old-access-token")
	oldRefEnc, _ := vault.Encrypt("old-refresh-token")
	acc := &db.Account{
		ID:              "acc-outlook-refresh",
		Provider:        "outlook",
		DisplayName:     "Jensen",
		Email:           "jensen@outlook.com",
		Username:        "jensen@outlook.com",
		AuthMethod:      "oauth2",
		IMAPHost:        "outlook.office365.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.office365.com",
		SMTPPort:        587,
		SMTPSecurity:    "starttls",
		AccessTokenEnc:  oldAccEnc,
		RefreshTokenEnc: oldRefEnc,
		SyncEnabled:     true,
	}
	if err := store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	var calls atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Errorf("expected no Basic Authorization header, got %q", r.Header.Get("Authorization"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.Form.Get("grant_type") != "refresh_token" {
			t.Errorf("expected grant_type=refresh_token, got %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("client_id") != "test-ms-client-id" {
			t.Errorf("expected client_id in form body, got %q", r.Form.Get("client_id"))
		}
		scope := r.Form.Get("scope")
		if !strings.Contains(scope, "https://outlook.office.com/IMAP.AccessAsUser.All") ||
			!strings.Contains(scope, "https://outlook.office.com/SMTP.Send") {
			t.Errorf("expected outlook mail scope on refresh, got %q", scope)
		}
		if strings.Contains(scope, "graph.microsoft.com") {
			t.Errorf("must NOT include graph.microsoft.com in outlook mail refresh scope, got %q", scope)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "Bearer",
			"access_token":  "fresh-outlook-access-token",
			"refresh_token": "rotated-refresh-token",
			"expires_in":    3600,
		})
	}))
	defer tokenSrv.Close()

	client := tokenSrv.Client()
	origTransport := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "login.microsoftonline.com") {
			u, _ := url.Parse(tokenSrv.URL)
			req2 := req.Clone(req.Context())
			req2.URL.Scheme = u.Scheme
			req2.URL.Host = u.Host
			return origTransport.RoundTrip(req2)
		}
		return origTransport.RoundTrip(req)
	})
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)

	// Expired/nil TokenExpiry triggers single-resource refresh
	tok, err := mgr.EnsureAccessToken(ctx, acc)
	if err != nil {
		t.Fatalf("EnsureAccessToken failed: %v", err)
	}
	if tok != "fresh-outlook-access-token" {
		t.Fatalf("expected fresh-outlook-access-token, got %q", tok)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 refresh call, got %d", calls.Load())
	}

	// Cached token should be reused without calling Microsoft again
	tok2, err := mgr.EnsureAccessToken(ctx, acc)
	if err != nil || tok2 != "fresh-outlook-access-token" || calls.Load() != 1 {
		t.Fatalf("expected cached token reuse, got tok=%q err=%v calls=%d", tok2, err, calls.Load())
	}

	// ForceRefreshAccessToken bypasses cache and hits Microsoft again with rotated refresh token
	tok3, err := mgr.ForceRefreshAccessToken(ctx, acc)
	if err != nil || tok3 != "fresh-outlook-access-token" || calls.Load() != 2 {
		t.Fatalf("expected forced refresh, got tok=%q err=%v calls=%d", tok3, err, calls.Load())
	}

	// Re-auth StartAuth for an existing account should include login_hint=acc.Email
	reauthURLStr, err := mgr.StartAuth("outlook", acc.ID, "https://mail.example.com")
	if err != nil {
		t.Fatalf("StartAuth(reauth): %v", err)
	}
	parsedReauth, err := url.Parse(reauthURLStr)
	if err != nil {
		t.Fatalf("parse reauth URL: %v", err)
	}
	if got := parsedReauth.Query().Get("login_hint"); got != "jensen@outlook.com" {
		t.Fatalf("expected login_hint=jensen@outlook.com on re-auth, got %q", got)
	}
}
