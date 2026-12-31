package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"webmail/internal/applog"
	"webmail/internal/db"
	"webmail/internal/provider"
)

// RemoteContactSyncResult reports the outcome of syncing remote contacts for a single email account.
type RemoteContactSyncResult struct {
	AccountID    string `json:"accountId"`
	AccountEmail string `json:"accountEmail"`
	Provider     string `json:"provider"`
	Protocol     string `json:"protocol"` // "google-people" | "microsoft-graph" | "carddav"
	Endpoint     string `json:"endpoint,omitempty"`
	TotalFetched int    `json:"totalFetched"`
	Added        int    `json:"added"`
	Updated      int    `json:"updated"`
	OK           bool   `json:"ok"`
	NeedsReauth  bool   `json:"needsReauth,omitempty"`
	Message      string `json:"message"`
}

type remoteContactRecord struct {
	Name      string
	Email     string
	GroupName string
	Notes     string
}

// SyncRemoteContacts pulls contacts from an account's remote address book:
//   - Gmail (OAuth 2.0): Google People API (connections + otherContacts)
//   - Outlook / Microsoft 365 (OAuth 2.0): Microsoft Graph /me/contacts
//   - QQ / 163 / Custom / Explicit CardDAV URL: Standard CardDAV (RFC 6352 + RFC 6764 discovery)
func (s *ClientService) SyncRemoteContacts(ctx context.Context, acc *db.Account) *RemoteContactSyncResult {
	res := &RemoteContactSyncResult{
		AccountID:    acc.ID,
		AccountEmail: acc.Email,
		Provider:     acc.Provider,
	}

	var (
		records []remoteContactRecord
		err     error
	)

	explicitCardDAV := strings.TrimSpace(acc.CardDAVURL)
	switch {
	case explicitCardDAV != "":
		res.Protocol = "carddav"
		records, res.Endpoint, err = s.syncCardDAVContacts(ctx, acc, expandExplicitCardDAVCandidates(explicitCardDAV, acc))
	case acc.Provider == "gmail" && acc.AuthMethod == "oauth2":
		res.Protocol = "google-people"
		res.Endpoint = "https://people.googleapis.com/v1/people/me/connections"
		records, err = s.syncGoogleContacts(ctx, acc)
	case acc.Provider == "outlook" && acc.AuthMethod == "oauth2":
		res.Protocol = "microsoft-graph"
		res.Endpoint = "https://graph.microsoft.com/v1.0/me/contacts"
		records, err = s.syncMicrosoftContacts(ctx, acc)
	default:
		res.Protocol = "carddav"
		candidates := defaultCardDAVCandidates(acc)
		records, res.Endpoint, err = s.syncCardDAVContacts(ctx, acc, candidates)
	}

	if err != nil {
		res.OK = false
		res.Message = err.Error()
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "重新授权") || strings.Contains(lower, "403") || strings.Contains(lower, "401") ||
			strings.Contains(lower, "insufficient") || strings.Contains(lower, "consent") || strings.Contains(lower, "scope") {
			res.NeedsReauth = true
		}
		applog.Warn("contacts", fmt.Sprintf("同步远程通讯录失败 (%s / %s)", acc.Email, res.Protocol), err.Error())
		return res
	}

	ownEmail := strings.ToLower(strings.TrimSpace(acc.Email))
	for _, rec := range records {
		_, normEmail := db.NormalizeContactEmail(rec.Email)
		if normEmail == "" || normEmail == ownEmail {
			continue
		}
		res.TotalFetched++
		added, updated, upErr := s.Store.UpsertRemoteContact(acc.ID, rec.Name, normEmail, rec.GroupName, rec.Notes)
		if upErr != nil {
			continue
		}
		if added {
			res.Added++
		} else if updated {
			res.Updated++
		}
	}

	res.OK = true
	res.Message = fmt.Sprintf("同步成功：拉取 %d 条，新增 %d 位，更新 %d 位", res.TotalFetched, res.Added, res.Updated)
	applog.Info("contacts", fmt.Sprintf("同步远程通讯录成功 (%s / %s)", acc.Email, res.Protocol), res.Message)
	return res
}

func (s *ClientService) contactsClient() *http.Client {
	if s.ContactsHTTPClient != nil {
		return s.ContactsHTTPClient
	}
	return &http.Client{Timeout: 25 * time.Second}
}

// ============================================================================
// 1. Google People API (Gmail OAuth 2.0)
// ============================================================================

func (s *ClientService) syncGoogleContacts(ctx context.Context, acc *db.Account) ([]remoteContactRecord, error) {
	token, err := s.OAuth.EnsureAccessToken(ctx, acc)
	if err != nil {
		return nil, fmt.Errorf("获取 Gmail OAuth Token 失败，请重新授权: %w", err)
	}
	baseURL := "https://people.googleapis.com"
	if s.GooglePeopleBaseURL != "" {
		baseURL = strings.TrimRight(s.GooglePeopleBaseURL, "/")
	}

	var all []remoteContactRecord
	pageToken := ""
	for page := 0; page < 20; page++ {
		u := baseURL + "/v1/people/me/connections?personFields=names,emailAddresses,organizations,phoneNumbers,biographies&pageSize=1000"
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := s.contactsClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("连接 Google People API 失败: %w", err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("Gmail 尚未授予通讯录读取权限（HTTP %d）。请在 Google Cloud 启用「People API」，并在左侧账号管理 → 授权与认证中点击「重新进行 OAuth 2.0 授权」", resp.StatusCode)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Google People API 返回 HTTP %d: %s", resp.StatusCode, trimErrSnippet(body))
		}

		var payload struct {
			Connections []struct {
				Names []struct {
					DisplayName string `json:"displayName"`
				} `json:"names"`
				EmailAddresses []struct {
					Value string `json:"value"`
				} `json:"emailAddresses"`
				Organizations []struct {
					Name  string `json:"name"`
					Title string `json:"title"`
				} `json:"organizations"`
				PhoneNumbers []struct {
					Value string `json:"value"`
				} `json:"phoneNumbers"`
				Biographies []struct {
					Value string `json:"value"`
				} `json:"biographies"`
			} `json:"connections"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, fmt.Errorf("解析 Google 通讯录响应失败: %w", err)
		}

		for _, person := range payload.Connections {
			name := ""
			if len(person.Names) > 0 {
				name = strings.TrimSpace(person.Names[0].DisplayName)
			}
			var noteParts []string
			group := "Google 通讯录"
			if len(person.Organizations) > 0 {
				org := strings.TrimSpace(person.Organizations[0].Name)
				title := strings.TrimSpace(person.Organizations[0].Title)
				if org != "" {
					group = org
					noteParts = append(noteParts, org)
				}
				if title != "" {
					noteParts = append(noteParts, title)
				}
			}
			if len(person.PhoneNumbers) > 0 && strings.TrimSpace(person.PhoneNumbers[0].Value) != "" {
				noteParts = append(noteParts, "电话: "+strings.TrimSpace(person.PhoneNumbers[0].Value))
			}
			if len(person.Biographies) > 0 && strings.TrimSpace(person.Biographies[0].Value) != "" {
				noteParts = append(noteParts, strings.TrimSpace(person.Biographies[0].Value))
			}
			notes := strings.Join(noteParts, " | ")

			for _, em := range person.EmailAddresses {
				addr := strings.TrimSpace(em.Value)
				if addr == "" {
					continue
				}
				all = append(all, remoteContactRecord{
					Name:      name,
					Email:     addr,
					GroupName: group,
					Notes:     notes,
				})
			}
		}

		if payload.NextPageToken == "" {
			break
		}
		pageToken = payload.NextPageToken
	}

	return all, nil
}

// ============================================================================
// 2. Microsoft Graph API (Outlook / Microsoft 365 OAuth 2.0)
// ============================================================================

func (s *ClientService) syncMicrosoftContacts(ctx context.Context, acc *db.Account) ([]remoteContactRecord, error) {
	var token string
	var err error
	if s.GraphTokenOverride != "" {
		token = s.GraphTokenOverride
	} else {
		token, err = s.OAuth.EnsureGraphAccessToken(ctx, acc, "https://graph.microsoft.com/Contacts.Read")
		if err != nil {
			return nil, err
		}
	}

	baseURL := "https://graph.microsoft.com"
	if s.MicrosoftGraphBaseURL != "" {
		baseURL = strings.TrimRight(s.MicrosoftGraphBaseURL, "/")
	}

	nextURL := baseURL + "/v1.0/me/contacts?$top=200&$select=displayName,emailAddresses,companyName,jobTitle,mobilePhone,personalNotes,categories"
	var all []remoteContactRecord

	for page := 0; page < 25 && nextURL != ""; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, nextURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := s.contactsClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("连接 Microsoft Graph API 失败: %w", err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("Outlook 尚未授予通讯录权限 Contacts.Read（HTTP %d）。请在左侧账号管理 → 授权与认证中点击「重新进行 OAuth 2.0 授权」", resp.StatusCode)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Microsoft Graph API 返回 HTTP %d: %s", resp.StatusCode, trimErrSnippet(body))
		}

		var payload struct {
			Value []struct {
				DisplayName    string `json:"displayName"`
				CompanyName    string `json:"companyName"`
				JobTitle       string `json:"jobTitle"`
				MobilePhone    string `json:"mobilePhone"`
				PersonalNotes  string `json:"personalNotes"`
				Categories     []string `json:"categories"`
				EmailAddresses []struct {
					Name    string `json:"name"`
					Address string `json:"address"`
				} `json:"emailAddresses"`
			} `json:"value"`
			NextLink string `json:"@odata.nextLink"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, fmt.Errorf("解析 Outlook 通讯录响应失败: %w", err)
		}

		for _, item := range payload.Value {
			group := "Outlook 通讯录"
			if len(item.Categories) > 0 && strings.TrimSpace(item.Categories[0]) != "" {
				group = strings.TrimSpace(item.Categories[0])
			} else if strings.TrimSpace(item.CompanyName) != "" {
				group = strings.TrimSpace(item.CompanyName)
			}

			var noteParts []string
			if strings.TrimSpace(item.CompanyName) != "" {
				noteParts = append(noteParts, strings.TrimSpace(item.CompanyName))
			}
			if strings.TrimSpace(item.JobTitle) != "" {
				noteParts = append(noteParts, strings.TrimSpace(item.JobTitle))
			}
			if strings.TrimSpace(item.MobilePhone) != "" {
				noteParts = append(noteParts, "电话: "+strings.TrimSpace(item.MobilePhone))
			}
			if strings.TrimSpace(item.PersonalNotes) != "" {
				noteParts = append(noteParts, strings.TrimSpace(item.PersonalNotes))
			}
			notes := strings.Join(noteParts, " | ")

			for _, em := range item.EmailAddresses {
				addr := strings.TrimSpace(em.Address)
				if addr == "" {
					continue
				}
				name := strings.TrimSpace(item.DisplayName)
				if name == "" {
					name = strings.TrimSpace(em.Name)
				}
				all = append(all, remoteContactRecord{
					Name:      name,
					Email:     addr,
					GroupName: group,
					Notes:     notes,
				})
			}
		}

		nextURL = payload.NextLink
	}

	return all, nil
}

// ============================================================================
// 3. Standard CardDAV (RFC 6352 + RFC 6764) — QQ, 163, Coremail, iCloud, Custom
// ============================================================================

func expandExplicitCardDAVCandidates(rawURL string, acc *db.Account) []string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}

	var out []string
	seen := make(map[string]struct{})
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}

	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		add(s)
		return out
	}

	origin := u.Scheme + "://" + u.Host
	cleanPath := strings.TrimSpace(u.Path)
	isBareOrigin := cleanPath == "" || cleanPath == "/"
	email := strings.TrimSpace(acc.Email)

	if isBareOrigin {
		// RFC 6764 standard discovery first (many servers like contacts.qiye.163.com return 405 on PROPFIND /)
		add(origin + "/.well-known/carddav")
		add(origin + "/")
		add(origin + "/carddav/")
		add(origin + "/card/")
		add(origin + "/dav/")
		add(origin + "/principals/")
		if email != "" {
			esc := url.PathEscape(email)
			add(origin + "/principals/users/" + esc + "/")
			add(origin + "/addressbooks/" + esc + "/")
			add(origin + "/dav/" + esc + "/")
			add(origin + "/carddav/" + esc + "/")
		}
	} else {
		// User supplied a specific sub-path: try exact URL first, then RFC 6764 well-known fallback
		add(s)
		add(origin + "/.well-known/carddav")
		add(origin + "/")
	}

	// NetEase Enterprise Mail has North China (contacts.qiye.163.com) and East China (contactshz.qiye.163.com) clusters
	lowerHost := strings.ToLower(u.Hostname())
	if lowerHost == "contacts.qiye.163.com" {
		add("https://contactshz.qiye.163.com/.well-known/carddav")
		add("https://contactshz.qiye.163.com/")
		add("https://contactshz.qiye.163.com/carddav/")
	} else if lowerHost == "contactshz.qiye.163.com" {
		add("https://contacts.qiye.163.com/.well-known/carddav")
		add("https://contacts.qiye.163.com/")
		add("https://contacts.qiye.163.com/carddav/")
	}

	return out
}

func defaultCardDAVCandidates(acc *db.Account) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}

	imapHost := strings.TrimSpace(strings.ToLower(acc.IMAPHost))

	// 1. Always start from well-known consumer/enterprise provider default if matched
	if defURL := provider.DefaultCardDAVURL(acc.Provider, acc.IMAPHost, acc.Email); defURL != "" {
		for _, u := range expandExplicitCardDAVCandidates(defURL, acc) {
			add(u)
		}
	}

	switch acc.Provider {
	case "qq":
		add("https://dav.qq.com/.well-known/carddav")
		add("https://dav.qq.com/card/")
		add("https://dav.qq.com/")
	case "163":
		add("https://contacts.163.com/.well-known/carddav")
		add("https://contacts.163.com/")
		add("https://carddav.163.com/.well-known/carddav")
		add("https://carddav.163.com/")
		add("https://dav.163.com/.well-known/carddav")
		add("https://dav.163.com/")
	}

	if imapHost != "" {
		add("https://" + imapHost + "/.well-known/carddav")
		if strings.HasPrefix(imapHost, "imap.") {
			base := strings.TrimPrefix(imapHost, "imap.")
			add("https://dav." + base + "/.well-known/carddav")
			add("https://dav." + base + "/")
			add("https://carddav." + base + "/.well-known/carddav")
			add("https://carddav." + base + "/")
			add("https://mail." + base + "/.well-known/carddav")
		}
	}

	if parts := strings.Split(strings.ToLower(strings.TrimSpace(acc.Email)), "@"); len(parts) == 2 && parts[1] != "" {
		dom := parts[1]
		add("https://dav." + dom + "/.well-known/carddav")
		add("https://dav." + dom + "/")
		add("https://carddav." + dom + "/.well-known/carddav")
		add("https://carddav." + dom + "/")
		add("https://mail." + dom + "/.well-known/carddav")
		add("https://" + dom + "/.well-known/carddav")
	}

	return out
}

func sameRootDomain(hostA, hostB string) bool {
	a := strings.ToLower(strings.TrimSpace(hostA))
	b := strings.ToLower(strings.TrimSpace(hostB))
	if a == b {
		return true
	}
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	if len(pa) >= 2 && len(pb) >= 2 {
		return pa[len(pa)-1] == pb[len(pb)-1] && pa[len(pa)-2] == pb[len(pb)-2]
	}
	return false
}

func (s *ClientService) syncCardDAVContacts(ctx context.Context, acc *db.Account, candidates []string) ([]remoteContactRecord, string, error) {
	if len(candidates) == 0 {
		return nil, "", errors.New("未配置 CardDAV 通讯录地址，请在「账号管理 → 二次设置」填写该邮箱的 CardDAV 地址")
	}

	var password, bearer string
	if acc.AuthMethod == "oauth2" {
		tok, err := s.OAuth.EnsureAccessToken(ctx, acc)
		if err != nil {
			return nil, "", err
		}
		bearer = tok
	} else {
		pass, err := s.Vault.Decrypt(acc.PasswordEnc)
		if err != nil {
			return nil, "", fmt.Errorf("解密邮箱授权码失败: %w", err)
		}
		password = pass
	}

	// Build a shallow copy of the HTTP client that disables automatic redirect rewriting,
	// because Go's default http.Client converts PROPFIND -> GET on HTTP 301/302 (breaking RFC 6764 .well-known redirects).
	baseClient := s.contactsClient()
	davClient := *baseClient
	davClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	doDAV := func(method, targetURL, depth, xmlBody string) (int, []byte, string, error) {
		curURL := targetURL
		origParsed, _ := url.Parse(targetURL)

		for hop := 0; hop < 6; hop++ {
			var bodyReader io.Reader
			if xmlBody != "" {
				bodyReader = strings.NewReader(xmlBody)
			}
			req, err := http.NewRequestWithContext(ctx, method, curURL, bodyReader)
			if err != nil {
				return 0, nil, curURL, err
			}
			if depth != "" {
				req.Header.Set("Depth", depth)
			}
			if xmlBody != "" {
				req.Header.Set("Content-Type", "application/xml; charset=utf-8")
			}
			req.Header.Set("Accept", "application/xml, text/xml, */*;q=0.1")
			req.Header.Set("User-Agent", "WebMail-CardDAV/1.0")

			// Preserve auth across same-host or same-root-domain redirects
			if origParsed == nil || req.URL == nil || sameRootDomain(origParsed.Hostname(), req.URL.Hostname()) {
				if bearer != "" {
					req.Header.Set("Authorization", "Bearer "+bearer)
				} else {
					req.SetBasicAuth(acc.Username, password)
				}
			}

			resp, err := davClient.Do(req)
			if err != nil {
				return 0, nil, curURL, err
			}
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
			_ = resp.Body.Close()

			if resp.StatusCode == http.StatusMovedPermanently ||
				resp.StatusCode == http.StatusFound ||
				resp.StatusCode == http.StatusSeeOther ||
				resp.StatusCode == http.StatusTemporaryRedirect ||
				resp.StatusCode == http.StatusPermanentRedirect {
				loc := strings.TrimSpace(resp.Header.Get("Location"))
				if loc != "" {
					nextURL := resolveDAVHref(curURL, loc)
					if nextURL != curURL {
						curURL = nextURL
						continue
					}
				}
			}
			return resp.StatusCode, data, curURL, nil
		}
		return 0, nil, curURL, fmt.Errorf("CardDAV 重定向次数过多 (%s)", curURL)
	}

	const propfindPrincipal = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <D:current-user-principal/>
    <C:addressbook-home-set/>
    <D:resourcetype/>
  </D:prop>
</D:propfind>`

	const propfindHome = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <C:addressbook-home-set/>
  </D:prop>
</D:propfind>`

	// Separate optional probe for RFC CardDAV directory-gateway (enterprise/GAL directory)
	// so strict servers that return 500 on unknown CardDAV properties never break primary discovery.
	const propfindDirectoryGateway = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <C:directory-gateway/>
    <C:default-addressbook-URL/>
  </D:prop>
</D:propfind>`

	const propfindBooks = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <D:displayname/>
    <D:resourcetype/>
  </D:prop>
</D:propfind>`

	const reportQuery = `<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <D:getetag/>
    <C:address-data/>
  </D:prop>
  <C:filter/>
</C:addressbook-query>`

	const reportQueryWithEmailFilter = `<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">
  <D:prop>
    <D:getetag/>
    <C:address-data/>
  </D:prop>
  <C:filter>
    <C:prop-filter name="EMAIL"/>
  </C:filter>
</C:addressbook-query>`

	// RFC 6352 §6.3.2: <C:address-data/> is only valid in REPORT, NOT in PROPFIND.
	// Requesting it in PROPFIND causes HTTP 500 on strict servers like NetEase Enterprise CardDAV.
	const propfindCardsMinimal = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:getetag/>
    <D:resourcetype/>
  </D:prop>
</D:propfind>`

	const propfindCardsEtagOnly = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:getetag/>
  </D:prop>
</D:propfind>`

	const propfindCardsAllprop = `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:">
  <D:allprop/>
</D:propfind>`

	// RFC 6578 sync-collection (used by Apple iOS/macOS Contacts.app)
	const reportSyncCollection = `<?xml version="1.0" encoding="utf-8"?>
<D:sync-collection xmlns:D="DAV:">
  <D:sync-token/>
  <D:sync-level>1</D:sync-level>
  <D:prop>
    <D:getetag/>
  </D:prop>
</D:sync-collection>`

	var lastErr error
	var triedLog []string
	for _, startURL := range candidates {
		status, data, baseURL, err := doDAV("PROPFIND", startURL, "0", propfindPrincipal)
		if err != nil {
			triedLog = append(triedLog, fmt.Sprintf("%s -> err:%v", startURL, err))
			lastErr = err
			continue
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return nil, startURL, fmt.Errorf("CardDAV 认证失败（HTTP %d，%s）。请确认邮箱已开启 CardDAV 服务或检查账号密码/授权码", status, startURL)
		}
		if status != http.StatusMultiStatus && status != http.StatusOK {
			triedLog = append(triedLog, fmt.Sprintf("%s -> HTTP %d", baseURL, status))
			lastErr = fmt.Errorf("HTTP %d (%s)", status, baseURL)
			continue
		}

		ms, err := parseDAVMultiStatus(data)
		if err != nil {
			lastErr = err
			continue
		}

		// Collect addressbook / directory URLs (either directly, via home-set, directory-gateway, or nested collections)
		type bookInfo struct {
			URL         string
			Name        string
			IsDirectory bool
			Depth       int
		}
		var books []bookInfo
		seenBook := make(map[string]struct{})
		normalizeDAVKey := func(u string) string {
			return strings.TrimRight(strings.TrimSpace(u), "/")
		}
		addBook := func(u, name string, isDir bool, depth int) {
			u = strings.TrimSpace(u)
			key := normalizeDAVKey(u)
			if key == "" {
				return
			}
			if _, ok := seenBook[key]; ok {
				return
			}
			seenBook[key] = struct{}{}
			books = append(books, bookInfo{URL: u, Name: strings.TrimSpace(name), IsDirectory: isDir, Depth: depth})
		}

		type containerQueueItem struct {
			URL        string
			ParentName string
			Depth      int
		}
		var containers []containerQueueItem
		seenContainer := make(map[string]struct{})
		addContainer := func(u, parentName string, depth int) {
			u = strings.TrimSpace(u)
			key := normalizeDAVKey(u)
			if key == "" || depth > 5 {
				return
			}
			if _, ok := seenContainer[key]; ok {
				return
			}
			seenContainer[key] = struct{}{}
			containers = append(containers, containerQueueItem{URL: u, ParentName: strings.TrimSpace(parentName), Depth: depth})
		}

		var gatewayURLs []string
		seenGateway := make(map[string]struct{})
		addGateway := func(u string) {
			u = strings.TrimSpace(u)
			key := normalizeDAVKey(u)
			if key == "" {
				return
			}
			if _, ok := seenGateway[key]; ok {
				return
			}
			seenGateway[key] = struct{}{}
			gatewayURLs = append(gatewayURLs, u)
		}

		var principalURL string
		var discoveryNotes []string

		for _, resp := range ms.Responses {
			if resp.IsAddressbook() || resp.IsDirectory() {
				addBook(resolveDAVHref(baseURL, resp.Href), resp.DisplayName(), resp.IsDirectory(), 0)
			}
			for _, h := range resp.AddressbookHomeHrefs() {
				addContainer(resolveDAVHref(baseURL, h), "", 0)
			}
			for _, h := range resp.DefaultAddressbookHrefs() {
				addBook(resolveDAVHref(baseURL, h), resp.DisplayName(), false, 0)
			}
			for _, h := range resp.DirectoryGatewayHrefs() {
				gw := resolveDAVHref(baseURL, h)
				addGateway(gw)
				addContainer(gw, "企业通讯录", 0)
			}
			if p := resp.PrincipalHref(); p != "" && principalURL == "" {
				principalURL = resolveDAVHref(baseURL, p)
			}
		}

		if principalURL != "" {
			st2, data2, base2, err2 := doDAV("PROPFIND", principalURL, "0", propfindHome)
			if err2 == nil && (st2 == http.StatusMultiStatus || st2 == http.StatusOK) {
				if ms2, err := parseDAVMultiStatus(data2); err == nil {
					for _, resp := range ms2.Responses {
						for _, h := range resp.AddressbookHomeHrefs() {
							addContainer(resolveDAVHref(base2, h), "", 0)
						}
					}
				}
			}
		}

		// Optional probe for <C:directory-gateway/> on principalURL (and baseURL) to discover Enterprise GAL / Directory
		gwProbeTargets := []string{}
		if principalURL != "" {
			gwProbeTargets = append(gwProbeTargets, principalURL)
		}
		if baseURL != "" && normalizeDAVKey(baseURL) != normalizeDAVKey(principalURL) {
			gwProbeTargets = append(gwProbeTargets, baseURL)
		}
		for _, target := range gwProbeTargets {
			stGW, dataGW, baseGW, errGW := doDAV("PROPFIND", target, "0", propfindDirectoryGateway)
			if errGW == nil && (stGW == http.StatusMultiStatus || stGW == http.StatusOK) {
				if msGW, err := parseDAVMultiStatus(dataGW); err == nil {
					for _, resp := range msGW.Responses {
						for _, h := range resp.DefaultAddressbookHrefs() {
							addBook(resolveDAVHref(baseGW, h), resp.DisplayName(), false, 0)
						}
						for _, h := range resp.DirectoryGatewayHrefs() {
							gw := resolveDAVHref(baseGW, h)
							addGateway(gw)
							addContainer(gw, "企业通讯录", 0)
						}
					}
				}
			} else if errGW == nil && stGW >= 400 {
				discoveryNotes = append(discoveryNotes, fmt.Sprintf("gw(%s)->HTTP %d", target, stGW))
			}
		}

		// Recursively walk addressbook-home-set, directory-gateway, and nested sub-collections (departments/groups)
		const maxContainers = 200
		for idx := 0; idx < len(containers) && idx < maxContainers; idx++ {
			item := containers[idx]
			st3, data3, base3, err3 := doDAV("PROPFIND", item.URL, "1", propfindBooks)
			if err3 != nil || (st3 != http.StatusMultiStatus && st3 != http.StatusOK) {
				discoveryNotes = append(discoveryNotes, fmt.Sprintf("dir(%s)->HTTP %d", item.URL, st3))
				// If a directory-gateway doesn't allow PROPFIND Depth:1, still try querying it directly as a directory
				if _, isGW := seenGateway[normalizeDAVKey(item.URL)]; isGW {
					addBook(item.URL, item.ParentName, true, item.Depth)
				}
				continue
			}
			ms3, err := parseDAVMultiStatus(data3)
			if err != nil {
				continue
			}
			selfKey := normalizeDAVKey(base3)
			var childrenSummary []string
			for _, resp := range ms3.Responses {
				childURL := resolveDAVHref(base3, resp.Href)
				childKey := normalizeDAVKey(childURL)
				childName := strings.TrimSpace(resp.DisplayName())
				rtypes := resp.ResourceTypeNames()
				if childKey == selfKey {
					if resp.IsAddressbook() || resp.IsDirectory() {
						fullName := joinGroupPath(item.ParentName, childName)
						addBook(childURL, fullName, resp.IsDirectory(), item.Depth)
					}
					continue
				}
				childrenSummary = append(childrenSummary, fmt.Sprintf("%s[%s](%s)", childName, strings.Join(rtypes, ","), resp.Href))
				fullName := joinGroupPath(item.ParentName, childName)
				if resp.IsAddressbook() || resp.IsDirectory() {
					addBook(childURL, fullName, resp.IsDirectory(), item.Depth+1)
				} else if resp.IsCollection() || strings.HasSuffix(strings.TrimSpace(resp.Href), "/") {
					// Nested directory/department container (e.g. 企业通讯录 -> 部门 -> 子部门)
					addContainer(childURL, fullName, item.Depth+1)
				}
			}
			if len(childrenSummary) > 0 {
				discoveryNotes = append(discoveryNotes, fmt.Sprintf("children(%s)=%s", item.URL, strings.Join(childrenSummary, ", ")))
			}
		}

		// If only <=1 book was discovered, capture a compact allprop diagnostic on principal/home
		// so logs reveal whether the server advertises any enterprise directory properties.
		if len(books) <= 1 {
			probeTarget := principalURL
			if probeTarget == "" && len(containers) > 0 {
				probeTarget = containers[0].URL
			}
			if probeTarget != "" {
				stAll, dataAll, _, errAll := doDAV("PROPFIND", probeTarget, "0", propfindCardsAllprop)
				if errAll == nil && (stAll == http.StatusMultiStatus || stAll == http.StatusOK) {
					discoveryNotes = append(discoveryNotes, fmt.Sprintf("allprop(%s)=%s", probeTarget, compactDiagSnippet(dataAll)))
				}
			}
		}
		if len(discoveryNotes) > 0 || len(gatewayURLs) > 0 {
			applog.Info("contacts", fmt.Sprintf("CardDAV 发现树 (%s)", acc.Email),
				fmt.Sprintf("principal=%s gateways=%d books=%d | %s", principalURL, len(gatewayURLs), len(books), strings.Join(discoveryNotes, " ; ")))
		}

		if len(books) == 0 {
			lastErr = fmt.Errorf("未在 %s 发现 CardDAV 通讯录集合", baseURL)
			continue
		}

		var records []remoteContactRecord
		var bookSummary []string
		extractCardHrefs := func(msList *davMultiStatus, listBase, bookGroup string, curDepth int) ([]string, int) {
			var hrefs []string
			seenHref := make(map[string]struct{})
			inlineCount := 0
			selfKey := normalizeDAVKey(listBase)
			for _, resp := range msList.Responses {
				if vcard := resp.AddressData(); vcard != "" {
					parsed := ParseVCard(vcard, bookGroup)
					records = append(records, parsed...)
					inlineCount += len(parsed)
					continue
				}
				href := strings.TrimSpace(resp.Href)
				if href == "" {
					continue
				}
				resolved := resolveDAVHref(listBase, href)
				if normalizeDAVKey(resolved) == selfKey {
					continue
				}
				if resp.IsAddressbook() || resp.IsDirectory() || resp.IsCollection() || strings.HasSuffix(href, "/") {
					// Nested sub-directory inside an addressbook! Queue it so we scan sub-folders too.
					if curDepth < 5 && len(books) < maxContainers {
						subName := joinGroupPath(bookGroup, resp.DisplayName())
						addBook(resolved, subName, resp.IsDirectory(), curDepth+1)
					}
					continue
				}
				if _, dup := seenHref[href]; dup {
					continue
				}
				seenHref[href] = struct{}{}
				hrefs = append(hrefs, href)
			}
			return hrefs, inlineCount
		}

		for bIdx := 0; bIdx < len(books) && bIdx < maxContainers; bIdx++ {
			book := books[bIdx]
			bookGroup := strings.TrimSpace(book.Name)
			if bookGroup == "" {
				bookGroup = "CardDAV 通讯录"
			}
			bookCount := 0

			// Strategy 1: Standard RFC 6352 REPORT addressbook-query (empty filter, plus EMAIL prop-filter for directory gateways)
			stR := 0
			queryBodies := []string{reportQuery}
			if book.IsDirectory {
				queryBodies = append(queryBodies, reportQueryWithEmailFilter)
			}
			for _, qBody := range queryBodies {
				st, dataR, _, errR := doDAV("REPORT", book.URL, "1", qBody)
				stR = st
				if errR == nil && (st == http.StatusMultiStatus || st == http.StatusOK) {
					if msR, err := parseDAVMultiStatus(dataR); err == nil {
						for _, resp := range msR.Responses {
							if vcard := resp.AddressData(); vcard != "" {
								parsed := ParseVCard(vcard, bookGroup)
								records = append(records, parsed...)
								bookCount += len(parsed)
							}
						}
					}
					if bookCount > 0 {
						break
					}
				}
			}

			// Strategy 2 & 3: List card hrefs via minimal PROPFIND (without illegal <C:address-data/>)
			// or RFC 6578 REPORT sync-collection, then fetch vCards via addressbook-multiget / GET.
			stP, stSync, stM, hrefCount := 0, 0, 0, 0
			var lastDiagErr string
			if bookCount == 0 {
				var cardHrefs []string
				listBase := book.URL

				// 2a. Minimal PROPFIND variants (Depth: 1)
				for _, pfBody := range []string{propfindCardsMinimal, propfindCardsEtagOnly, propfindCardsAllprop} {
					st, dataP, baseP, errP := doDAV("PROPFIND", book.URL, "1", pfBody)
					stP = st
					if errP == nil && (st == http.StatusMultiStatus || st == http.StatusOK) {
						listBase = baseP
						if msP, err := parseDAVMultiStatus(dataP); err == nil {
							hrefs, inline := extractCardHrefs(msP, listBase, bookGroup, book.Depth)
							bookCount += inline
							cardHrefs = hrefs
							if len(cardHrefs) > 0 || bookCount > 0 {
								break
							}
						}
					} else if errP == nil && st >= 400 && lastDiagErr == "" {
						lastDiagErr = fmt.Sprintf("pf:%d:%s", st, compactDiagSnippet(dataP))
					}
				}

				// 2b. RFC 6578 REPORT sync-collection (Depth: 0) — standard iOS/macOS Contacts sync method
				if bookCount == 0 && len(cardHrefs) == 0 {
					st, dataS, baseS, errS := doDAV("REPORT", book.URL, "0", reportSyncCollection)
					stSync = st
					if errS == nil && (st == http.StatusMultiStatus || st == http.StatusOK) {
						listBase = baseS
						if msS, err := parseDAVMultiStatus(dataS); err == nil {
							hrefs, inline := extractCardHrefs(msS, listBase, bookGroup, book.Depth)
							bookCount += inline
							cardHrefs = hrefs
						}
					} else if errS == nil && st >= 400 && lastDiagErr == "" {
						lastDiagErr = fmt.Sprintf("sync:%d:%s", st, compactDiagSnippet(dataS))
					}
				}

				hrefCount = len(cardHrefs)

				// 3. Batch-fetch discovered card hrefs via RFC 6352 addressbook-multiget, with GET fallback
				if len(cardHrefs) > 0 {
					for i := 0; i < len(cardHrefs); i += 50 {
						end := i + 50
						if end > len(cardHrefs) {
							end = len(cardHrefs)
						}
						batch := cardHrefs[i:end]
						var mq strings.Builder
						mq.WriteString(`<?xml version="1.0" encoding="utf-8"?><C:addressbook-multiget xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><D:prop><D:getetag/><C:address-data/></D:prop>`)
						for _, h := range batch {
							mq.WriteString("<D:href>")
							_ = xml.EscapeText(&mq, []byte(h))
							mq.WriteString("</D:href>")
						}
						mq.WriteString(`</C:addressbook-multiget>`)

						gotBatch := 0
						for _, mgDepth := range []string{"1", "0"} {
							st, dataM, _, errM := doDAV("REPORT", book.URL, mgDepth, mq.String())
							stM = st
							if errM == nil && (st == http.StatusMultiStatus || st == http.StatusOK) {
								if msM, err := parseDAVMultiStatus(dataM); err == nil {
									for _, resp := range msM.Responses {
										if vcard := resp.AddressData(); vcard != "" {
											parsed := ParseVCard(vcard, bookGroup)
											records = append(records, parsed...)
											gotBatch += len(parsed)
											bookCount += len(parsed)
										}
									}
								}
								if gotBatch > 0 {
									break
								}
							}
						}
						if gotBatch == 0 {
							for _, h := range batch {
								cardURL := resolveDAVHref(listBase, h)
								stG, cardBytes, _, errG := doDAV("GET", cardURL, "", "")
								if errG == nil && stG == http.StatusOK {
									parsed := ParseVCard(string(cardBytes), bookGroup)
									records = append(records, parsed...)
									bookCount += len(parsed)
								}
							}
						}
					}
				}

				// 4. Final fallback: direct GET on the addressbook collection (some servers export concatenated vCards)
				if bookCount == 0 && len(cardHrefs) == 0 {
					stG, bodyG, _, errG := doDAV("GET", book.URL, "", "")
					if errG == nil && stG == http.StatusOK && strings.Contains(strings.ToUpper(string(bodyG)), "BEGIN:VCARD") {
						parsed := ParseVCard(string(bodyG), bookGroup)
						records = append(records, parsed...)
						bookCount += len(parsed)
					}
				}
			}

			diag := fmt.Sprintf("report:%d propfind:%d sync:%d multiget:%d hrefs:%d", stR, stP, stSync, stM, hrefCount)
			if bookCount == 0 && lastDiagErr != "" {
				diag += " " + lastDiagErr
			}
			bookSummary = append(bookSummary, fmt.Sprintf("%s(%s)=%d [%s]", bookGroup, book.URL, bookCount, diag))
		}

		applog.Info("contacts", fmt.Sprintf("CardDAV 通讯录扫描完成 (%s)", acc.Email), strings.Join(bookSummary, " ; "))
		return records, baseURL, nil
	}

	if len(triedLog) > 0 {
		applog.Warn("contacts", fmt.Sprintf("CardDAV 自动发现诊断 (%s)", acc.Email), strings.Join(triedLog, " | "))
	}
	if lastErr != nil {
		return nil, "", fmt.Errorf("未检测到可用的 CardDAV 通讯录服务（%v）。如该邮箱支持 CardDAV，可在「账号管理 → 二次设置」手动填写完整 CardDAV 地址；也可在通讯录中点击「从邮件提取」", lastErr)
	}
	return nil, "", errors.New("未检测到可用的 CardDAV 通讯录服务")
}

// ============================================================================
// Minimal DAV XML helpers
// ============================================================================

type davMultiStatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	PropStats []davPropStat `xml:"propstat"`
}

type davPropStat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	DisplayName           string      `xml:"displayname"`
	CurrentUserPrincipal  *davHrefBox `xml:"current-user-principal"`
	AddressbookHomeSet    *davHrefBox `xml:"addressbook-home-set"`
	DirectoryGateway      *davHrefBox `xml:"directory-gateway"`
	DefaultAddressbookURL *davHrefBox `xml:"default-addressbook-URL"`
	ResourceType          *davResType `xml:"resourcetype"`
	AddressData           string      `xml:"address-data"`
}

type davHrefBox struct {
	Hrefs []string `xml:"href"`
}

type davResType struct {
	Collection  *struct{} `xml:"collection"`
	Addressbook *struct{} `xml:"addressbook"`
	Directory   *struct{} `xml:"directory"`
	Extra       []struct {
		XMLName xml.Name
	} `xml:",any"`
}

func (r davResponse) okProps() []davProp {
	var out []davProp
	for _, ps := range r.PropStats {
		if ps.Status == "" || strings.Contains(ps.Status, " 200 ") {
			out = append(out, ps.Prop)
		}
	}
	return out
}

func (r davResponse) IsCollection() bool {
	for _, p := range r.okProps() {
		if p.ResourceType != nil && p.ResourceType.Collection != nil {
			return true
		}
	}
	return false
}

func (r davResponse) IsAddressbook() bool {
	for _, p := range r.okProps() {
		if p.ResourceType != nil && p.ResourceType.Addressbook != nil {
			return true
		}
	}
	return false
}

func (r davResponse) IsDirectory() bool {
	for _, p := range r.okProps() {
		if p.ResourceType != nil && p.ResourceType.Directory != nil {
			return true
		}
	}
	return false
}

func (r davResponse) ResourceTypeNames() []string {
	var names []string
	seen := make(map[string]struct{})
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		names = append(names, s)
	}
	for _, p := range r.okProps() {
		if p.ResourceType == nil {
			continue
		}
		if p.ResourceType.Collection != nil {
			add("collection")
		}
		if p.ResourceType.Addressbook != nil {
			add("addressbook")
		}
		if p.ResourceType.Directory != nil {
			add("directory")
		}
		for _, ex := range p.ResourceType.Extra {
			add(ex.XMLName.Local)
		}
	}
	return names
}

func (r davResponse) DisplayName() string {
	for _, p := range r.okProps() {
		if strings.TrimSpace(p.DisplayName) != "" {
			return strings.TrimSpace(p.DisplayName)
		}
	}
	return ""
}

func (r davResponse) PrincipalHref() string {
	for _, p := range r.okProps() {
		if p.CurrentUserPrincipal != nil {
			for _, h := range p.CurrentUserPrincipal.Hrefs {
				if strings.TrimSpace(h) != "" {
					return strings.TrimSpace(h)
				}
			}
		}
	}
	return ""
}

func (r davResponse) AddressbookHomeHrefs() []string {
	var out []string
	for _, p := range r.okProps() {
		if p.AddressbookHomeSet != nil {
			for _, h := range p.AddressbookHomeSet.Hrefs {
				if strings.TrimSpace(h) != "" {
					out = append(out, strings.TrimSpace(h))
				}
			}
		}
	}
	return out
}

func (r davResponse) DirectoryGatewayHrefs() []string {
	var out []string
	for _, p := range r.okProps() {
		if p.DirectoryGateway != nil {
			for _, h := range p.DirectoryGateway.Hrefs {
				if strings.TrimSpace(h) != "" {
					out = append(out, strings.TrimSpace(h))
				}
			}
		}
	}
	return out
}

func (r davResponse) DefaultAddressbookHrefs() []string {
	var out []string
	for _, p := range r.okProps() {
		if p.DefaultAddressbookURL != nil {
			for _, h := range p.DefaultAddressbookURL.Hrefs {
				if strings.TrimSpace(h) != "" {
					out = append(out, strings.TrimSpace(h))
				}
			}
		}
	}
	return out
}

func joinGroupPath(parent, child string) string {
	p := strings.TrimSpace(parent)
	c := strings.TrimSpace(child)
	if p == "" {
		return c
	}
	if c == "" || strings.EqualFold(p, c) {
		return p
	}
	return p + " / " + c
}

func (r davResponse) AddressData() string {
	for _, p := range r.okProps() {
		if strings.TrimSpace(p.AddressData) != "" {
			return p.AddressData
		}
	}
	return ""
}

func parseDAVMultiStatus(data []byte) (*davMultiStatus, error) {
	var ms davMultiStatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("解析 CardDAV XML 失败: %w", err)
	}
	return &ms, nil
}

func resolveDAVHref(baseStr, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return baseStr
	}
	base, err := url.Parse(baseStr)
	if err != nil {
		return href
	}
	ref, err := url.Parse(href)
	if err != nil {
		return href
	}
	return base.ResolveReference(ref).String()
}

// ============================================================================
// vCard 2.1 / 3.0 / 4.0 Parser
// ============================================================================

// ParseVCard extracts contact records (one per EMAIL property) from one or more vCard blocks.
func ParseVCard(raw, defaultGroup string) []remoteContactRecord {
	unfolded := unfoldVCardLines(raw)
	lines := strings.Split(unfolded, "\n")

	var blocks [][]string
	var cur []string
	inCard := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		if upper == "BEGIN:VCARD" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
			}
			cur = []string{trimmed}
			inCard = true
			continue
		}
		if upper == "END:VCARD" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
				cur = nil
			}
			inCard = false
			continue
		}
		if inCard || len(blocks) == 0 {
			cur = append(cur, line)
		}
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}

	var all []remoteContactRecord
	for _, blk := range blocks {
		all = append(all, parseSingleVCard(blk, defaultGroup)...)
	}
	return all
}

func parseSingleVCard(lines []string, defaultGroup string) []remoteContactRecord {
	var fn, structuredName, org, title, note, category string
	var emails []string
	var phones []string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		head := line[:colon]
		val := line[colon+1:]

		// Strip optional item group prefix like "item1.EMAIL"
		parts := strings.Split(head, ";")
		propName := strings.ToUpper(strings.TrimSpace(parts[0]))
		if dot := strings.LastIndexByte(propName, '.'); dot >= 0 {
			propName = propName[dot+1:]
		}

		var charsetName string
		isQP := false
		for _, param := range parts[1:] {
			kv := strings.SplitN(param, "=", 2)
			k := strings.ToUpper(strings.TrimSpace(kv[0]))
			v := ""
			if len(kv) == 2 {
				v = strings.ToUpper(strings.Trim(strings.TrimSpace(kv[1]), `"`))
			}
			if k == "ENCODING" && (v == "QUOTED-PRINTABLE" || v == "QP") {
				isQP = true
			} else if k == "QUOTED-PRINTABLE" {
				isQP = true
			} else if k == "CHARSET" {
				charsetName = v
			}
		}

		val = decodeVCardValue(val, isQP, charsetName)
		val = unescapeVCardText(val)

		switch propName {
		case "FN":
			if fn == "" && val != "" {
				fn = val
			}
		case "N":
			if structuredName == "" && val != "" {
				// N:Family;Given;Additional;Prefix;Suffix
				nParts := strings.Split(val, ";")
				var fam, giv string
				if len(nParts) > 0 {
					fam = strings.TrimSpace(nParts[0])
				}
				if len(nParts) > 1 {
					giv = strings.TrimSpace(nParts[1])
				}
				if fam != "" && giv != "" {
					if isASCIIString(fam) && isASCIIString(giv) {
						structuredName = giv + " " + fam
					} else {
						structuredName = fam + giv
					}
				} else if fam != "" {
					structuredName = fam
				} else if giv != "" {
					structuredName = giv
				}
			}
		case "EMAIL":
			if strings.TrimSpace(val) != "" {
				emails = append(emails, strings.TrimSpace(val))
			}
		case "ORG":
			if org == "" {
				org = strings.TrimSpace(strings.Trim(strings.ReplaceAll(val, ";", " "), " "))
			}
		case "TITLE":
			if title == "" {
				title = strings.TrimSpace(val)
			}
		case "TEL":
			if strings.TrimSpace(val) != "" && len(phones) < 2 {
				phones = append(phones, strings.TrimSpace(val))
			}
		case "NOTE":
			if note == "" {
				note = strings.TrimSpace(val)
			}
		case "CATEGORIES":
			if category == "" {
				cats := strings.Split(val, ",")
				if len(cats) > 0 {
					category = strings.TrimSpace(cats[0])
				}
			}
		}
	}

	if len(emails) == 0 {
		return nil
	}
	name := fn
	if name == "" {
		name = structuredName
	}
	group := category
	if group == "" && org != "" {
		group = org
	}
	if group == "" {
		group = defaultGroup
	}

	var noteParts []string
	if org != "" {
		noteParts = append(noteParts, org)
	}
	if title != "" {
		noteParts = append(noteParts, title)
	}
	if len(phones) > 0 {
		noteParts = append(noteParts, "电话: "+strings.Join(phones, ", "))
	}
	if note != "" {
		noteParts = append(noteParts, note)
	}
	notes := strings.Join(noteParts, " | ")

	out := make([]remoteContactRecord, 0, len(emails))
	for _, em := range emails {
		out = append(out, remoteContactRecord{
			Name:      name,
			Email:     em,
			GroupName: group,
			Notes:     notes,
		})
	}
	return out
}

func unfoldVCardLines(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	// Unfold soft line breaks for Quoted-Printable ("=\n") as well as standard RFC 6350 folding ("\n " / "\n\t")
	s = strings.ReplaceAll(s, "=\n", "")
	s = strings.ReplaceAll(s, "\n ", "")
	s = strings.ReplaceAll(s, "\n\t", "")
	return s
}

func decodeVCardValue(val string, isQP bool, charsetName string) string {
	var raw []byte
	if isQP {
		raw = decodeQuotedPrintableBytes(val)
	} else {
		raw = []byte(val)
	}

	var enc encoding.Encoding
	switch strings.ToLower(strings.TrimSpace(charsetName)) {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return string(raw)
	case "gb18030", "gb2312", "cp936":
		enc = simplifiedchinese.GB18030
	case "gbk":
		enc = simplifiedchinese.GBK
	case "big5":
		enc = traditionalchinese.Big5
	case "iso-8859-1", "latin1":
		enc = charmap.ISO8859_1
	case "windows-1252":
		enc = charmap.Windows1252
	}
	if enc == nil {
		return string(raw)
	}
	decoded, err := io.ReadAll(enc.NewDecoder().Reader(bytes.NewReader(raw)))
	if err != nil {
		return string(raw)
	}
	return string(decoded)
}

func decodeQuotedPrintableBytes(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '=' && i+2 < len(s) {
			hi := hexVal(s[i+1])
			lo := hexVal(s[i+2])
			if hi >= 0 && lo >= 0 {
				out = append(out, byte((hi<<4)|lo))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return out
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

func unescapeVCardText(s string) string {
	r := strings.NewReplacer(`\,`, `,`, `\;`, `;`, `\n`, " ", `\N`, " ", `\\`, `\`)
	return strings.TrimSpace(r.Replace(s))
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

func trimErrSnippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 220 {
		return s[:220] + "…"
	}
	return s
}

func compactDiagSnippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 360 {
		return s[:360] + "…"
	}
	return s
}
