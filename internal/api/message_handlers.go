package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"webmail/internal/applog"
	"webmail/internal/db"
	"webmail/internal/mail"
)

func (s *Server) handleFolderSummary(w http.ResponseWriter, r *http.Request) {
	unified, err := s.Store.GetUnifiedCounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unified": unified})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	mq := db.MessageQuery{
		View:      q.Get("view"),
		AccountID: q.Get("accountId"),
		FolderID:  q.Get("folderId"),
		Search:    q.Get("q"),
		Filter:    q.Get("filter"),
		Limit:     limit,
		Offset:    offset,
	}
	if mq.View == "" && mq.FolderID == "" {
		mq.View = "unified:inbox"
	}

	msgs, total, err := s.Store.ListMessages(mq)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": msgs,
		"total":    total,
		"limit":    mq.Limit,
		"offset":   mq.Offset,
	})
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.Store.GetMessage(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msg == nil {
		writeError(w, http.StatusNotFound, "邮件不存在")
		return
	}

	// Auto-mark as read if requested and currently unseen
	if r.URL.Query().Get("markRead") == "1" && !msg.IsSeen {
		seen := true
		_ = s.Store.UpdateMessageFlags(msg.AccountID, msg.ID, &seen, nil)
		msg.IsSeen = true
		go s.syncFlagsAsync(msg.AccountID, msg.FolderID, msg.UID, &seen, nil)
	}

	// Sign inline attachment URLs so they load inside the strictly sandboxed srcdoc iframe
	s.signInlineAttachmentsInHTML(msg)

	// Return any already-cached remote images for this account (<1ms local DB lookup, no network)
	cachedRemoteImages := s.lookupCachedRemoteImages(msg)

	writeJSON(w, http.StatusOK, map[string]any{
		"message":            msg,
		"cachedRemoteImages": cachedRemoteImages,
	})
}

func (s *Server) lookupCachedRemoteImages(msg *db.MessageDetail) map[string]string {
	if msg == nil || msg.BodyHTML == "" || msg.AccountID == "" || s.Store == nil || s.Vault == nil {
		return nil
	}
	urls := mail.ExtractRemoteImageURLs(msg.BodyHTML)
	if len(urls) == 0 {
		return nil
	}
	var resolved map[string]string
	for _, rawURL := range urls {
		urlHash := mail.HashRemoteImageURL(rawURL)
		entry, err := s.Store.GetAccountRemoteImageCache(msg.AccountID, urlHash)
		if err != nil || entry == nil {
			continue
		}
		diskPath, err := s.Store.ResolveAccountRemoteImagePath(msg.AccountID, entry.StoragePath)
		if err != nil {
			continue
		}
		if st, err := os.Stat(diskPath); err != nil || st.IsDir() || st.Size() == 0 {
			continue
		}
		if resolved == nil {
			resolved = make(map[string]string)
		}
		tok := s.Vault.SignResource("rimg:"+msg.AccountID+":"+entry.URLHash, remoteImgTokenTTL)
		resolved[rawURL] = fmt.Sprintf("/api/remote-images/file/%s/%s?t=%s", msg.AccountID, entry.URLHash, tok)
	}
	return resolved
}

func (s *Server) signInlineAttachmentsInHTML(msg *db.MessageDetail) {
	if msg == nil || msg.BodyHTML == "" || len(msg.Attachments) == 0 || s.Vault == nil {
		return
	}
	htmlStr := msg.BodyHTML
	for _, att := range msg.Attachments {
		if att.ID == "" {
			continue
		}
		tok := s.Vault.SignResource("att:"+att.ID, 24*time.Hour)
		signedURL := fmt.Sprintf("/api/attachments/%s?inline=1&t=%s", att.ID, tok)
		plainInlineURL := fmt.Sprintf("/api/attachments/%s?inline=1", att.ID)
		if strings.Contains(htmlStr, plainInlineURL) {
			htmlStr = strings.ReplaceAll(htmlStr, plainInlineURL, signedURL)
		}
		if att.ContentID != "" {
			cidRe := regexp.MustCompile(`(?i)cid:` + regexp.QuoteMeta(att.ContentID))
			htmlStr = cidRe.ReplaceAllString(htmlStr, signedURL)
			if esc := url.PathEscape(att.ContentID); esc != att.ContentID {
				cidEscRe := regexp.MustCompile(`(?i)cid:` + regexp.QuoteMeta(esc))
				htmlStr = cidEscRe.ReplaceAllString(htmlStr, signedURL)
			}
		}
	}
	msg.BodyHTML = htmlStr
}

func (s *Server) handleUpdateMessageFlags(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.Store.GetMessage(id)
	if err != nil || msg == nil {
		writeError(w, http.StatusNotFound, "邮件不存在")
		return
	}

	var body struct {
		IsSeen    *bool `json:"isSeen"`
		IsFlagged *bool `json:"isFlagged"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	if err := s.Store.UpdateMessageFlags(msg.AccountID, id, body.IsSeen, body.IsFlagged); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.syncFlagsAsync(msg.AccountID, msg.FolderID, msg.UID, body.IsSeen, body.IsFlagged)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) syncFlagsAsync(accountID, folderID string, uid uint32, isSeen, isFlagged *bool) {
	acc, err := s.Store.GetAccount(accountID)
	if err != nil || acc == nil {
		return
	}
	folder, err := s.Store.GetFolderInAccount(accountID, folderID)
	if err != nil || folder == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = s.Mail.SetRemoteFlags(ctx, acc, folder, uid, isSeen, isFlagged)
}

func (s *Server) handleMarkAllRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		View      string `json:"view"`
		AccountID string `json:"accountId"`
		FolderID  string `json:"folderId"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(body.View) == "" && strings.TrimSpace(body.AccountID) == "" && strings.TrimSpace(body.FolderID) == "" {
		writeError(w, http.StatusBadRequest, "请指定要全部已读的文件夹、账号或视图")
		return
	}

	refs, err := s.Store.MarkAllRead(db.MarkAllReadScope{
		View:      strings.TrimSpace(body.View),
		AccountID: strings.TrimSpace(body.AccountID),
		FolderID:  strings.TrimSpace(body.FolderID),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if len(refs) > 0 {
		type key struct{ accID, folderID string }
		grouped := make(map[key][]uint32)
		for _, ref := range refs {
			k := key{ref.AccountID, ref.FolderID}
			grouped[k] = append(grouped[k], ref.UID)
		}
		go func() {
			seen := true
			for k, uids := range grouped {
				acc, err := s.Store.GetAccount(k.accID)
				if err != nil || acc == nil {
					continue
				}
				folder, err := s.Store.GetFolderInAccount(k.accID, k.folderID)
				if err != nil || folder == nil {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				_ = s.Mail.SetRemoteFlagsBatch(ctx, acc, folder, uids, &seen, nil)
				cancel()
			}
		}()
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": len(refs)})
}

func (s *Server) handleMoveMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.Store.GetMessage(id)
	if err != nil || msg == nil {
		writeError(w, http.StatusNotFound, "邮件不存在")
		return
	}

	var body struct {
		TargetFolderID string `json:"targetFolderId"`
	}
	if err := decodeJSON(r, &body); err != nil || body.TargetFolderID == "" {
		writeError(w, http.StatusBadRequest, "请指定目标文件夹")
		return
	}

	srcFolder, _ := s.Store.GetFolderInAccount(msg.AccountID, msg.FolderID)
	dstFolder, _ := s.Store.GetFolderInAccount(msg.AccountID, body.TargetFolderID)
	if srcFolder == nil || dstFolder == nil {
		writeError(w, http.StatusNotFound, "文件夹不存在")
		return
	}

	acc, _ := s.Store.GetAccount(msg.AccountID)
	if acc != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if err := s.Mail.MoveRemoteMessage(ctx, acc, srcFolder, dstFolder, msg.UID); err != nil {
			writeError(w, http.StatusBadGateway, "同步移动到服务器失败: "+err.Error())
			return
		}
	}

	if err := s.Store.MoveMessageLocal(msg.AccountID, msg.ID, dstFolder.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMarkJunk(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.Store.GetMessage(id)
	if err != nil || msg == nil {
		writeError(w, http.StatusNotFound, "邮件不存在")
		return
	}

	var body struct {
		IsJunk bool `json:"isJunk"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	targetRole := "inbox"
	if body.IsJunk {
		targetRole = "junk"
	}

	srcFolder, _ := s.Store.GetFolderInAccount(msg.AccountID, msg.FolderID)
	dstFolder, _ := s.Store.GetFolderByRole(msg.AccountID, targetRole)
	if dstFolder == nil {
		if body.IsJunk {
			writeError(w, http.StatusNotFound, "未找到该邮箱的垃圾邮件文件夹，请先同步文件夹")
		} else {
			writeError(w, http.StatusNotFound, "未找到该邮箱的收件箱文件夹")
		}
		return
	}
	if srcFolder != nil && srcFolder.ID == dstFolder.ID {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "folderId": dstFolder.ID})
		return
	}

	acc, _ := s.Store.GetAccount(msg.AccountID)
	if acc != nil && srcFolder != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if err := s.Mail.MoveRemoteMessage(ctx, acc, srcFolder, dstFolder, msg.UID); err != nil {
			applog.Error("imap", "标记垃圾邮件同步失败: "+acc.Email, err.Error())
			writeError(w, http.StatusBadGateway, "同步移动到服务器失败: "+err.Error())
			return
		}
	}

	if err := s.Store.MoveMessageLocal(msg.AccountID, msg.ID, dstFolder.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.IsJunk {
		applog.Info("imap", "已将邮件标记为垃圾邮件: "+msg.Subject)
	} else {
		applog.Info("imap", "已将邮件标为非垃圾邮件并移回收件箱: "+msg.Subject)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "isJunk": body.IsJunk, "folderId": dstFolder.ID})
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msg, err := s.Store.GetMessage(id)
	if err != nil || msg == nil {
		writeError(w, http.StatusNotFound, "邮件不存在")
		return
	}

	permanent := r.URL.Query().Get("permanent") == "1" || msg.FolderRole == "trash"
	acc, _ := s.Store.GetAccount(msg.AccountID)
	srcFolder, _ := s.Store.GetFolderInAccount(msg.AccountID, msg.FolderID)

	if !permanent {
		// Move to Trash folder if it exists
		trashFolder, _ := s.Store.GetFolderByRole(msg.AccountID, "trash")
		if trashFolder != nil && srcFolder != nil && trashFolder.ID != srcFolder.ID {
			if acc != nil {
				ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
				defer cancel()
				_ = s.Mail.MoveRemoteMessage(ctx, acc, srcFolder, trashFolder, msg.UID)
			}
			_ = s.Store.MoveMessageLocal(msg.AccountID, msg.ID, trashFolder.ID)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "movedToTrash": true})
			return
		}
	}

	if acc != nil && srcFolder != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		_ = s.Mail.DeleteRemoteMessage(ctx, acc, srcFolder, msg.UID)
	}
	if err := s.Store.DeleteMessageLocal(msg.AccountID, msg.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true})
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	// Accept either logged-in session cookie OR a valid HMAC resource token (needed inside sandboxed srcdoc iframe)
	token := strings.TrimSpace(r.URL.Query().Get("t"))
	if !s.isAuthenticated(r) && (s.Vault == nil || !s.Vault.VerifyResource("att:"+id, token)) {
		writeError(w, http.StatusUnauthorized, "未登录或会话已过期，请重新登录")
		return
	}

	att, err := s.Store.GetAttachment(id)
	if err != nil || att == nil {
		http.NotFound(w, r)
		return
	}
	diskPath, err := s.Store.ResolveAttachmentPath(att)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(diskPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	ct := att.ContentType
	if ct == "" || strings.EqualFold(ct, "application/octet-stream") {
		lowerName := strings.ToLower(att.Filename)
		switch {
		case strings.HasSuffix(lowerName, ".pdf"):
			ct = "application/pdf"
		case strings.HasSuffix(lowerName, ".png"):
			ct = "image/png"
		case strings.HasSuffix(lowerName, ".jpg"), strings.HasSuffix(lowerName, ".jpeg"):
			ct = "image/jpeg"
		case strings.HasSuffix(lowerName, ".gif"):
			ct = "image/gif"
		case strings.HasSuffix(lowerName, ".webp"):
			ct = "image/webp"
		case strings.HasSuffix(lowerName, ".svg"):
			ct = "image/svg+xml"
		default:
			if ct == "" {
				ct = "application/octet-stream"
			}
		}
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	dispType := "attachment"
	lowerCT := strings.ToLower(ct)
	if r.URL.Query().Get("inline") == "1" {
		if strings.HasPrefix(lowerCT, "image/") {
			dispType = "inline"
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("Content-Security-Policy", "sandbox")
		} else if lowerCT == "application/pdf" {
			dispType = "inline"
			w.Header().Set("Cache-Control", "private, max-age=86400")
		}
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(dispType, map[string]string{"filename": att.Filename}))
	_, _ = io.Copy(w, f)
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var req mail.ComposeRequest
	var draftID string

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "解析附件表单失败: "+err.Error())
			return
		}
		req.AccountID = r.FormValue("accountId")
		req.To = splitEmailList(r.FormValue("to"))
		req.Cc = splitEmailList(r.FormValue("cc"))
		req.Bcc = splitEmailList(r.FormValue("bcc"))
		req.Subject = r.FormValue("subject")
		req.BodyHTML = r.FormValue("bodyHtml")
		req.BodyText = r.FormValue("bodyText")
		req.InReplyTo = r.FormValue("inReplyTo")
		req.ReferencesHeader = r.FormValue("referencesHeader")
		draftID = r.FormValue("draftId")

		if r.MultipartForm != nil {
			for _, fh := range r.MultipartForm.File["attachments"] {
				file, err := fh.Open()
				if err != nil {
					continue
				}
				data, err := io.ReadAll(io.LimitReader(file, 25<<20))
				_ = file.Close()
				if err != nil {
					continue
				}
				req.Attachments = append(req.Attachments, mail.OutgoingAttachment{
					Filename:    fh.Filename,
					ContentType: fh.Header.Get("Content-Type"),
					Data:        data,
				})
			}
		}
	} else {
		var body struct {
			AccountID        string   `json:"accountId"`
			To               []string `json:"to"`
			Cc               []string `json:"cc"`
			Bcc              []string `json:"bcc"`
			Subject          string   `json:"subject"`
			BodyHTML         string   `json:"bodyHtml"`
			BodyText         string   `json:"bodyText"`
			InReplyTo        string   `json:"inReplyTo"`
			ReferencesHeader string   `json:"referencesHeader"`
			DraftID          string   `json:"draftId"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		req = mail.ComposeRequest{
			AccountID:        body.AccountID,
			To:               body.To,
			Cc:               body.Cc,
			Bcc:              body.Bcc,
			Subject:          body.Subject,
			BodyHTML:         body.BodyHTML,
			BodyText:         body.BodyText,
			InReplyTo:        body.InReplyTo,
			ReferencesHeader: body.ReferencesHeader,
		}
		draftID = body.DraftID
	}

	acc, err := s.Store.GetAccount(req.AccountID)
	if err != nil || acc == nil {
		writeError(w, http.StatusBadRequest, "请选择有效的发件邮箱账号")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	if err := s.Mail.SendMail(ctx, acc, req); err != nil {
		applog.Error("smtp", "发送邮件失败: "+acc.Email, err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	applog.Info("smtp", "发送邮件成功: "+acc.Email, "subject="+req.Subject)

	if draftID != "" {
		_ = s.Store.DeleteDraft(draftID)
	}
	// Auto-collect sent recipients into the address book (Thunderbird Collected Addresses)
	for _, list := range [][]string{req.To, req.Cc, req.Bcc} {
		for _, addr := range list {
			_ = s.Store.RecordContactInteraction("", addr, true)
		}
	}
	// Trigger a quick background sync so the sent email appears in Sent folder
	go func() {
		time.Sleep(2 * time.Second)
		s.Syncer.TriggerAccountSync(acc.ID)
	}()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "邮件发送成功"})
}

func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	accountID := r.URL.Query().Get("accountId")
	drafts, err := s.Store.ListDrafts(accountID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (s *Server) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID               string       `json:"id"`
		AccountID        string       `json:"accountId"`
		To               []db.Address `json:"to"`
		Cc               []db.Address `json:"cc"`
		Bcc              []db.Address `json:"bcc"`
		Subject          string       `json:"subject"`
		BodyHTML         string       `json:"bodyHtml"`
		BodyText         string       `json:"bodyText"`
		InReplyTo        string       `json:"inReplyTo"`
		ReferencesHeader string       `json:"referencesHeader"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if body.ID == "" {
		body.ID = uuid.NewString()
	}
	if body.AccountID == "" {
		writeError(w, http.StatusBadRequest, "请选择发件账号")
		return
	}
	d := &db.Draft{
		ID:               body.ID,
		AccountID:        body.AccountID,
		To:               body.To,
		Cc:               body.Cc,
		Bcc:              body.Bcc,
		Subject:          body.Subject,
		BodyHTML:         body.BodyHTML,
		BodyText:         body.BodyText,
		InReplyTo:        body.InReplyTo,
		ReferencesHeader: body.ReferencesHeader,
		UpdatedAt:        time.Now().UTC(),
	}
	if err := s.Store.UpsertDraft(d); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": d})
}

func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteDraft(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func splitEmailList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	// Support either JSON array or comma/semicolon-separated string
	if strings.HasPrefix(raw, "[") {
		var list []string
		if json.Unmarshal([]byte(raw), &list) == nil {
			return list
		}
	}
	replacer := strings.NewReplacer(";", ",", "，", ",", "\n", ",")
	parts := strings.Split(replacer.Replace(raw), ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var _ = fmt.Sprintf
