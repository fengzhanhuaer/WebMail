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
		!strings.Contains(authScope, "https://graph.microsoft.com/Contacts.Read") {
		t.Fatalf("expected multi-resource scope in authorize URL, got %q", authScope)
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
