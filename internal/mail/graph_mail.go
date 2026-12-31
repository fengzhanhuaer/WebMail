package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"webmail/internal/applog"
	"webmail/internal/db"
)

const (
	graphFolderPrefix   = "graph:"
	graphMailPageSize   = 50
	graphMailMaxPages   = 400
	graphMailBatchFlush = 15
)

var (
	graphMailReadWriteScopes = []string{
		"https://graph.microsoft.com/Mail.ReadWrite",
		"https://graph.microsoft.com/Mail.Send",
	}
	graphMailReadOnlyFallbackScopes = []string{
		"https://graph.microsoft.com/Mail.ReadWrite",
	}
	graphMailSendScopes = []string{
		"https://graph.microsoft.com/Mail.Send",
	}
)

// isGraphFolder reports whether a folder was synced via Microsoft Graph Mail API.
func isGraphFolder(f *db.Folder) bool {
	return f != nil && strings.HasPrefix(f.RemoteName, graphFolderPrefix)
}

func (s *ClientService) graphHTTPClient() *http.Client {
	if s.ContactsHTTPClient != nil {
		return s.ContactsHTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (s *ClientService) graphBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.MicrosoftGraphBaseURL), "/")
	if base == "" {
		base = "https://graph.microsoft.com"
	}
	return base
}

func (s *ClientService) graphMailToken(ctx context.Context, acc *db.Account, forSend bool) (string, error) {
	if s.GraphTokenOverride != "" {
		return s.GraphTokenOverride, nil
	}
	if s.OAuth == nil {
		return "", errors.New("OAuth 管理器未初始化")
	}
	if forSend {
		tok, err := s.OAuth.EnsureGraphAccessToken(ctx, acc, graphMailSendScopes...)
		if err == nil {
			return tok, nil
		}
		return s.OAuth.EnsureGraphAccessToken(ctx, acc, graphMailReadWriteScopes...)
	}
	tok, err := s.OAuth.EnsureGraphAccessToken(ctx, acc, graphMailReadWriteScopes...)
	if err != nil {
		if tok2, err2 := s.OAuth.EnsureGraphAccessToken(ctx, acc, graphMailReadOnlyFallbackScopes...); err2 == nil {
			return tok2, nil
		}
		return "", err
	}
	return tok, nil
}

func (s *ClientService) graphDoRequest(ctx context.Context, method, targetURL, token, contentType string, body io.Reader) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.graphHTTPClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	// Cap MIME / JSON reads at 64 MiB
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return data, resp.StatusCode, nil
}

func parseGraphAPIError(status int, body []byte) error {
	var errResp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &errResp)
	if errResp.Error.Code != "" || errResp.Error.Message != "" {
		return fmt.Errorf("Microsoft Graph HTTP %d (%s): %s", status, errResp.Error.Code, errResp.Error.Message)
	}
	return fmt.Errorf("Microsoft Graph HTTP %d", status)
}

// TestGraphMailConnection verifies that Microsoft Graph Mail API is accessible for an Outlook account.
func (s *ClientService) TestGraphMailConnection(ctx context.Context, acc *db.Account) error {
	token, err := s.graphMailToken(ctx, acc, false)
	if err != nil {
		return err
	}
	endpoint := s.graphBaseURL() + "/v1.0/me/mailFolders/inbox?$select=id,displayName,totalItemCount"
	body, status, err := s.graphDoRequest(ctx, http.MethodGet, endpoint, token, "", nil)
	if err != nil {
		return fmt.Errorf("连接 Microsoft Graph Mail API 失败: %w", err)
	}
	if status < 200 || status >= 300 {
		return parseGraphAPIError(status, body)
	}
	return nil
}

type graphMailFolder struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	TotalItemCount   int    `json:"totalItemCount"`
	UnreadItemCount  int    `json:"unreadItemCount"`
	ChildFolderCount int    `json:"childFolderCount"`
	IsHidden         bool   `json:"isHidden"`
}

func (s *ClientService) resolveGraphWellKnownFolders(ctx context.Context, token string) map[string]string {
	wellKnown := []string{"inbox", "sentitems", "drafts", "deleteditems", "junkemail", "archive"}
	out := make(map[string]string, len(wellKnown))
	base := s.graphBaseURL()
	for _, wk := range wellKnown {
		if ctx.Err() != nil {
			break
		}
		endpoint := fmt.Sprintf("%s/v1.0/me/mailFolders/%s?$select=id", base, wk)
		body, status, err := s.graphDoRequest(ctx, http.MethodGet, endpoint, token, "", nil)
		if err != nil || status < 200 || status >= 300 {
			continue
		}
		var res struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(body, &res) == nil && res.ID != "" {
			out[res.ID] = wk
		}
	}
	return out
}

func classifyGraphFolder(gf graphMailFolder, wellKnownRole string) (role, displayName string, sortOrder int) {
	switch wellKnownRole {
	case "inbox":
		return "inbox", "收件箱", 10
	case "sentitems":
		return "sent", "已发送", 20
	case "drafts":
		return "drafts", "草稿箱", 30
	case "deleteditems":
		return "trash", "已删除", 40
	case "junkemail":
		return "junk", "垃圾邮件", 50
	case "archive":
		return "archive", "归档", 60
	}
	return classifyFolder(gf.DisplayName, nil)
}

func (s *ClientService) listGraphMailFolders(ctx context.Context, token string) ([]graphMailFolder, error) {
	var all []graphMailFolder
	seen := make(map[string]struct{})

	fetchTree := func(startURL string, depth int) error {
		nextURL := startURL
		for page := 0; page < 20 && nextURL != ""; page++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			body, status, err := s.graphDoRequest(ctx, http.MethodGet, nextURL, token, "", nil)
			if err != nil {
				return err
			}
			if status < 200 || status >= 300 {
				return parseGraphAPIError(status, body)
			}
			var pageResp struct {
				Value    []graphMailFolder `json:"value"`
				NextLink string            `json:"@odata.nextLink"`
			}
			if err := json.Unmarshal(body, &pageResp); err != nil {
				return fmt.Errorf("解析 Graph 文件夹列表失败: %w", err)
			}
			for _, gf := range pageResp.Value {
				if gf.ID == "" || gf.IsHidden {
					continue
				}
				if _, dup := seen[gf.ID]; dup {
					continue
				}
				seen[gf.ID] = struct{}{}
				all = append(all, gf)
			}
			nextURL = pageResp.NextLink
		}
		return nil
	}

	rootURL := s.graphBaseURL() + "/v1.0/me/mailFolders?$top=100&$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount,isHidden"
	if err := fetchTree(rootURL, 0); err != nil {
		return nil, err
	}

	// Fetch 1 level of visible child folders for custom folder trees
	parents := append([]graphMailFolder{}, all...)
	for _, p := range parents {
		if p.ChildFolderCount <= 0 || ctx.Err() != nil {
			continue
		}
		childURL := fmt.Sprintf("%s/v1.0/me/mailFolders/%s/childFolders?$top=100&$select=id,displayName,totalItemCount,unreadItemCount,childFolderCount,isHidden",
			s.graphBaseURL(), url.PathEscape(p.ID))
		_ = fetchTree(childURL, 1)
	}
	return all, nil
}

func allocGraphUID(graphID string, byUID map[uint32]string, existingUIDs map[uint32]struct{}) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(graphID))
	uid := h.Sum32()
	if uid == 0 {
		uid = 1
	}
	for {
		if mapped, ok := byUID[uid]; ok && mapped != graphID {
			uid++
			if uid == 0 {
				uid = 1
			}
			continue
		}
		if _, exists := existingUIDs[uid]; exists {
			if mapped, ok := byUID[uid]; !ok || mapped != graphID {
				uid++
				if uid == 0 {
					uid = 1
				}
				continue
			}
		}
		return uid
	}
}

type graphMessageMeta struct {
	ID                string `json:"id"`
	InternetMessageID string `json:"internetMessageId"`
	IsRead            bool   `json:"isRead"`
	IsDraft           bool   `json:"isDraft"`
	ReceivedDateTime  string `json:"receivedDateTime"`
	Flag              struct {
		FlagStatus string `json:"flagStatus"`
	} `json:"flag"`
}

// SyncAccountViaGraph syncs folders and raw RFC 822 MIME messages for an Outlook account
// directly over HTTPS via Microsoft Graph Mail API, bypassing Exchange IMAP4 proxy issues.
func (s *ClientService) SyncAccountViaGraph(ctx context.Context, acc *db.Account, onProgress func(fetched int)) (int, error) {
	token, err := s.graphMailToken(ctx, acc, false)
	if err != nil {
		return 0, err
	}

	graphFolders, err := s.listGraphMailFolders(ctx, token)
	if err != nil {
		return 0, fmt.Errorf("Microsoft Graph 列出文件夹失败: %w", err)
	}

	// Immediately clear any stale error banner once Graph Mail API responds cleanly
	if acc.LastError != "" {
		_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, "")
		acc.LastError = ""
		if onProgress != nil {
			onProgress(0)
		}
	}

	wellKnownMap := s.resolveGraphWellKnownFolders(ctx, token)
	existingFolders, _ := s.Store.ListFolders(acc.ID)
	claimedFolderIDs := make(map[string]struct{})

	type folderPair struct {
		local *db.Folder
		graph graphMailFolder
	}
	var pairs []folderPair
	for _, gf := range graphFolders {
		role, displayName, sortOrder := classifyGraphFolder(gf, wellKnownMap[gf.ID])
		graphRemote := graphFolderPrefix + gf.ID

		// Seamlessly upgrade an existing IMAP folder in-place (by standard role or display name)
		// so switching an Outlook account from IMAP to Graph creates ZERO duplicate folders.
		var matchedExisting *db.Folder
		for _, ef := range existingFolders {
			if ef.RemoteName == graphRemote {
				matchedExisting = ef
				break
			}
		}
		if matchedExisting == nil {
			for _, ef := range existingFolders {
				if strings.HasPrefix(ef.RemoteName, graphFolderPrefix) {
					continue
				}
				if _, used := claimedFolderIDs[ef.ID]; used {
					continue
				}
				if (role != "custom" && ef.Role == role) ||
					strings.EqualFold(strings.TrimSpace(ef.DisplayName), strings.TrimSpace(displayName)) ||
					strings.EqualFold(strings.TrimSpace(ef.DisplayName), strings.TrimSpace(gf.DisplayName)) ||
					strings.EqualFold(strings.TrimSpace(ef.RemoteName), strings.TrimSpace(gf.DisplayName)) {
					matchedExisting = ef
					break
				}
			}
			if matchedExisting != nil {
				if err := s.Store.UpdateFolderRemoteName(acc.ID, matchedExisting.ID, graphRemote); err == nil {
					matchedExisting.RemoteName = graphRemote
				}
			}
		}
		if matchedExisting != nil {
			claimedFolderIDs[matchedExisting.ID] = struct{}{}
		}

		f, err := s.Store.UpsertFolder(&db.Folder{
			ID:          uuid.NewString(),
			AccountID:   acc.ID,
			RemoteName:  graphRemote,
			DisplayName: displayName,
			Role:        role,
			Delimiter:   "/",
			SortOrder:   sortOrder,
		})
		if err != nil {
			continue
		}
		pairs = append(pairs, folderPair{local: f, graph: gf})
	}

	slices.SortFunc(pairs, func(a, b folderPair) int {
		if a.local.SortOrder != b.local.SortOrder {
			return a.local.SortOrder - b.local.SortOrder
		}
		return strings.Compare(a.local.DisplayName, b.local.DisplayName)
	})

	attDir, err := s.Store.AccountAttachmentsDir(acc.ID)
	if err != nil {
		return 0, err
	}

	totalNew := 0
	for _, pair := range pairs {
		if ctx.Err() != nil {
			break
		}
		if pair.local.Role == "all" {
			continue
		}
		n, err := s.syncGraphFolder(ctx, token, acc, pair.local, pair.graph, attDir, onProgress)
		totalNew += n
		if err != nil {
			if IsRateLimitError(err) {
				msg := fmt.Sprintf("触发 Microsoft Graph 临时限流（%v），已保存进度，将自动稍后重试", err)
				applog.Warn("sync", fmt.Sprintf("暂停同步 %s（Graph 限流退避）", acc.Email), msg)
				_ = s.Store.UpdateAccountSyncStatus(acc.ID, nil, msg)
				return totalNew, fmt.Errorf("%w: %v", ErrRateLimited, err)
			}
			applog.Warn("sync", fmt.Sprintf("跳过 Graph 文件夹 %s (%s)", pair.local.DisplayName, acc.Email), err.Error())
			continue
		}
	}

	now := time.Now().UTC()
	_ = s.Store.UpdateAccountSyncStatus(acc.ID, &now, "")
	return totalNew, nil
}

func (s *ClientService) syncGraphFolder(
	ctx context.Context,
	token string,
	acc *db.Account,
	folder *db.Folder,
	gf graphMailFolder,
	attDir string,
	onProgress func(fetched int),
) (int, error) {
	if gf.TotalItemCount == 0 {
		_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, 1, 0, true)
		_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
		return 0, nil
	}

	byGraphID, byUID, err := s.Store.ListFolderGraphIDs(acc.ID, folder.ID)
	if err != nil {
		return 0, err
	}
	existingUIDs, err := s.Store.ListFolderUIDs(acc.ID, folder.ID)
	if err != nil {
		return 0, err
	}
	byMsgIDHeader, _ := s.Store.ListFolderMessageIDHeaders(acc.ID, folder.ID)

	nextURL := fmt.Sprintf(
		"%s/v1.0/me/mailFolders/%s/messages?$select=id,internetMessageId,isRead,isDraft,flag,receivedDateTime&$orderby=receivedDateTime%%20desc&$top=%d",
		s.graphBaseURL(), url.PathEscape(gf.ID), graphMailPageSize,
	)

	fetchedTotal := 0
	batchPending := 0
	completedAll := true
	reconcileNeeded := folder.HistorySynced && gf.TotalItemCount > folder.TotalCount && !s.alreadyReconciledAt(acc.ID, folder.ID, uint32(gf.TotalItemCount))

	for page := 0; page < graphMailMaxPages && nextURL != ""; page++ {
		if ctx.Err() != nil {
			completedAll = false
			break
		}
		body, status, err := s.graphDoRequest(ctx, http.MethodGet, nextURL, token, "", nil)
		if err != nil {
			completedAll = false
			return fetchedTotal, err
		}
		if status == http.StatusTooManyRequests {
			return fetchedTotal, fmt.Errorf("%w: Microsoft Graph HTTP 429", ErrRateLimited)
		}
		if status < 200 || status >= 300 {
			return fetchedTotal, parseGraphAPIError(status, body)
		}

		var pageResp struct {
			Value    []graphMessageMeta `json:"value"`
			NextLink string             `json:"@odata.nextLink"`
		}
		if err := json.Unmarshal(body, &pageResp); err != nil {
			return fetchedTotal, fmt.Errorf("解析 Graph 邮件列表失败: %w", err)
		}

		pageNew := 0
		for _, gm := range pageResp.Value {
			if ctx.Err() != nil {
				completedAll = false
				break
			}
			if gm.ID == "" {
				continue
			}
			if _, exists := byGraphID[gm.ID]; exists {
				continue
			}

			// If this folder was migrated from IMAP, link already-downloaded emails by normalized RFC 5322 Message-ID
			// (stripping angle brackets since go-message/mail strips "<...>" while Graph keeps them).
			if midKey := db.NormalizeMessageIDHeader(gm.InternetMessageID); midKey != "" {
				if existingUID, ok := byMsgIDHeader[midKey]; ok {
					_ = s.Store.UpsertGraphMessageMapping(acc.ID, folder.ID, existingUID, gm.ID)
					byGraphID[gm.ID] = existingUID
					byUID[existingUID] = gm.ID
					continue
				}
			}

			// Download exact raw RFC 822 MIME message via /$value
			mimeURL := fmt.Sprintf("%s/v1.0/me/messages/%s/$value", s.graphBaseURL(), url.PathEscape(gm.ID))
			rawMIME, mimeStatus, mimeErr := s.graphDoRequest(ctx, http.MethodGet, mimeURL, token, "", nil)
			if mimeErr != nil {
				applog.Warn("sync", fmt.Sprintf("Graph 拉取原始邮件失败 (%s)", acc.Email), mimeErr.Error())
				continue
			}
			if mimeStatus == http.StatusTooManyRequests {
				return fetchedTotal, fmt.Errorf("%w: Microsoft Graph HTTP 429", ErrRateLimited)
			}
			if mimeStatus < 200 || mimeStatus >= 300 || len(rawMIME) == 0 {
				continue
			}

			uid := allocGraphUID(gm.ID, byUID, existingUIDs)
			detail, parseErr := ParseRawMessage(rawMIME, attDir, acc.ID, folder.ID, uid)
			if parseErr != nil {
				continue
			}
			detail.IsSeen = gm.IsRead
			detail.IsFlagged = strings.EqualFold(gm.Flag.FlagStatus, "flagged")
			detail.IsDraft = gm.IsDraft

			if err := s.Store.UpsertMessage(detail); err == nil {
				_ = s.Store.UpsertGraphMessageMapping(acc.ID, folder.ID, uid, gm.ID)
				byGraphID[gm.ID] = uid
				byUID[uid] = gm.ID
				existingUIDs[uid] = struct{}{}
				fetchedTotal++
				pageNew++
				batchPending++

				if s.RemoteImages != nil && detail.BodyHTML != "" {
					s.RemoteImages.EnqueueAutoDownloadForMessage(acc.ID, detail.BodyHTML, detail.FromEmail)
				}
				if batchPending >= graphMailBatchFlush {
					_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
					if onProgress != nil {
						onProgress(batchPending)
					}
					batchPending = 0
				}
			}
		}

		if batchPending > 0 {
			_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
			if onProgress != nil {
				onProgress(batchPending)
			}
			batchPending = 0
		}

		// Fast incremental stop: if full history is already synced and this page had zero unseen items
		// (and server total doesn't exceed local count), no need to walk older pages.
		if folder.HistorySynced && !reconcileNeeded && pageNew == 0 {
			break
		}
		nextURL = pageResp.NextLink
	}

	// Clean up any duplicate rows left over from an earlier un-normalized IMAP->Graph migration
	if deduped, _ := s.Store.DeduplicateFolderByMessageID(acc.ID, folder.ID); deduped > 0 {
		applog.Info("sync", fmt.Sprintf("已自动合并清理 %s/%s 中 %d 封重复迁移邮件", acc.Email, folder.DisplayName, deduped))
	}

	_ = s.Store.UpdateFolderSyncState(acc.ID, folder.ID, 1, uint32(len(byGraphID)), completedAll)
	_ = s.Store.RefreshFolderCounts(acc.ID, folder.ID)
	if completedAll {
		s.markReconciledAt(acc.ID, folder.ID, uint32(gf.TotalItemCount))
	}
	return fetchedTotal, nil
}

// SetGraphMessageFlags updates read / flagged state for a Graph-synced message.
func (s *ClientService) SetGraphMessageFlags(ctx context.Context, acc *db.Account, folder *db.Folder, uid uint32, isSeen, isFlagged *bool) error {
	graphID, err := s.Store.GetGraphMessageID(acc.ID, folder.ID, uid)
	if err != nil || graphID == "" {
		return nil
	}
	token, err := s.graphMailToken(ctx, acc, false)
	if err != nil {
		return err
	}
	payload := make(map[string]any)
	if isSeen != nil {
		payload["isRead"] = *isSeen
	}
	if isFlagged != nil {
		status := "notFlagged"
		if *isFlagged {
			status = "flagged"
		}
		payload["flag"] = map[string]string{"flagStatus": status}
	}
	if len(payload) == 0 {
		return nil
	}
	bodyBytes, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/v1.0/me/messages/%s", s.graphBaseURL(), url.PathEscape(graphID))
	respBody, status, err := s.graphDoRequest(ctx, http.MethodPatch, endpoint, token, "application/json", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return parseGraphAPIError(status, respBody)
	}
	return nil
}

// MoveGraphMessage moves a Graph-synced message to another Graph folder.
func (s *ClientService) MoveGraphMessage(ctx context.Context, acc *db.Account, srcFolder, dstFolder *db.Folder, uid uint32) error {
	graphID, err := s.Store.GetGraphMessageID(acc.ID, srcFolder.ID, uid)
	if err != nil || graphID == "" {
		return nil
	}
	dstGraphID := strings.TrimPrefix(dstFolder.RemoteName, graphFolderPrefix)
	if dstGraphID == "" {
		return nil
	}
	token, err := s.graphMailToken(ctx, acc, false)
	if err != nil {
		return err
	}
	bodyBytes, _ := json.Marshal(map[string]string{"destinationId": dstGraphID})
	endpoint := fmt.Sprintf("%s/v1.0/me/messages/%s/move", s.graphBaseURL(), url.PathEscape(graphID))
	respBody, status, err := s.graphDoRequest(ctx, http.MethodPost, endpoint, token, "application/json", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return parseGraphAPIError(status, respBody)
	}
	_ = s.Store.DeleteGraphMessageMapping(acc.ID, srcFolder.ID, uid)
	return nil
}

// DeleteGraphMessage deletes a Graph-synced message permanently.
func (s *ClientService) DeleteGraphMessage(ctx context.Context, acc *db.Account, folder *db.Folder, uid uint32) error {
	graphID, err := s.Store.GetGraphMessageID(acc.ID, folder.ID, uid)
	if err != nil || graphID == "" {
		return nil
	}
	token, err := s.graphMailToken(ctx, acc, false)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/v1.0/me/messages/%s", s.graphBaseURL(), url.PathEscape(graphID))
	respBody, status, err := s.graphDoRequest(ctx, http.MethodDelete, endpoint, token, "", nil)
	if err != nil {
		return err
	}
	if (status < 200 || status >= 300) && status != http.StatusNotFound {
		return parseGraphAPIError(status, respBody)
	}
	_ = s.Store.DeleteGraphMessageMapping(acc.ID, folder.ID, uid)
	return nil
}

// SendMailViaGraph sends a raw RFC 5322 MIME email via Microsoft Graph POST /v1.0/me/sendMail.
func (s *ClientService) SendMailViaGraph(ctx context.Context, acc *db.Account, rawMIME []byte) error {
	token, err := s.graphMailToken(ctx, acc, true)
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(rawMIME)
	endpoint := s.graphBaseURL() + "/v1.0/me/sendMail"
	respBody, status, err := s.graphDoRequest(ctx, http.MethodPost, endpoint, token, "text/plain", strings.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("Microsoft Graph 发信请求失败: %w", err)
	}
	if status < 200 || status >= 300 {
		return parseGraphAPIError(status, respBody)
	}
	return nil
}
