package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
	"github.com/google/uuid"

	"webmail/internal/applog"
	"webmail/internal/crypto"
	"webmail/internal/db"
	"webmail/internal/oauth"
)

const (
	syncFetchChunkSize    = 50
	syncFetchChunkSize163 = 25 // Smaller batches for NetEase 163/qiye163 to reduce Fetch volume limit spikes
)

// ErrRateLimited indicates the remote IMAP server temporarily throttled FETCH/sync volume
// (e.g. NetEase 163 "NO FETCH Fetch volume limit exceed"). The syncer backs off and retries automatically.
var ErrRateLimited = errors.New("imap rate limited")

// IsRateLimitError checks whether an IMAP error represents a temporary provider traffic/volume limit.
func IsRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRateLimited) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "volume limit") ||
		strings.Contains(lower, "limit exceed") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "too many") ||
		strings.Contains(lower, "over quota") ||
		strings.Contains(lower, "bandwidth") ||
		strings.Contains(lower, "throttl")
}

// ClientService wraps IMAP & SMTP operations using the shared store, vault, and OAuth manager.
type ClientService struct {
	Store        *db.Store
	Vault        *crypto.Vault
	OAuth        *oauth.Manager
	RemoteImages *RemoteImageService

	reconcileMu     sync.Mutex
	reconciledCount map[string]uint32 // "accountID:folderID" -> server NumMessages already reconciled

	// Optional overrides for unit-testing remote contacts synchronization
	ContactsHTTPClient    *http.Client
	GooglePeopleBaseURL   string
	MicrosoftGraphBaseURL string
	GraphTokenOverride    string
}

// ConnectIMAP establishes an authenticated IMAP connection for an account.
// It uses ctx-aware dialing and binds ctx cancellation directly to the TCP socket deadline
// so no IMAP command (Dial, Greeting, Capability, Login, ID, List, Select, Logout) can ever hang indefinitely.
func (s *ClientService) ConnectIMAP(ctx context.Context, acc *db.Account) (*imapclient.Client, error) {
	return s.connectIMAPWithDebug(ctx, acc, nil)
}

// isTransientOutlookIMAPAuthErr detects Microsoft Exchange Online / Outlook.com backend proxy
// routing glitches ("NO User is authenticated but not connected.") where opening a fresh
// TCP/TLS connection usually lands on a healthy backend IMAP node.
func isTransientOutlookIMAPAuthErr(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "user is authenticated but not connected") ||
		strings.Contains(lower, "backendauthenticate") ||
		strings.Contains(lower, "temporarily unavailable") ||
		strings.Contains(lower, "server unavailable")
}

func (s *ClientService) connectIMAPWithDebug(ctx context.Context, acc *db.Account, debugWriter io.Writer) (*imapclient.Client, error) {
	maxAttempts := 1
	if acc.AuthMethod == "oauth2" {
		maxAttempts = 3
	}
	retryBackoffs := []time.Duration{1200 * time.Millisecond, 2500 * time.Millisecond}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		// On the final retry for Outlook, force-refresh the single-resource mail token in case
		// the cached access token had stale/mismatched backend state.
		forceRefresh := attempt == maxAttempts && attempt > 1 && acc.Provider == "outlook"
		c, err := s.connectIMAPOnce(ctx, acc, debugWriter, forceRefresh)
		if err == nil {
			return c, nil
		}
		lastErr = err
		if attempt >= maxAttempts || ctx.Err() != nil || !isTransientOutlookIMAPAuthErr(err) {
			if acc.Provider == "outlook" && isTransientOutlookIMAPAuthErr(err) && ctx.Err() == nil {
				return nil, fmt.Errorf("%w（请检查：① 网页版 Outlook.com「设置 → 邮件 → 转发和 IMAP」已开启“允许设备和应用使用 IMAP”；② 重新授权时登录的微软主账号与 %s 一致，未误选其他账号或非主别名）", err, acc.Email)
			}
			return nil, err
		}
		wait := retryBackoffs[min(attempt-1, len(retryBackoffs)-1)]
		applog.Warn("imap",
			fmt.Sprintf("IMAP 后端节点临时断开 (%s)，%s 后更换连接重试 (%d/%d)", acc.Email, wait, attempt+1, maxAttempts),
			err.Error())
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, err
		}
	}
	return nil, lastErr
}

func (s *ClientService) connectIMAPOnce(ctx context.Context, acc *db.Account, debugWriter io.Writer, forceRefreshToken bool) (*imapclient.Client, error) {
	addr := fmt.Sprintf("%s:%d", acc.IMAPHost, acc.IMAPPort)
	tlsCfg := &tls.Config{ServerName: acc.IMAPHost, MinVersion: tls.VersionTLS12}
	netDialer := &net.Dialer{
		Timeout:   12 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	opts := &imapclient.Options{
		TLSConfig:   tlsCfg,
		DebugWriter: debugWriter,
		WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
	}

	var conn net.Conn
	var c *imapclient.Client
	var err error

	if strings.EqualFold(acc.IMAPSecurity, "starttls") {
		conn, err = netDialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("连接 IMAP 服务器 %s 失败: %w", addr, err)
		}
		stopCancel := context.AfterFunc(ctx, func() {
			_ = conn.SetDeadline(time.Now())
			_ = conn.Close()
		})
		c, err = imapclient.NewStartTLS(conn, opts)
		if err != nil {
			stopCancel()
			_ = conn.Close()
			if ctx.Err() != nil {
				return nil, fmt.Errorf("STARTTLS 握手超时 (%s): %w", addr, ctx.Err())
			}
			return nil, fmt.Errorf("STARTTLS 连接 IMAP 服务器 %s 失败: %w", addr, err)
		}
	} else {
		tlsDialer := &tls.Dialer{
			NetDialer: netDialer,
			Config:    tlsCfg,
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("TLS 连接 IMAP 服务器 %s 超时（请检查服务器网络或代理配置）", addr)
			}
			return nil, fmt.Errorf("TLS 连接 IMAP 服务器 %s 失败: %w", addr, err)
		}
		context.AfterFunc(ctx, func() {
			_ = conn.SetDeadline(time.Now())
			_ = conn.Close()
		})
		c = imapclient.New(conn, opts)
	}

	// Strictly wait for server "* OK" greeting and initial CAPABILITY exchange before sending LOGIN.
	// Servers like QQ Mail (imap.qq.com) reject or silently stall on pipelined commands sent before greeting completes.
	if err := c.WaitGreeting(); err != nil {
		_ = c.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("等待 IMAP 服务器问候语超时 (%s)", addr)
		}
		return nil, fmt.Errorf("IMAP 服务器问候失败 (%s): %w", addr, err)
	}
	_ = c.Caps()

	// Authenticate
	if acc.AuthMethod == "oauth2" {
		var token string
		if forceRefreshToken {
			token, err = s.OAuth.ForceRefreshAccessToken(ctx, acc)
			if err != nil {
				// Fall back to existing token if forced refresh fails transiently
				token, err = s.OAuth.EnsureAccessToken(ctx, acc)
			}
		} else {
			token, err = s.OAuth.EnsureAccessToken(ctx, acc)
		}
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		if err := c.Authenticate(oauth.NewXOAuth2Client(acc.Username, token)); err != nil {
			_ = c.Close()
			if ctx.Err() != nil {
				return nil, fmt.Errorf("IMAP XOAUTH2 认证超时 (%s)", addr)
			}
			return nil, fmt.Errorf("IMAP XOAUTH2 认证失败: %w", err)
		}
	} else {
		pass, err := s.Vault.Decrypt(acc.PasswordEnc)
		if err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("解密邮箱密码失败: %w", err)
		}
		if err := c.Login(acc.Username, pass).Wait(); err != nil {
			_ = c.Close()
			if ctx.Err() != nil {
				return nil, fmt.Errorf("IMAP 登录响应超时 (%s)", addr)
			}
			return nil, fmt.Errorf("IMAP 登录失败（请检查邮箱账号与 16 位客户端授权码是否正确，且已开启 IMAP 服务）: %w", err)
		}
	}

	// Send RFC 2971 IMAP ID only for providers that require it (NetEase 163/126/qiye163).
	// Avoid unnecessary ID roundtrips on QQ/Gmail/Outlook which can stall on some servers.
	if acc.RequiresIMAPID {
		_, _ = c.ID(&imap.IDData{
			Name:    "WebMail",
			Version: "1.0.0",
			Vendor:  "WebMail",
			Address: acc.Email,
		}).Wait()
	}

	return c, nil
}

// redactedIMAPTrace captures bounded IMAP wire logs while scrubbing credentials.
type redactedIMAPTrace struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (t *redactedIMAPTrace) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buf.Len() < 4096 {
		line := string(p)
		upper := strings.ToUpper(line)
		if strings.Contains(upper, " LOGIN ") {
			line = "[redacted LOGIN command]\r\n"
		} else if strings.Contains(upper, " AUTHENTICATE ") {
			line = "[redacted AUTHENTICATE command]\r\n"
		}
		t.buf.WriteString(line)
	}
	return len(p), nil
}

func (t *redactedIMAPTrace) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(t.buf.String())
	if len(s) > 1000 {
		s = s[len(s)-1000:]
	}
	return strings.ReplaceAll(s, "\r\n", " | ")
}

// safeCloseIMAP attempts a quick LOGOUT without ever blocking indefinitely if the server drops the connection.
func safeCloseIMAP(c *imapclient.Client) {
	if c == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Logout().Wait()
	}()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
	}
	_ = c.Close()
}

// TestConnection verifies IMAP login (and mailbox listing) for a candidate account.
// For Outlook OAuth2 accounts blocked on Exchange IMAP4, it automatically verifies Microsoft Graph Mail API.
func (s *ClientService) TestConnection(ctx context.Context, acc *db.Account) error {
	if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && acc.ID != "" && s.Store.AccountUsesGraphMail(acc.ID) {
		applog.Info("imap", fmt.Sprintf("通过 Microsoft Graph Mail API 验证连接: %s", acc.Email))
		return s.TestGraphMailConnection(ctx, acc)
	}
	applog.Info("imap", fmt.Sprintf("开始验证 IMAP 连接: %s (%s:%d)", acc.Email, acc.IMAPHost, acc.IMAPPort))
	trace := &redactedIMAPTrace{}
	c, err := s.connectIMAPWithDebug(ctx, acc, trace)
	if err != nil {
		if wire := trace.String(); wire != "" {
			applog.Warn("imap", "IMAP 握手诊断记录: "+acc.Email, wire)
		}
		if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && isTransientOutlookIMAPAuthErr(err) {
			applog.Info("imap", "Outlook IMAP 被微软拒绝，自动尝试 Microsoft Graph Mail API 兜底连接: "+acc.Email)
			if graphErr := s.TestGraphMailConnection(ctx, acc); graphErr == nil {
				applog.Info("imap", "Microsoft Graph Mail API 连接验证成功: "+acc.Email)
				return nil
			} else {
				return fmt.Errorf("微软 IMAP 被拒，自动切换 Microsoft Graph 兜底失败（请对此账号点击「重新授权」授予邮件读写权限 Mail.ReadWrite / Mail.Send）: %w", graphErr)
			}
		}
		return err
	}
	defer safeCloseIMAP(c)

	// Verify we can list mailboxes (163 rejects SELECT without ID, so also test INBOX select)
	if _, err := c.List("", "*", nil).Collect(); err != nil {
		if wire := trace.String(); wire != "" {
			applog.Warn("imap", "IMAP LIST 诊断记录: "+acc.Email, wire)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("获取文件夹列表 (LIST) 超时 (%s)", acc.IMAPHost)
		}
		return fmt.Errorf("获取文件夹列表失败: %w", err)
	}
	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		if wire := trace.String(); wire != "" {
			applog.Warn("imap", "IMAP SELECT 诊断记录: "+acc.Email, wire)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("打开收件箱 (INBOX) 超时 (%s)", acc.IMAPHost)
		}
		return fmt.Errorf("打开收件箱 (INBOX) 失败: %w", err)
	}
	return nil
}

// SyncAccount syncs folder list and all missing historical/new messages for a single account.
// If onProgress is non-nil, it is invoked after each fetched batch so the UI updates live.
func (s *ClientService) SyncAccount(ctx context.Context, acc *db.Account, onProgress func(fetched int)) (int, error) {
	// If this Outlook account already uses Microsoft Graph Mail API, sync directly over HTTPS
	// without wasting retries on blocked Exchange IMAP4 proxy nodes.
	if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && s.Store.AccountUsesGraphMail(acc.ID) {
		n, err := s.SyncAccountViaGraph(ctx, acc, onProgress)
		if err != nil && !IsRateLimitError(err) {
			_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, err.Error())
		}
		return n, err
	}

	c, err := s.ConnectIMAP(ctx, acc)
	if err != nil {
		// Automatic Microsoft Graph Mail API fallback for Outlook OAuth2 accounts when Exchange IMAP4
		// rejects session binding ("NO User is authenticated but not connected.") and no IMAP folders exist yet.
		if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && isTransientOutlookIMAPAuthErr(err) {
			existingFolders, _ := s.Store.ListFolders(acc.ID)
			if len(existingFolders) == 0 {
				applog.Warn("sync", fmt.Sprintf("Outlook IMAP 被微软后端拒绝 (%s)，自动切换 Microsoft Graph Mail API 同步", acc.Email), err.Error())
				n, graphErr := s.SyncAccountViaGraph(ctx, acc, onProgress)
				if graphErr == nil {
					applog.Info("sync", fmt.Sprintf("已自动通过 Microsoft Graph Mail API 完成 %s 同步（拉取 %d 封）", acc.Email, n))
					return n, nil
				}
				if IsRateLimitError(graphErr) {
					return n, graphErr
				}
				fallbackErr := fmt.Errorf("微软 IMAP 被拒且尚未授予 Graph 邮件权限：请点击此账号「重新授权」授予 Mail.ReadWrite / Mail.Send 权限，即可自动绕过微软 IMAP 限制（详情: %v）", graphErr)
				_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, fallbackErr.Error())
				return 0, fallbackErr
			}
		}
		_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, err.Error())
		return 0, err
	}
	defer safeCloseIMAP(c)

	// Immediately clear any stale error banner once IMAP login succeeds so a recovering account
	// does not continue displaying a red error badge while backfilling messages.
	if acc.LastError != "" {
		_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, "")
		acc.LastError = ""
		if onProgress != nil {
			onProgress(0)
		}
	}

	// 1. Discover & upsert folders using standard RFC 3501 LIST "" "*"
	// (Note: Exchange Online / Outlook rejects RFC 5819 LIST-STATUS RETURN options with BAD Command Argument Error. 12)
	mailboxes, err := c.List("", "*", nil).Collect()
	if err != nil {
		_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, err.Error())
		return 0, fmt.Errorf("列出文件夹失败: %w", err)
	}

	var syncedFolders []*db.Folder
	for _, mb := range mailboxes {
		if slices.Contains(mb.Attrs, imap.MailboxAttrNoSelect) {
			continue
		}
		role, displayName, sortOrder := classifyFolder(mb.Mailbox, mb.Attrs)
		f, err := s.Store.UpsertFolder(&db.Folder{
			ID:          uuid.NewString(),
			AccountID:   acc.ID,
			RemoteName:  mb.Mailbox,
			DisplayName: displayName,
			Role:        role,
			Delimiter:   string(mb.Delim),
			SortOrder:   sortOrder,
		})
		if err != nil {
			continue
		}
		syncedFolders = append(syncedFolders, f)
	}

	// Sort folders so INBOX syncs first, then Sent, Drafts, Trash, Junk, custom
	slices.SortFunc(syncedFolders, func(a, b *db.Folder) int {
		if a.SortOrder != b.SortOrder {
			return a.SortOrder - b.SortOrder
		}
		return strings.Compare(a.DisplayName, b.DisplayName)
	})

	newCount := 0
	for _, folder := range syncedFolders {
		if ctx.Err() != nil {
			break
		}
		// Skip Gmail's "All Mail" duplicate folder to avoid doubling storage; keep Inbox/Sent/Drafts/Trash/Junk/Custom
		if folder.Role == "all" {
			continue
		}
		n, err := s.syncFolder(ctx, c, acc, folder, onProgress)
		newCount += n
		if err != nil {
			if IsRateLimitError(err) {
				// Stop hitting remaining folders immediately so the provider's quota cooldown recovers faster.
				msg := fmt.Sprintf("触发服务器临时下载流量限制（%v），已保存进度，将自动稍后重试", err)
				applog.Warn("sync", fmt.Sprintf("暂停同步 %s（限流退避）", acc.Email), msg)
				_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, msg)
				return newCount, fmt.Errorf("%w: %v", ErrRateLimited, err)
			}
			// Don't abort entire account if one minor folder fails, but log it for visibility
			applog.Warn("sync", fmt.Sprintf("跳过文件夹 %s (%s)", folder.RemoteName, acc.Email), err.Error())
			continue
		}
	}

	now := time.Now().UTC()
	_ = s.Store.UpdateAccountSyncStatus(acc.ID, &now, "")
	return newCount, nil
}

func (s *ClientService) alreadyReconciledAt(accountID, folderID string, serverCount uint32) bool {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	if s.reconciledCount == nil {
		return false
	}
	prev, ok := s.reconciledCount[accountID+":"+folderID]
	return ok && prev == serverCount
}

func (s *ClientService) markReconciledAt(accountID, folderID string, serverCount uint32) {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	if s.reconciledCount == nil {
		s.reconciledCount = make(map[string]uint32)
	}
	s.reconciledCount[accountID+":"+folderID] = serverCount
}

func (s *ClientService) syncFolder(
	ctx context.Context,
	c *imapclient.Client,
	acc *db.Account,
	folder *db.Folder,
	onProgress func(fetched int),
) (int, error) {
	sel, err := c.Select(folder.RemoteName, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return 0, err
	}
	if sel.NumMessages == 0 {
		_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, sel.UIDValidity, 0, true)
		_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
		return 0, nil
	}

	lastUID := folder.LastUID
	historySynced := folder.HistorySynced
	if folder.UIDValidity != 0 && folder.UIDValidity != sel.UIDValidity {
		lastUID = 0
		historySynced = false
	}

	// Automatic background reconciliation: if SELECT reports more messages on the server than we
	// have locally, switch to full UID diff mode once for this server count to download any missed
	// historical emails (e.g. after earlier rate-limits or partial fetches) without user action.
	reconciling := false
	if historySynced && int(sel.NumMessages) > folder.TotalCount && !s.alreadyReconciledAt(acc.ID, folder.ID, sel.NumMessages) {
		historySynced = false
		reconciling = true
		applog.Info("sync",
			fmt.Sprintf("检测到文件夹 %s (%s) 本地 %d 封少于服务器 %d 封，自动补全缺失邮件",
				folder.DisplayName, acc.Email, folder.TotalCount, sel.NumMessages))
	}

	var uidsToFetch []imap.UID
	maxUID := lastUID

	if !historySynced {
		// Full history backfill mode: discover all server UIDs and download every missing email
		// newest-first in chunks so the user immediately sees recent mail while history backfills.
		allServerUIDs, err := s.listAllFolderUIDs(c, sel.NumMessages)
		if err != nil {
			return 0, err
		}
		existingUIDs, err := s.Store.ListFolderUIDs(acc.ID, folder.ID)
		if err != nil {
			return 0, err
		}
		for _, uid := range allServerUIDs {
			u := uint32(uid)
			if u == 0 {
				continue
			}
			if u > maxUID {
				maxUID = u
			}
			if _, exists := existingUIDs[u]; !exists {
				uidsToFetch = append(uidsToFetch, uid)
			}
		}
		// Sort descending so newest messages are downloaded and displayed first
		slices.SortFunc(uidsToFetch, func(a, b imap.UID) int {
			if a > b {
				return -1
			}
			if a < b {
				return 1
			}
			return 0
		})
	} else {
		// Incremental mode: only fetch messages newer than lastUID
		var uidRange imap.UIDSet
		uidRange.AddRange(imap.UID(lastUID+1), 0) // 0 means * (max UID)
		searchData, err := c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{uidRange}}, nil).Wait()
		if err != nil {
			return 0, err
		}
		for _, uid := range searchData.AllUIDs() {
			u := uint32(uid)
			if u > lastUID {
				uidsToFetch = append(uidsToFetch, uid)
				if u > maxUID {
					maxUID = u
				}
			}
		}
		slices.SortFunc(uidsToFetch, func(a, b imap.UID) int {
			if a > b {
				return -1
			}
			if a < b {
				return 1
			}
			return 0
		})
	}

	if len(uidsToFetch) == 0 {
		_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, sel.UIDValidity, maxUID, true)
		_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
		s.markReconciledAt(acc.ID, folder.ID, sel.NumMessages)
		return 0, nil
	}

	attDir, err := s.Store.AccountAttachmentsDir(acc.ID)
	if err != nil {
		return 0, err
	}

	chunkSize := syncFetchChunkSize
	isNetEase := acc.Provider == "163" || acc.Provider == "qiye163"
	if isNetEase {
		chunkSize = syncFetchChunkSize163
	}

	if !historySynced && len(uidsToFetch) > chunkSize {
		applog.Info("sync", fmt.Sprintf("开始全量回填文件夹 %s (%s)，待下载 %d 封历史邮件", folder.DisplayName, acc.Email, len(uidsToFetch)))
	}

	fetchedCount := 0
	completedAll := true
	seenMaxUID := lastUID

	for start := 0; start < len(uidsToFetch); start += chunkSize {
		if ctx.Err() != nil {
			completedAll = false
			break
		}
		end := start + chunkSize
		if end > len(uidsToFetch) {
			end = len(uidsToFetch)
		}
		chunk := uidsToFetch[start:end]
		chunkFetched, chunkMaxUID, err := s.fetchUIDChunk(c, acc, folder, attDir, chunk)
		if err != nil {
			completedAll = false
			// Save partial progress so the next sync resumes cleanly without re-downloading
			_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, sel.UIDValidity, seenMaxUID, false)
			_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
			return fetchedCount, err
		}
		fetchedCount += chunkFetched
		if chunkMaxUID > seenMaxUID {
			seenMaxUID = chunkMaxUID
		}

		_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, sel.UIDValidity, seenMaxUID, false)
		_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
		if onProgress != nil && chunkFetched > 0 {
			onProgress(chunkFetched)
		}

		// Gentle pacing between batches for NetEase 163 to reduce Fetch volume limit triggers
		if isNetEase && end < len(uidsToFetch) {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				completedAll = false
			}
		}
	}

	finalMaxUID := seenMaxUID
	if completedAll && maxUID > finalMaxUID {
		finalMaxUID = maxUID
	}
	_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, sel.UIDValidity, finalMaxUID, completedAll)
	_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
	if completedAll && (reconciling || !historySynced) {
		s.markReconciledAt(acc.ID, folder.ID, sel.NumMessages)
	}
	return fetchedCount, nil
}

func (s *ClientService) listAllFolderUIDs(c *imapclient.Client, numMessages uint32) ([]imap.UID, error) {
	if searchData, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait(); err == nil {
		return searchData.AllUIDs(), nil
	}
	// Fallback to sequence-number UID fetch if server rejects UID SEARCH ALL
	var seqSet imap.SeqSet
	seqSet.AddRange(1, numMessages)
	msgs, err := c.Fetch(seqSet, &imap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return nil, err
	}
	out := make([]imap.UID, 0, len(msgs))
	for _, m := range msgs {
		if m.UID != 0 {
			out = append(out, m.UID)
		}
	}
	return out, nil
}

func (s *ClientService) fetchUIDChunk(
	c *imapclient.Client,
	acc *db.Account,
	folder *db.Folder,
	attDir string,
	uids []imap.UID,
) (int, uint32, error) {
	var fetchUIDSet imap.UIDSet
	for _, uid := range uids {
		fetchUIDSet.AddNum(uid)
	}

	bodySection := &imap.FetchItemBodySection{Peek: true}
	fetchCmd := c.Fetch(fetchUIDSet, &imap.FetchOptions{
		UID:         true,
		Flags:       true,
		BodySection: []*imap.FetchItemBodySection{bodySection},
	})

	fetchedCount := 0
	var maxUID uint32

	for {
		msg := fetchCmd.Next()
		if msg == nil {
			break
		}
		buf, err := msg.Collect()
		if err != nil {
			continue
		}
		rawBody := buf.FindBodySection(bodySection)
		if len(rawBody) == 0 {
			continue
		}

		detail, err := ParseRawMessage(rawBody, attDir, acc.ID, folder.ID, uint32(buf.UID))
		if err != nil {
			continue
		}
		for _, fl := range buf.Flags {
			switch fl {
			case imap.FlagSeen:
				detail.IsSeen = true
			case imap.FlagFlagged:
				detail.IsFlagged = true
			case imap.FlagAnswered:
				detail.IsAnswered = true
			case imap.FlagDraft:
				detail.IsDraft = true
			}
		}

		if err := s.Store.UpsertMessage(detail); err == nil {
			fetchedCount++
			if uint32(buf.UID) > maxUID {
				maxUID = uint32(buf.UID)
			}
			// Auto-download remote images locally into account's directory if image host or sender domain is whitelisted
			if s.RemoteImages != nil && detail.BodyHTML != "" {
				s.RemoteImages.EnqueueAutoDownloadForMessage(acc.ID, detail.BodyHTML, detail.FromEmail)
			}
		}
	}
	if err := fetchCmd.Close(); err != nil {
		return fetchedCount, maxUID, err
	}
	return fetchedCount, maxUID, nil
}

// SetRemoteFlags syncs \Seen or \Flagged changes back to the IMAP server (or Microsoft Graph).
func (s *ClientService) SetRemoteFlags(ctx context.Context, acc *db.Account, folder *db.Folder, uid uint32, isSeen, isFlagged *bool) error {
	return s.SetRemoteFlagsBatch(ctx, acc, folder, []uint32{uid}, isSeen, isFlagged)
}

// SetRemoteFlagsBatch syncs \Seen or \Flagged changes for multiple UIDs in a single folder
// using one IMAP connection (or batched Microsoft Graph calls).
func (s *ClientService) SetRemoteFlagsBatch(ctx context.Context, acc *db.Account, folder *db.Folder, uids []uint32, isSeen, isFlagged *bool) error {
	if len(uids) == 0 {
		return nil
	}
	if isGraphFolder(folder) {
		var firstErr error
		for _, uid := range uids {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := s.SetGraphMessageFlags(ctx, acc, folder, uid, isSeen, isFlagged); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}
	c, err := s.ConnectIMAP(ctx, acc)
	if err != nil {
		return err
	}
	defer safeCloseIMAP(c)

	if _, err := c.Select(folder.RemoteName, nil).Wait(); err != nil {
		return err
	}

	const batchSize = 200
	for start := 0; start < len(uids); start += batchSize {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := start + batchSize
		if end > len(uids) {
			end = len(uids)
		}
		var uidSet imap.UIDSet
		for _, uid := range uids[start:end] {
			if uid != 0 {
				uidSet.AddNum(imap.UID(uid))
			}
		}
		if len(uidSet) == 0 {
			continue
		}
		if isSeen != nil {
			op := imap.StoreFlagsDel
			if *isSeen {
				op = imap.StoreFlagsAdd
			}
			if err := c.Store(uidSet, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
				return err
			}
		}
		if isFlagged != nil {
			op := imap.StoreFlagsDel
			if *isFlagged {
				op = imap.StoreFlagsAdd
			}
			if err := c.Store(uidSet, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close(); err != nil {
				return err
			}
		}
	}
	return nil
}

// MoveRemoteMessage moves a message between folders on the IMAP server (or Microsoft Graph).
func (s *ClientService) MoveRemoteMessage(ctx context.Context, acc *db.Account, srcFolder, dstFolder *db.Folder, uid uint32) error {
	if isGraphFolder(srcFolder) && isGraphFolder(dstFolder) {
		return s.MoveGraphMessage(ctx, acc, srcFolder, dstFolder, uid)
	}
	c, err := s.ConnectIMAP(ctx, acc)
	if err != nil {
		return err
	}
	defer safeCloseIMAP(c)

	if _, err := c.Select(srcFolder.RemoteName, nil).Wait(); err != nil {
		return err
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	// Try IMAP MOVE first; fallback to COPY + \Deleted + EXPUNGE
	if _, err := c.Move(uidSet, dstFolder.RemoteName).Wait(); err != nil {
		if _, copyErr := c.Copy(uidSet, dstFolder.RemoteName).Wait(); copyErr != nil {
			return copyErr
		}
		_ = c.Store(uidSet, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
		_ = c.Expunge().Close()
	}
	return nil
}

// DeleteRemoteMessage deletes a message permanently from the IMAP folder (or Microsoft Graph).
func (s *ClientService) DeleteRemoteMessage(ctx context.Context, acc *db.Account, folder *db.Folder, uid uint32) error {
	if isGraphFolder(folder) {
		return s.DeleteGraphMessage(ctx, acc, folder, uid)
	}
	c, err := s.ConnectIMAP(ctx, acc)
	if err != nil {
		return err
	}
	defer safeCloseIMAP(c)

	if _, err := c.Select(folder.RemoteName, nil).Wait(); err != nil {
		return err
	}

	var uidSet imap.UIDSet
	uidSet.AddNum(imap.UID(uid))

	if err := c.Store(uidSet, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return err
	}
	return c.Expunge().Close()
}

// AppendToSent appends a sent raw RFC 5322 message to the account's Sent folder.
func (s *ClientService) AppendToSent(ctx context.Context, acc *db.Account, raw []byte) error {
	sentFolder, err := s.Store.GetFolderByRole(acc.ID, "sent")
	if err != nil || sentFolder == nil {
		return nil
	}
	c, err := s.ConnectIMAP(ctx, acc)
	if err != nil {
		return err
	}
	defer safeCloseIMAP(c)

	appendCmd := c.Append(sentFolder.RemoteName, int64(len(raw)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagSeen},
		Time:  time.Now(),
	})
	if _, err := appendCmd.Write(raw); err != nil {
		return err
	}
	if err := appendCmd.Close(); err != nil {
		return err
	}
	_, err = appendCmd.Wait()
	return err
}

func classifyFolder(remoteName string, attrs []imap.MailboxAttr) (role, displayName string, sortOrder int) {
	upper := strings.ToUpper(remoteName)
	lower := strings.ToLower(remoteName)

	// 1. Check standard IMAP SPECIAL-USE attributes first
	for _, attr := range attrs {
		switch attr {
		case imap.MailboxAttrSent:
			return "sent", "已发送", 20
		case imap.MailboxAttrDrafts:
			return "drafts", "草稿箱", 30
		case imap.MailboxAttrTrash:
			return "trash", "已删除", 40
		case imap.MailboxAttrJunk:
			return "junk", "垃圾邮件", 50
		case imap.MailboxAttrArchive:
			return "archive", "归档", 60
		case imap.MailboxAttrAll:
			return "all", "所有邮件", 70
		}
	}

	// 2. Name-based fallback for QQ / 163 / Outlook / Gmail
	switch {
	case upper == "INBOX":
		return "inbox", "收件箱", 10
	case strings.Contains(lower, "sent") || remoteName == "已发送":
		return "sent", "已发送", 20
	case strings.Contains(lower, "draft") || remoteName == "草稿箱" || remoteName == "草稿":
		return "drafts", "草稿箱", 30
	case strings.Contains(lower, "trash") || strings.Contains(lower, "deleted") || remoteName == "已删除" || remoteName == "废纸篓":
		return "trash", "已删除", 40
	case strings.Contains(lower, "junk") || strings.Contains(lower, "spam") || remoteName == "垃圾邮件" || remoteName == "广告邮件":
		return "junk", "垃圾邮件", 50
	case strings.Contains(lower, "archive") || remoteName == "归档":
		return "archive", "归档", 60
	case strings.Contains(lower, "all mail"):
		return "all", "所有邮件", 70
	default:
		// Strip Gmail prefix for readability
		clean := strings.TrimPrefix(remoteName, "[Gmail]/")
		return "custom", clean, 100
	}
}
