package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Address represents a parsed email participant.
type Address struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Attachment represents a stored attachment or inline resource.
type Attachment struct {
	ID          string `json:"id"`
	AccountID   string `json:"-"`
	MessageID   string `json:"messageId"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	ContentID   string `json:"contentId,omitempty"`
	IsInline    bool   `json:"isInline"`
	SizeBytes   int64  `json:"sizeBytes"`
	StoragePath string `json:"-"` // Portable path relative to account directory (e.g. "attachments/<uuid>_name")
}

// MessageSummary is returned in list views (without heavy body_html/body_text).
type MessageSummary struct {
	ID             string    `json:"id"`
	AccountID      string    `json:"accountId"`
	AccountName    string    `json:"accountName"`
	AccountEmail   string    `json:"accountEmail"`
	AccountColor   string    `json:"accountColor"`
	Provider       string    `json:"provider"`
	FolderID       string    `json:"folderId"`
	FolderName     string    `json:"folderName"`
	FolderRole     string    `json:"folderRole"`
	UID            uint32    `json:"uid"`
	Subject        string    `json:"subject"`
	FromName       string    `json:"fromName"`
	FromEmail      string    `json:"fromEmail"`
	To             []Address `json:"to"`
	Snippet        string    `json:"snippet"`
	Date           time.Time `json:"date"`
	SizeBytes      int64     `json:"sizeBytes"`
	IsSeen         bool      `json:"isSeen"`
	IsFlagged      bool      `json:"isFlagged"`
	IsAnswered     bool      `json:"isAnswered"`
	IsDraft        bool      `json:"isDraft"`
	HasAttachments bool      `json:"hasAttachments"`
}

// MessageDetail extends MessageSummary with full body and attachments.
type MessageDetail struct {
	MessageSummary
	MessageIDHeader  string       `json:"messageIdHeader"`
	InReplyTo        string       `json:"inReplyTo"`
	ReferencesHeader string       `json:"referencesHeader"`
	Cc               []Address    `json:"cc"`
	Bcc              []Address    `json:"bcc"`
	ReplyTo          string       `json:"replyTo"`
	BodyText         string       `json:"bodyText"`
	BodyHTML         string       `json:"bodyHtml"`
	Attachments      []Attachment `json:"attachments"`
}

// Draft represents a locally saved compose draft inside its account's meta.db.
type Draft struct {
	ID               string    `json:"id"`
	AccountID        string    `json:"accountId"`
	To               []Address `json:"to"`
	Cc               []Address `json:"cc"`
	Bcc              []Address `json:"bcc"`
	Subject          string    `json:"subject"`
	BodyHTML         string    `json:"bodyHtml"`
	BodyText         string    `json:"bodyText"`
	InReplyTo        string    `json:"inReplyTo"`
	ReferencesHeader string    `json:"referencesHeader"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// MessageQuery defines filters for listing/searching messages across sharded account DBs.
type MessageQuery struct {
	View      string // "unified:inbox", "unified:starred", "unified:sent", "unified:drafts", "unified:trash", "unified:junk", "unified:all"
	AccountID string
	FolderID  string
	Search    string
	Filter    string // "all", "unread", "starred", "attachments"
	Limit     int
	Offset    int
}

// ListFolderUIDs returns the set of all message UIDs already stored across all shards for a folder.
func (s *Store) ListFolderUIDs(accountID, folderID string) (map[uint32]struct{}, error) {
	_, handles, _, err := s.allShardHandles(accountID)
	if err != nil {
		return nil, err
	}
	uids := make(map[uint32]struct{})
	for _, sdb := range handles {
		rows, err := sdb.Query(`SELECT uid FROM messages WHERE folder_id = ?`, folderID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid uint32
			if err := rows.Scan(&uid); err == nil {
				uids[uid] = struct{}{}
			}
		}
		_ = rows.Close()
	}
	return uids, nil
}

// NormalizeMessageIDHeader strips surrounding whitespace and angle brackets ("<...>")
// and lowercases RFC 5322 Message-IDs so IMAP (go-message/mail stripped) and Graph API
// (angle-bracketed internetMessageId) match identically.
func NormalizeMessageIDHeader(mid string) string {
	s := strings.TrimSpace(mid)
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	return strings.ToLower(strings.TrimSpace(s))
}

// ListFolderMessageIDHeaders returns a map of normalized RFC 5322 Message-ID headers to local UIDs
// across all shards for a folder, enabling seamless deduplication when migrating a folder from IMAP to Graph.
func (s *Store) ListFolderMessageIDHeaders(accountID, folderID string) (map[string]uint32, error) {
	_, handles, _, err := s.allShardHandles(accountID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]uint32)
	for _, sdb := range handles {
		rows, err := sdb.Query(`SELECT message_id_header, uid FROM messages WHERE folder_id = ? AND message_id_header != ''`, folderID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var mid string
			var uid uint32
			if err := rows.Scan(&mid, &uid); err == nil {
				key := NormalizeMessageIDHeader(mid)
				if key != "" {
					out[key] = uid
				}
			}
		}
		_ = rows.Close()
	}
	return out, nil
}

// DeduplicateFolderByMessageID removes duplicate messages within a folder that share the exact same
// normalized Message-ID (e.g. from an earlier IMAP->Graph upgrade), preserving the Graph-mapped copy.
func (s *Store) DeduplicateFolderByMessageID(accountID, folderID string) (int, error) {
	_, byUID, _ := s.ListFolderGraphIDs(accountID, folderID)
	p, handles, infos, err := s.allShardHandles(accountID)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		shardIdx int
		id       string
		uid      uint32
		hasGraph bool
	}
	groups := make(map[string][]candidate)
	for i, sdb := range handles {
		rows, err := sdb.Query(`SELECT id, uid, message_id_header FROM messages WHERE folder_id = ? AND message_id_header != ''`, folderID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, mid string
			var uid uint32
			if err := rows.Scan(&id, &uid, &mid); err == nil {
				key := NormalizeMessageIDHeader(mid)
				if key == "" {
					continue
				}
				_, hasGraph := byUID[uid]
				groups[key] = append(groups[key], candidate{shardIdx: i, id: id, uid: uid, hasGraph: hasGraph})
			}
		}
		_ = rows.Close()
	}

	deleted := 0
	for _, list := range groups {
		if len(list) <= 1 {
			continue
		}
		// Keep the copy with a Graph mapping (or the first copy if none mapped)
		keepIdx := 0
		for i, c := range list {
			if c.hasGraph {
				keepIdx = i
				break
			}
		}
		for i, c := range list {
			if i == keepIdx {
				continue
			}
			sdb := handles[c.shardIdx]
			_, _ = sdb.Exec(`DELETE FROM messages_fts WHERE message_id = ?`, c.id)
			if res, err := sdb.Exec(`DELETE FROM messages WHERE id = ?`, c.id); err == nil {
				if n, _ := res.RowsAffected(); n > 0 {
					deleted += int(n)
					s.recordShardStats(p, infos[c.shardIdx].ShardIndex)
				}
			}
		}
	}
	if deleted > 0 {
		_ = s.RefreshFolderCounts(accountID, folderID)
	}
	return deleted, nil
}

func (s *Store) UpsertMessage(m *MessageDetail) error {
	// 1. Check if (folder_id, uid) already exists in any existing shard (newest first)
	_, existingShards, _, err := s.allShardHandles(m.AccountID)
	if err != nil {
		return err
	}
	for _, sdb := range existingShards {
		var existingID string
		err := sdb.QueryRow(`SELECT id FROM messages WHERE folder_id = ? AND uid = ?`, m.FolderID, m.UID).Scan(&existingID)
		if err == nil && existingID != "" {
			m.ID = existingID
			_, err = sdb.Exec(`
				UPDATE messages SET is_seen = ?, is_flagged = ?, is_answered = ?, is_draft = ?
				WHERE id = ?`,
				boolToInt(m.IsSeen), boolToInt(m.IsFlagged), boolToInt(m.IsAnswered), boolToInt(m.IsDraft), m.ID,
			)
			return err
		}
	}

	// 2. Estimate incoming payload size & get active writable shard (auto-rolls over at 2GB!)
	incomingEstimate := int64(len(m.BodyHTML)+len(m.BodyText)+len(m.Subject)) + 4096
	p, shardIdx, sdb, err := s.activeShardForWrite(m.AccountID, incomingEstimate)
	if err != nil {
		return err
	}

	toJSON, _ := json.Marshal(m.To)
	ccJSON, _ := json.Marshal(m.Cc)
	bccJSON, _ := json.Marshal(m.Bcc)

	tx, err := sdb.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		INSERT INTO messages (
			id, account_id, folder_id, uid, message_id_header, in_reply_to, references_header,
			subject, from_name, from_email, to_json, cc_json, bcc_json, reply_to,
			snippet, body_text, body_html, date, size_bytes,
			is_seen, is_flagged, is_answered, is_draft, has_attachments
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.AccountID, m.FolderID, m.UID, m.MessageIDHeader, m.InReplyTo, m.ReferencesHeader,
		m.Subject, m.FromName, m.FromEmail, string(toJSON), string(ccJSON), string(bccJSON), m.ReplyTo,
		m.Snippet, m.BodyText, m.BodyHTML, m.Date.UTC(), m.SizeBytes,
		boolToInt(m.IsSeen), boolToInt(m.IsFlagged), boolToInt(m.IsAnswered), boolToInt(m.IsDraft), boolToInt(m.HasAttachments),
	)
	if err != nil {
		return err
	}

	for _, att := range m.Attachments {
		_, err = tx.Exec(`
			INSERT INTO attachments (id, message_id, filename, content_type, content_id, is_inline, size_bytes, storage_path)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			att.ID, m.ID, att.Filename, att.ContentType, att.ContentID, boolToInt(att.IsInline), att.SizeBytes, att.StoragePath,
		)
		if err != nil {
			return err
		}
	}

	fromText := strings.TrimSpace(m.FromName + " " + m.FromEmail)
	var toParts []string
	for _, a := range m.To {
		toParts = append(toParts, strings.TrimSpace(a.Name+" "+a.Email))
	}
	_, _ = tx.Exec(`DELETE FROM messages_fts WHERE message_id = ?`, m.ID)
	_, err = tx.Exec(`
		INSERT INTO messages_fts (message_id, subject, from_text, to_text, body_text)
		VALUES (?, ?, ?, ?, ?)`,
		m.ID, m.Subject, fromText, strings.Join(toParts, " "), m.BodyText,
	)
	if err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	s.recordShardStats(p, shardIdx)
	return nil
}

func (s *Store) ListMessages(q MessageQuery) ([]MessageSummary, int, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}

	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, 0, err
	}

	var targetAccounts []*Account
	if q.AccountID != "" {
		for _, a := range accounts {
			if a.ID == q.AccountID {
				targetAccounts = append(targetAccounts, a)
				break
			}
		}
	} else if q.FolderID != "" {
		if folder, err := s.GetFolder(q.FolderID); err == nil && folder != nil {
			for _, a := range accounts {
				if a.ID == folder.AccountID {
					targetAccounts = append(targetAccounts, a)
					break
				}
			}
		}
	} else {
		targetAccounts = accounts
	}

	if len(targetAccounts) == 0 {
		return []MessageSummary{}, 0, nil
	}

	perShardLimit := q.Offset + q.Limit
	var merged []MessageSummary
	totalAll := 0

	for _, acc := range targetAccounts {
		folders, err := s.listFoldersInAccount(acc.ID)
		if err != nil {
			continue
		}
		folderMap := make(map[string]*Folder, len(folders))
		var allowedFolderIDs []string
		for _, f := range folders {
			folderMap[f.ID] = f
			if folderMatchesQuery(f, q) {
				allowedFolderIDs = append(allowedFolderIDs, f.ID)
			}
		}
		// If view/folder filter requires specific folders and this account has none matching, skip shards
		if q.View != "unified:starred" && len(allowedFolderIDs) == 0 {
			continue
		}

		_, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}
		for _, sdb := range handles {
			items, cnt, err := queryMessagesInShard(sdb, acc, folderMap, allowedFolderIDs, q, perShardLimit)
			if err != nil {
				continue
			}
			totalAll += cnt
			merged = append(merged, items...)
		}
	}

	slices.SortFunc(merged, func(a, b MessageSummary) int {
		if a.Date.After(b.Date) {
			return -1
		}
		if a.Date.Before(b.Date) {
			return 1
		}
		if a.UID > b.UID {
			return -1
		}
		if a.UID < b.UID {
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})

	if q.Offset >= len(merged) {
		return []MessageSummary{}, totalAll, nil
	}
	end := q.Offset + q.Limit
	if end > len(merged) {
		end = len(merged)
	}
	return merged[q.Offset:end], totalAll, nil
}

func folderMatchesQuery(f *Folder, q MessageQuery) bool {
	if q.FolderID != "" {
		return f.ID == q.FolderID
	}
	switch q.View {
	case "unified:inbox":
		return f.Role == "inbox"
	case "unified:starred":
		return true
	case "unified:sent":
		return f.Role == "sent"
	case "unified:drafts":
		return f.Role == "drafts"
	case "unified:trash":
		return f.Role == "trash"
	case "unified:junk":
		return f.Role == "junk"
	case "unified:all":
		return f.Role != "trash" && f.Role != "junk"
	default:
		return true
	}
}

func queryMessagesInShard(
	sdb *sql.DB,
	acc *Account,
	folderMap map[string]*Folder,
	allowedFolderIDs []string,
	q MessageQuery,
	limit int,
) ([]MessageSummary, int, error) {
	var where []string
	var args []any

	if q.FolderID != "" {
		where = append(where, "folder_id = ?")
		args = append(args, q.FolderID)
	} else if q.View == "unified:starred" {
		where = append(where, "is_flagged = 1")
	} else if len(allowedFolderIDs) > 0 {
		placeholders := strings.Repeat("?,", len(allowedFolderIDs))
		placeholders = placeholders[:len(placeholders)-1]
		where = append(where, fmt.Sprintf("folder_id IN (%s)", placeholders))
		for _, id := range allowedFolderIDs {
			args = append(args, id)
		}
	}

	switch q.Filter {
	case "unread":
		where = append(where, "is_seen = 0")
	case "starred":
		where = append(where, "is_flagged = 1")
	case "attachments":
		where = append(where, "has_attachments = 1")
	}

	search := strings.TrimSpace(q.Search)
	if search != "" {
		if utf8.RuneCountInString(search) >= 3 {
			escaped := `"` + strings.ReplaceAll(search, `"`, `""`) + `"`
			where = append(where, "id IN (SELECT message_id FROM messages_fts WHERE messages_fts MATCH ?)")
			args = append(args, escaped)
		} else {
			like := "%" + search + "%"
			where = append(where, "(subject LIKE ? OR from_name LIKE ? OR from_email LIKE ? OR body_text LIKE ?)")
			args = append(args, like, like, like, like)
		}
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := sdb.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM messages %s`, whereSQL), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return nil, 0, nil
	}

	querySQL := fmt.Sprintf(`
		SELECT id, folder_id, uid, subject, from_name, from_email, to_json, snippet,
			date, size_bytes, is_seen, is_flagged, is_answered, is_draft, has_attachments
		FROM messages
		%s
		ORDER BY date DESC, uid DESC
		LIMIT ?`, whereSQL)

	listArgs := append(append([]any{}, args...), limit)
	rows, err := sdb.Query(querySQL, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []MessageSummary
	for rows.Next() {
		var item MessageSummary
		var toJSON string
		var seen, flagged, answered, draft, hasAtt int
		err := rows.Scan(
			&item.ID, &item.FolderID, &item.UID,
			&item.Subject, &item.FromName, &item.FromEmail, &toJSON, &item.Snippet,
			&item.Date, &item.SizeBytes, &seen, &flagged, &answered, &draft, &hasAtt,
		)
		if err != nil {
			return nil, 0, err
		}
		item.AccountID = acc.ID
		item.AccountName = acc.DisplayName
		item.AccountEmail = acc.Email
		item.AccountColor = acc.Color
		item.Provider = acc.Provider
		if f := folderMap[item.FolderID]; f != nil {
			item.FolderName = f.DisplayName
			item.FolderRole = f.Role
		}
		_ = json.Unmarshal([]byte(toJSON), &item.To)
		item.Subject = DecodeRFC2047(item.Subject)
		item.FromName = DecodeRFC2047(item.FromName)
		item.Snippet = EnsureUTF8(item.Snippet)
		decodeAddressNames(item.To)
		item.IsSeen = seen != 0
		item.IsFlagged = flagged != 0
		item.IsAnswered = answered != 0
		item.IsDraft = draft != 0
		item.HasAttachments = hasAtt != 0
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) GetMessage(id string) (*MessageDetail, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		_, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}
		for _, sdb := range handles {
			d, err := getMessageFromShardDB(sdb, acc, id)
			if err != nil {
				return nil, err
			}
			if d != nil {
				if f, err := s.GetFolderInAccount(acc.ID, d.FolderID); err == nil && f != nil {
					d.FolderName = f.DisplayName
					d.FolderRole = f.Role
				}
				return d, nil
			}
		}
	}
	return nil, nil
}

func getMessageFromShardDB(sdb *sql.DB, acc *Account, id string) (*MessageDetail, error) {
	row := sdb.QueryRow(`
		SELECT id, folder_id, uid,
			message_id_header, in_reply_to, references_header,
			subject, from_name, from_email, to_json, cc_json, bcc_json, reply_to,
			snippet, body_text, body_html, date, size_bytes,
			is_seen, is_flagged, is_answered, is_draft, has_attachments
		FROM messages WHERE id = ?`, id)

	var d MessageDetail
	var toJSON, ccJSON, bccJSON string
	var seen, flagged, answered, draft, hasAtt int
	err := row.Scan(
		&d.ID, &d.FolderID, &d.UID,
		&d.MessageIDHeader, &d.InReplyTo, &d.ReferencesHeader,
		&d.Subject, &d.FromName, &d.FromEmail, &toJSON, &ccJSON, &bccJSON, &d.ReplyTo,
		&d.Snippet, &d.BodyText, &d.BodyHTML, &d.Date, &d.SizeBytes,
		&seen, &flagged, &answered, &draft, &hasAtt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.AccountID = acc.ID
	d.AccountName = acc.DisplayName
	d.AccountEmail = acc.Email
	d.AccountColor = acc.Color
	d.Provider = acc.Provider
	_ = json.Unmarshal([]byte(toJSON), &d.To)
	_ = json.Unmarshal([]byte(ccJSON), &d.Cc)
	_ = json.Unmarshal([]byte(bccJSON), &d.Bcc)
	d.Subject = DecodeRFC2047(d.Subject)
	d.FromName = DecodeRFC2047(d.FromName)
	d.Snippet = EnsureUTF8(d.Snippet)
	d.BodyText = EnsureUTF8(d.BodyText)
	d.BodyHTML = EnsureUTF8(d.BodyHTML)
	decodeAddressNames(d.To)
	decodeAddressNames(d.Cc)
	decodeAddressNames(d.Bcc)
	d.IsSeen = seen != 0
	d.IsFlagged = flagged != 0
	d.IsAnswered = answered != 0
	d.IsDraft = draft != 0
	d.HasAttachments = hasAtt != 0

	atts, err := listAttachmentsFromShard(sdb, acc.ID, d.ID)
	if err != nil {
		return nil, err
	}
	d.Attachments = atts
	return &d, nil
}

func decodeAddressNames(addrs []Address) {
	for i := range addrs {
		if addrs[i].Name != "" {
			addrs[i].Name = DecodeRFC2047(addrs[i].Name)
		}
	}
}

func listAttachmentsFromShard(sdb *sql.DB, accountID, messageID string) ([]Attachment, error) {
	rows, err := sdb.Query(`
		SELECT id, message_id, filename, content_type, content_id, is_inline, size_bytes, storage_path
		FROM attachments WHERE message_id = ?`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Attachment
	for rows.Next() {
		var a Attachment
		var isInline int
		if err := rows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.ContentID, &isInline, &a.SizeBytes, &a.StoragePath); err != nil {
			return nil, err
		}
		a.AccountID = accountID
		a.IsInline = isInline != 0
		out = append(out, a)
	}
	if out == nil {
		out = []Attachment{}
	}
	return out, rows.Err()
}

func (s *Store) GetAttachment(id string) (*Attachment, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		_, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}
		for _, sdb := range handles {
			var a Attachment
			var isInline int
			err = sdb.QueryRow(`
				SELECT id, message_id, filename, content_type, content_id, is_inline, size_bytes, storage_path
				FROM attachments WHERE id = ?`, id).
				Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.ContentID, &isInline, &a.SizeBytes, &a.StoragePath)
			if err == nil {
				a.AccountID = acc.ID
				a.IsInline = isInline != 0
				return &a, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	return nil, nil
}

// ResolveAttachmentPath returns the absolute disk path for a portable attachment record.
func (s *Store) ResolveAttachmentPath(att *Attachment) (string, error) {
	if filepath.IsAbs(att.StoragePath) {
		return att.StoragePath, nil
	}
	baseDir, err := s.AccountDirPath(att.AccountID)
	if err != nil {
		return "", err
	}
	return filepath.Join(baseDir, filepath.FromSlash(att.StoragePath)), nil
}

// MarkAllReadScope narrows a bulk mark-as-read operation to a folder, account, or unified view.
type MarkAllReadScope struct {
	View      string
	AccountID string
	FolderID  string
}

// MarkedReadRef identifies a single remote message whose \Seen flag was updated locally.
type MarkedReadRef struct {
	AccountID string
	FolderID  string
	UID       uint32
}

// MarkAllRead marks all unread messages matching scope as read locally, refreshes folder counts,
// and returns the list of affected remote (accountID, folderID, uid) tuples for background remote sync.
func (s *Store) MarkAllRead(scope MarkAllReadScope) ([]MarkedReadRef, error) {
	var accounts []*Account
	if scope.FolderID != "" {
		folder, err := s.GetFolder(scope.FolderID)
		if err != nil {
			return nil, err
		}
		if folder == nil {
			return nil, nil
		}
		acc, err := s.GetAccount(folder.AccountID)
		if err != nil || acc == nil {
			return nil, err
		}
		accounts = []*Account{acc}
	} else if scope.AccountID != "" {
		acc, err := s.GetAccount(scope.AccountID)
		if err != nil || acc == nil {
			return nil, err
		}
		accounts = []*Account{acc}
	} else {
		var err error
		accounts, err = s.ListAccounts()
		if err != nil {
			return nil, err
		}
	}

	var refs []MarkedReadRef
	for _, acc := range accounts {
		var folderIDs []string
		starredOnly := false

		if scope.FolderID != "" {
			folderIDs = []string{scope.FolderID}
		} else if scope.View != "" {
			switch scope.View {
			case "unified:inbox":
				if f, _ := s.GetFolderByRole(acc.ID, "inbox"); f != nil {
					folderIDs = append(folderIDs, f.ID)
				}
			case "unified:sent":
				if f, _ := s.GetFolderByRole(acc.ID, "sent"); f != nil {
					folderIDs = append(folderIDs, f.ID)
				}
			case "unified:drafts":
				if f, _ := s.GetFolderByRole(acc.ID, "drafts"); f != nil {
					folderIDs = append(folderIDs, f.ID)
				}
			case "unified:junk":
				if f, _ := s.GetFolderByRole(acc.ID, "junk"); f != nil {
					folderIDs = append(folderIDs, f.ID)
				}
			case "unified:trash":
				if f, _ := s.GetFolderByRole(acc.ID, "trash"); f != nil {
					folderIDs = append(folderIDs, f.ID)
				}
			case "unified:starred":
				starredOnly = true
			}
			if !starredOnly && scope.View != "unified:all" && len(folderIDs) == 0 {
				continue
			}
		}

		_, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}

		affectedFolders := make(map[string]struct{})
		for _, sdb := range handles {
			var conds []string
			var args []any
			conds = append(conds, "is_seen = 0")
			if starredOnly {
				conds = append(conds, "is_flagged = 1")
			}
			if len(folderIDs) > 0 {
				placeholders := make([]string, len(folderIDs))
				for i, fid := range folderIDs {
					placeholders[i] = "?"
					args = append(args, fid)
				}
				conds = append(conds, "folder_id IN ("+strings.Join(placeholders, ",")+")")
			}
			where := strings.Join(conds, " AND ")

			rows, err := sdb.Query(`SELECT folder_id, uid FROM messages WHERE `+where, args...)
			if err != nil {
				continue
			}
			var shardCount int
			for rows.Next() {
				var fid string
				var uid uint32
				if err := rows.Scan(&fid, &uid); err == nil {
					shardCount++
					affectedFolders[fid] = struct{}{}
					if uid != 0 {
						refs = append(refs, MarkedReadRef{AccountID: acc.ID, FolderID: fid, UID: uid})
					}
				}
			}
			_ = rows.Close()

			if shardCount > 0 {
				_, _ = sdb.Exec(`UPDATE messages SET is_seen = 1 WHERE `+where, args...)
			}
		}

		for fid := range affectedFolders {
			_ = s.RefreshFolderCounts(acc.ID, fid)
		}
	}

	return refs, nil
}

func (s *Store) UpdateMessageFlags(accountID, id string, isSeen, isFlagged *bool) error {
	_, handles, _, err := s.allShardHandles(accountID)
	if err != nil {
		return err
	}
	for _, sdb := range handles {
		var folderID string
		if err := sdb.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&folderID); err != nil {
			continue
		}
		if isSeen != nil {
			if _, err := sdb.Exec(`UPDATE messages SET is_seen = ? WHERE id = ?`, boolToInt(*isSeen), id); err != nil {
				return err
			}
		}
		if isFlagged != nil {
			if _, err := sdb.Exec(`UPDATE messages SET is_flagged = ? WHERE id = ?`, boolToInt(*isFlagged), id); err != nil {
				return err
			}
		}
		if folderID != "" {
			_ = s.RefreshFolderCounts(accountID, folderID)
		}
		return nil
	}
	return nil
}

func (s *Store) MoveMessageLocal(accountID, id, targetFolderID string) error {
	_, handles, _, err := s.allShardHandles(accountID)
	if err != nil {
		return err
	}
	for _, sdb := range handles {
		var oldFolderID string
		if err := sdb.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&oldFolderID); err != nil {
			continue
		}
		if _, err := sdb.Exec(`UPDATE messages SET folder_id = ? WHERE id = ?`, targetFolderID, id); err != nil {
			return err
		}
		if oldFolderID != "" {
			_ = s.RefreshFolderCounts(accountID, oldFolderID)
		}
		_ = s.RefreshFolderCounts(accountID, targetFolderID)
		return nil
	}
	return nil
}

func (s *Store) DeleteMessageLocal(accountID, id string) error {
	p, handles, infos, err := s.allShardHandles(accountID)
	if err != nil {
		return err
	}
	for i, sdb := range handles {
		var folderID string
		if err := sdb.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&folderID); err != nil {
			continue
		}
		_, _ = sdb.Exec(`DELETE FROM messages_fts WHERE message_id = ?`, id)
		if _, err := sdb.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
			return err
		}
		s.recordShardStats(p, infos[i].ShardIndex)
		if folderID != "" {
			_ = s.RefreshFolderCounts(accountID, folderID)
		}
		return nil
	}
	return nil
}

// Drafts CRUD (stored in each account's meta.db)

func (s *Store) UpsertDraft(d *Draft) error {
	p, err := s.getAccountPool(d.AccountID)
	if err != nil {
		return err
	}
	toJSON, _ := json.Marshal(d.To)
	ccJSON, _ := json.Marshal(d.Cc)
	bccJSON, _ := json.Marshal(d.Bcc)
	_, err = p.metaDB.Exec(`
		INSERT INTO drafts (id, account_id, to_json, cc_json, bcc_json, subject, body_html, body_text, in_reply_to, references_header, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			account_id = excluded.account_id,
			to_json = excluded.to_json,
			cc_json = excluded.cc_json,
			bcc_json = excluded.bcc_json,
			subject = excluded.subject,
			body_html = excluded.body_html,
			body_text = excluded.body_text,
			in_reply_to = excluded.in_reply_to,
			references_header = excluded.references_header,
			updated_at = excluded.updated_at`,
		d.ID, d.AccountID, string(toJSON), string(ccJSON), string(bccJSON),
		d.Subject, d.BodyHTML, d.BodyText, d.InReplyTo, d.ReferencesHeader, d.UpdatedAt.UTC(),
	)
	return err
}

func (s *Store) ListDrafts(accountID string) ([]Draft, error) {
	if accountID != "" {
		return s.listDraftsInAccount(accountID)
	}
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	var all []Draft
	for _, acc := range accounts {
		ds, err := s.listDraftsInAccount(acc.ID)
		if err != nil {
			continue
		}
		all = append(all, ds...)
	}
	slices.SortFunc(all, func(a, b Draft) int {
		if a.UpdatedAt.After(b.UpdatedAt) {
			return -1
		}
		if a.UpdatedAt.Before(b.UpdatedAt) {
			return 1
		}
		return 0
	})
	if all == nil {
		all = []Draft{}
	}
	return all, nil
}

func (s *Store) listDraftsInAccount(accountID string) ([]Draft, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	rows, err := p.metaDB.Query(`
		SELECT id, account_id, to_json, cc_json, bcc_json, subject, body_html, body_text, in_reply_to, references_header, updated_at
		FROM drafts ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Draft
	for rows.Next() {
		var d Draft
		var toJ, ccJ, bccJ string
		if err := rows.Scan(&d.ID, &d.AccountID, &toJ, &ccJ, &bccJ, &d.Subject, &d.BodyHTML, &d.BodyText, &d.InReplyTo, &d.ReferencesHeader, &d.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(toJ), &d.To)
		_ = json.Unmarshal([]byte(ccJ), &d.Cc)
		_ = json.Unmarshal([]byte(bccJ), &d.Bcc)
		out = append(out, d)
	}
	if out == nil {
		out = []Draft{}
	}
	return out, rows.Err()
}

func (s *Store) DeleteDraft(id string) error {
	accounts, err := s.ListAccounts()
	if err != nil {
		return err
	}
	for _, acc := range accounts {
		p, err := s.getAccountPool(acc.ID)
		if err != nil {
			continue
		}
		res, err := p.metaDB.Exec(`DELETE FROM drafts WHERE id = ?`, id)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				return nil
			}
		}
	}
	return nil
}
