package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"webmail/internal/db"
	"webmail/internal/mail"
	"webmail/internal/provider"
)

func TestSyncRemoteContactsGoogleGraphAndCardDAV(t *testing.T) {
	// 1. Mock Google People API
	googleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer google-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"connections": [
				{
					"names": [{"displayName": "张伟"}],
					"emailAddresses": [{"value": "zhangwei@google-partner.com"}],
					"organizations": [{"name": "研发部", "title": "工程师"}],
					"phoneNumbers": [{"value": "13800138000"}]
				}
			]
		}`))
	}))
	defer googleSrv.Close()

	// 2. Mock Microsoft Graph API
	graphSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer graph-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"value": [
				{
					"displayName": "李敏",
					"companyName": "华东客户",
					"jobTitle": "总监",
					"mobilePhone": "13900139000",
					"emailAddresses": [{"name": "Li Min", "address": "limin@outlook-client.com"}]
				}
			]
		}`))
	}))
	defer graphSrv.Close()

	// 3. Mock Standard CardDAV Server (PROPFIND principal -> home-set -> addressbook -> REPORT vCard)
	carddavSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "corp@ieslab.cn" || pass != "corp-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/</D:href>
    <D:propstat>
      <D:prop>
        <D:current-user-principal><D:href>/principals/corp/</D:href></D:current-user-principal>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/principals/corp/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/principals/corp/</D:href>
    <D:propstat>
      <D:prop>
        <C:addressbook-home-set><D:href>/addressbooks/corp/</D:href></C:addressbook-home-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/addressbooks/corp/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/addressbooks/corp/default/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>企业通讯录</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/addressbooks/corp/default/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/addressbooks/corp/default/1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:=E6=9B=B9=E4=BF=8A=E9=9B=B7
EMAIL;TYPE=WORK:caojunlei@ieslab.cn
ORG:积成电子
TITLE:项目经理
CATEGORIES:企业同事
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer carddavSrv.Close()

	srv := newTestServer(t)
	srv.Mail.GooglePeopleBaseURL = googleSrv.URL
	srv.Mail.MicrosoftGraphBaseURL = graphSrv.URL
	srv.Mail.GraphTokenOverride = "graph-test-token"
	srv.Mail.ContactsHTTPClient = googleSrv.Client()

	h := srv.Handler()
	cookies := loginTestCookies(t, h)

	// Seed Gmail OAuth2 account
	gTokEnc, _ := srv.Vault.Encrypt("google-test-token")
	futureExp := time.Now().Add(time.Hour)
	accGmail := &db.Account{
		ID: uuid.NewString(), Provider: "gmail", DisplayName: "My Gmail", Email: "me@gmail.com",
		Color: "#EA4335", AuthMethod: "oauth2", IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "me@gmail.com",
		AccessTokenEnc: gTokEnc, TokenExpiry: &futureExp, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	// Seed Outlook OAuth2 account
	accOutlook := &db.Account{
		ID: uuid.NewString(), Provider: "outlook", DisplayName: "My Outlook", Email: "me@live.com",
		Color: "#0078D4", AuthMethod: "oauth2", IMAPHost: "outlook.office365.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.office365.com", SMTPPort: 587, SMTPSecurity: "starttls", Username: "me@live.com",
		SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	// Seed Custom CardDAV account
	corpPassEnc, _ := srv.Vault.Encrypt("corp-secret")
	accCorp := &db.Account{
		ID: uuid.NewString(), Provider: "custom", DisplayName: "Corp Mail", Email: "corp@ieslab.cn",
		Color: "#6366F1", AuthMethod: "password", IMAPHost: "mail.ieslab.cn", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "mail.ieslab.cn", SMTPPort: 465, SMTPSecurity: "tls", Username: "corp@ieslab.cn",
		PasswordEnc: corpPassEnc, CardDAVURL: carddavSrv.URL + "/", SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}

	for _, a := range []*db.Account{accGmail, accOutlook, accCorp} {
		if err := srv.Store.CreateAccount(a); err != nil {
			t.Fatalf("create account %s: %v", a.Email, err)
		}
	}

	// Trigger POST /api/contacts/sync-remote (all accounts)
	req := httptest.NewRequest(http.MethodPost, "/api/contacts/sync-remote", bytes.NewBufferString(`{}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync-remote failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		OK         bool                            `json:"ok"`
		TotalAdded int                             `json:"totalAdded"`
		Results    []*mail.RemoteContactSyncResult `json:"results"`
		Contacts   []db.Contact                    `json:"contacts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Results) != 3 {
		t.Fatalf("expected 3 account results, got %d", len(resp.Results))
	}
	for _, r := range resp.Results {
		if !r.OK || r.Added != 1 {
			t.Fatalf("expected account %s (%s) to add 1 contact, got %+v", r.AccountEmail, r.Protocol, r)
		}
	}
	if resp.TotalAdded != 3 || len(resp.Contacts) != 3 {
		t.Fatalf("expected 3 synced contacts, got totalAdded=%d len=%d", resp.TotalAdded, len(resp.Contacts))
	}

	byEmail := map[string]db.Contact{}
	for _, c := range resp.Contacts {
		byEmail[c.Email] = c
	}
	if c := byEmail["zhangwei@google-partner.com"]; c.Name != "张伟" || c.Source != "remote" {
		t.Fatalf("unexpected Google contact: %+v", c)
	}
	if c := byEmail["limin@outlook-client.com"]; c.Name != "李敏" || c.GroupName != "华东客户" {
		t.Fatalf("unexpected Outlook contact: %+v", c)
	}
	if c := byEmail["caojunlei@ieslab.cn"]; c.Name != "曹俊雷" || c.GroupName != "企业同事" {
		t.Fatalf("unexpected CardDAV contact: %+v", c)
	}
}

func TestCardDAVWellKnown301PreservesPropfind(t *testing.T) {
	// Simulates NetEase Enterprise Mail (contacts.qiye.163.com) where:
	// - PROPFIND / returns HTTP 405 Method Not Allowed
	// - PROPFIND /.well-known/carddav returns HTTP 301 -> /dav/
	// - /dav/ requires PROPFIND (NOT GET!) + Basic Auth preserved across the 301 redirect.
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "/.well-known/carddav":
			w.Header().Set("Location", "/dav/")
			w.WriteHeader(http.StatusMovedPermanently)
		case "/dav/":
			if r.Method != "PROPFIND" {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			user, pass, ok := r.BasicAuth()
			if !ok || user != "user@ieslab.cn" || pass != "auth123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/dav/book/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>企业通讯录</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case "/dav/book/":
			if r.Method != "REPORT" {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/dav/book/1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN:赵强
EMAIL:zhaoqiang@ieslab.cn
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer davSrv.Close()

	srv := newTestServer(t)
	srv.Mail.ContactsHTTPClient = davSrv.Client()
	passEnc, _ := srv.Vault.Encrypt("auth123")
	acc := &db.Account{
		ID: uuid.NewString(), Provider: "qiye163", DisplayName: "企业邮", Email: "user@ieslab.cn",
		Color: "#C8161D", AuthMethod: "password", IMAPHost: "imap.qiye.163.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qiye.163.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "user@ieslab.cn",
		PasswordEnc: passEnc, CardDAVURL: davSrv.URL, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	res := srv.Mail.SyncRemoteContacts(t.Context(), acc)
	if !res.OK || res.Added != 1 {
		t.Fatalf("expected 301-redirected PROPFIND CardDAV sync to succeed, got %+v", res)
	}
}

func TestDefaultCardDAVURLPresets(t *testing.T) {
	cases := []struct {
		providerID string
		imapHost   string
		email      string
		want       string
	}{
		{"qiye163", "imap.qiye.163.com", "alice@company.cn", "https://contacts.qiye.163.com/"},
		{"qiye163", "imaphz.qiye.163.com", "alice@company.cn", "https://contactshz.qiye.163.com/"},
		{"163", "imap.qiye.163.com", "alice@company.cn", "https://contacts.qiye.163.com/"},
		{"custom", "imap.exmail.qq.com", "bob@corp.com", "https://dav.exmail.qq.com/carddav/"},
		{"qq", "imap.qq.com", "12345@qq.com", "https://dav.qq.com/"},
		{"custom", "imap.qq.com", "bob@foxmail.com", "https://dav.qq.com/"},
		{"custom", "imap.qiye.aliyun.com", "bob@ali.cn", "https://carddav.mxhichina.com/"},
		{"custom", "imap.feishu.cn", "bob@lark.cn", "https://dav.feishu.cn/carddav/"},
		{"custom", "imap.mail.me.com", "bob@icloud.com", "https://contacts.icloud.com/"},
		{"custom", "imap.fastmail.com", "bob@fastmail.com", "https://carddav.fastmail.com/"},
		{"custom", "imap.zoho.com.cn", "bob@zoho.cn", "https://contacts.zoho.com.cn/carddav/"},
		{"custom", "imap.zoho.com", "bob@zoho.com", "https://contacts.zoho.com/carddav/"},
		{"163", "imap.163.com", "bob@163.com", "https://carddav.163.com/"},
		{"gmail", "imap.gmail.com", "bob@gmail.com", ""},
		{"outlook", "outlook.office365.com", "bob@live.com", ""},
		{"custom", "mail.unknown-corp.example", "bob@unknown-corp.example", ""},
	}
	for _, tc := range cases {
		got := provider.DefaultCardDAVURL(tc.providerID, tc.imapHost, tc.email)
		if got != tc.want {
			t.Errorf("DefaultCardDAVURL(%q, %q, %q) = %q, want %q", tc.providerID, tc.imapHost, tc.email, got, tc.want)
		}
	}
}

func TestCardDAVFallbackPropfindMultigetAndGet(t *testing.T) {
	// Simulates a CardDAV server (like NetEase / Apple) where:
	// - REPORT addressbook-query returns 207 with 0 address-data entries
	// - PROPFIND Depth:1 returns card hrefs
	// - Book 1 succeeds via REPORT addressbook-multiget
	// - Book 2 returns 0 on multiget and succeeds via GET .vcf
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyStr := string(bodyBytes)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")

		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/.well-known/carddav":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/.well-known/carddav</D:href>
    <D:propstat>
      <D:prop>
        <C:addressbook-home-set>
          <D:href>/home/personal/</D:href>
          <D:href>/home/corp/</D:href>
        </C:addressbook-home-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/home/personal/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/personal/contacts/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>个人通讯录</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/home/corp/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/corp/gal/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>企业通讯录</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && strings.Contains(bodyStr, "addressbook-query"):
			// Return empty multistatus to force PROPFIND + multiget/GET fallback
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:"/>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/home/personal/contacts/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/personal/contacts/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/><C:addressbook/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/home/personal/contacts/c1.vcf</D:href>
    <D:propstat><D:prop><D:getetag>"1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/home/personal/contacts/" && strings.Contains(bodyStr, "addressbook-multiget"):
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/personal/contacts/c1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN:王小明
EMAIL:wangxm@ieslab.cn
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/home/corp/gal/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/corp/gal/c2.vcf</D:href>
    <D:propstat><D:prop><D:getetag>"2"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/home/corp/gal/" && strings.Contains(bodyStr, "addressbook-multiget"):
			// Force GET .vcf fallback
			w.WriteHeader(http.StatusNotImplemented)
		case r.Method == "GET" && r.URL.Path == "/home/corp/gal/c2.vcf":
			w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:李华\r\nEMAIL:lihua@ieslab.cn\r\nEND:VCARD\r\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer davSrv.Close()

	srv := newTestServer(t)
	srv.Mail.ContactsHTTPClient = davSrv.Client()
	passEnc, _ := srv.Vault.Encrypt("secret")
	acc := &db.Account{
		ID: uuid.NewString(), Provider: "qiye163", DisplayName: "企业邮", Email: "user@ieslab.cn",
		Color: "#C8161D", AuthMethod: "password", IMAPHost: "imap.qiye.163.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qiye.163.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "user@ieslab.cn",
		PasswordEnc: passEnc, CardDAVURL: davSrv.URL, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	res := srv.Mail.SyncRemoteContacts(t.Context(), acc)
	if !res.OK || res.Added != 2 {
		t.Fatalf("expected PROPFIND + multiget + GET fallback to add 2 contacts, got %+v", res)
	}
}

func TestCardDAVStrictPropfindAndSyncCollection(t *testing.T) {
	// Simulates NetEase Enterprise Mail CardDAV:
	// - REPORT addressbook-query -> 501 Not Implemented
	// - PROPFIND requesting <C:address-data/> -> 500 Internal Server Error (RFC 6352 violation guard)
	// - Book 1 succeeds via minimal PROPFIND (no address-data) -> addressbook-multiget
	// - Book 2 returns 500 on PROPFIND and succeeds via RFC 6578 REPORT sync-collection (Depth: 0) -> multi-vCard GET
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyStr := string(bodyBytes)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")

		if r.Method == "PROPFIND" && strings.Contains(bodyStr, "address-data") {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("address-data not allowed in PROPFIND"))
			return
		}

		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/.well-known/carddav":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/.well-known/carddav</D:href>
    <D:propstat>
      <D:prop>
        <C:addressbook-home-set><D:href>/carddav/user/</D:href></C:addressbook-home-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/carddav/user/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/carddav/user/contacts/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>Contacts</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
  <D:response>
    <D:href>/carddav/user/org/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>Org</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && strings.Contains(bodyStr, "addressbook-query"):
			w.WriteHeader(http.StatusNotImplemented)
		case r.Method == "PROPFIND" && r.URL.Path == "/carddav/user/contacts/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/carddav/user/contacts/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/carddav/user/contacts/u1.vcf</D:href>
    <D:propstat><D:prop><D:getetag>"e1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/carddav/user/contacts/" && strings.Contains(bodyStr, "addressbook-multiget"):
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/carddav/user/contacts/u1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN:陈一
EMAIL:chenyi@ieslab.cn
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/carddav/user/org/":
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == "REPORT" && r.URL.Path == "/carddav/user/org/" && strings.Contains(bodyStr, "sync-collection"):
			if r.Header.Get("Depth") != "0" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:">
  <D:response>
    <D:href>/carddav/user/org/batch.vcf</D:href>
    <D:propstat><D:prop><D:getetag>"e2"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/carddav/user/org/" && strings.Contains(bodyStr, "addressbook-multiget"):
			w.WriteHeader(http.StatusNotImplemented)
		case r.Method == "GET" && r.URL.Path == "/carddav/user/org/batch.vcf":
			w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:周二\r\nEMAIL:zhouer@ieslab.cn\r\nEND:VCARD\r\nBEGIN:VCARD\r\nVERSION:3.0\r\nFN:吴三\r\nEMAIL:wusan@ieslab.cn\r\nEND:VCARD\r\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer davSrv.Close()

	srv := newTestServer(t)
	srv.Mail.ContactsHTTPClient = davSrv.Client()
	passEnc, _ := srv.Vault.Encrypt("secret")
	acc := &db.Account{
		ID: uuid.NewString(), Provider: "qiye163", DisplayName: "企业邮", Email: "user@ieslab.cn",
		Color: "#C8161D", AuthMethod: "password", IMAPHost: "imap.qiye.163.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qiye.163.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "user@ieslab.cn",
		PasswordEnc: passEnc, CardDAVURL: davSrv.URL, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	res := srv.Mail.SyncRemoteContacts(t.Context(), acc)
	if !res.OK || res.Added != 3 {
		t.Fatalf("expected strict PROPFIND + sync-collection + multi-vCard GET to add 3 contacts, got %+v", res)
	}
}

func TestCardDAVDirectoryGatewayAndNestedDepartments(t *testing.T) {
	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyStr := string(bodyBytes)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")

		switch {
		case r.Method == "PROPFIND" && r.URL.Path == "/.well-known/carddav":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/.well-known/carddav</D:href>
    <D:propstat>
      <D:prop>
        <D:current-user-principal><D:href>/principals/u1/</D:href></D:current-user-principal>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/principals/u1/" && strings.Contains(bodyStr, "directory-gateway"):
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/principals/u1/</D:href>
    <D:propstat>
      <D:prop>
        <C:directory-gateway><D:href>/corp/</D:href></C:directory-gateway>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/principals/u1/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/principals/u1/</D:href>
    <D:propstat>
      <D:prop>
        <C:addressbook-home-set><D:href>/home/u1/</D:href></C:addressbook-home-set>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/home/u1/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/u1/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/home/u1/contacts/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>个人通讯录</D:displayname>
        <D:resourcetype><D:collection/><C:addressbook/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/corp/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/corp/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/corp/finance/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>财务部</D:displayname>
        <D:resourcetype><D:collection/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "PROPFIND" && r.URL.Path == "/corp/finance/":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/corp/finance/</D:href>
    <D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>
  </D:response>
  <D:response>
    <D:href>/corp/finance/team/</D:href>
    <D:propstat>
      <D:prop>
        <D:displayname>核算组</D:displayname>
        <D:resourcetype><D:collection/><C:directory/></D:resourcetype>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/home/u1/contacts/" && strings.Contains(bodyStr, "addressbook-query"):
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/home/u1/contacts/p1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN:个人好友
EMAIL:friend@ieslab.cn
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		case r.Method == "REPORT" && r.URL.Path == "/corp/finance/team/" && strings.Contains(bodyStr, `prop-filter name="EMAIL"`):
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:response>
    <D:href>/corp/finance/team/c1.vcf</D:href>
    <D:propstat>
      <D:prop>
        <C:address-data>BEGIN:VCARD
VERSION:3.0
FN:财务同事
EMAIL:finance@ieslab.cn
END:VCARD</C:address-data>
      </D:prop>
      <D:status>HTTP/1.1 200 OK</D:status>
    </D:propstat>
  </D:response>
</D:multistatus>`))
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	defer davSrv.Close()

	srv := newTestServer(t)
	srv.Mail.ContactsHTTPClient = davSrv.Client()
	passEnc, _ := srv.Vault.Encrypt("secret")
	acc := &db.Account{
		ID: uuid.NewString(), Provider: "qiye163", DisplayName: "企业邮", Email: "user@ieslab.cn",
		Color: "#C8161D", AuthMethod: "password", IMAPHost: "imap.qiye.163.com", IMAPPort: 993, IMAPSecurity: "tls",
		SMTPHost: "smtp.qiye.163.com", SMTPPort: 465, SMTPSecurity: "tls", Username: "user@ieslab.cn",
		PasswordEnc: passEnc, CardDAVURL: davSrv.URL, SyncEnabled: true, CreatedAt: time.Now().UTC(),
	}
	if err := srv.Store.CreateAccount(acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	res := srv.Mail.SyncRemoteContacts(t.Context(), acc)
	if !res.OK || res.Added != 2 {
		t.Fatalf("expected directory-gateway + nested department sync to add 2 contacts, got %+v", res)
	}
	contacts, err := srv.Store.ListContacts("", "")
	if err != nil {
		t.Fatalf("list contacts: %v", err)
	}
	byEmail := map[string]db.Contact{}
	for _, c := range contacts {
		byEmail[c.Email] = c
	}
	if c := byEmail["finance@ieslab.cn"]; c.GroupName != "企业通讯录 / 财务部 / 核算组" {
		t.Fatalf("expected hierarchical department group name, got %q", c.GroupName)
	}
}
