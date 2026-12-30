package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	MessageID   string `json:"messageId"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	ContentID   string `json:"contentId,omitempty"`
	IsInline    bool   `json:"isInline"`
	SizeBytes   int64  `json:"sizeBytes"`
	StoragePath string `json:"-"`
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

// Draft represents a locally saved compose draft.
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

// MessageQuery defines filters for listing/searching messages.
type MessageQuery struct {
	View      string // "unified:inbox", "unified:starred", "unified:sent", "unified:drafts", "unified:trash", "unified:junk", "unified:all"
	AccountID string
	FolderID  string
	Search    string
	Filter    string // "all", "unread", "starred", "attachments"
	Limit     int
	Offset    int
}

func (s *Store) UpsertMessage(m *MessageDetail) error {
	toJSON, _ := json.Marshal(m.To)
	ccJSON, _ := json.Marshal(m.Cc)
	bccJSON, _ := json.Marshal(m.Bcc)

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Check if folder_id + uid already exists so we keep its stable ID.
	var existingID string
	err = tx.QueryRow(`SELECT id FROM messages WHERE folder_id = ? AND uid = ?`, m.FolderID, m.UID).Scan(&existingID)
	if err == nil && existingID != "" {
		m.ID = existingID
		_, err = tx.Exec(`
			UPDATE messages SET
				is_seen = ?, is_flagged = ?, is_answered = ?, is_draft = ?
			WHERE id = ?`,
			boolToInt(m.IsSeen), boolToInt(m.IsFlagged), boolToInt(m.IsAnswered), boolToInt(m.IsDraft), m.ID,
		)
		if err != nil {
			return err
		}
		return tx.Commit()
	}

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

	// Update FTS5 index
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

	return tx.Commit()
}

func (s *Store) ListMessages(q MessageQuery) ([]MessageSummary, int, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}

	var where []string
	var args []any

	if q.FolderID != "" {
		where = append(where, "m.folder_id = ?")
		args = append(args, q.FolderID)
	} else if q.View != "" {
		switch q.View {
		case "unified:inbox":
			where = append(where, "f.role = 'inbox'")
		case "unified:starred":
			where = append(where, "m.is_flagged = 1")
		case "unified:sent":
			where = append(where, "f.role = 'sent'")
		case "unified:drafts":
			where = append(where, "f.role = 'drafts'")
		case "unified:trash":
			where = append(where, "f.role = 'trash'")
		case "unified:junk":
			where = append(where, "f.role = 'junk'")
		case "unified:all":
			where = append(where, "f.role NOT IN ('trash', 'junk')")
		}
	}

	if q.AccountID != "" {
		where = append(where, "m.account_id = ?")
		args = append(args, q.AccountID)
	}

	switch q.Filter {
	case "unread":
		where = append(where, "m.is_seen = 0")
	case "starred":
		where = append(where, "m.is_flagged = 1")
	case "attachments":
		where = append(where, "m.has_attachments = 1")
	}

	search := strings.TrimSpace(q.Search)
	if search != "" {
		// Use FTS5 trigram for >= 3 runes; LIKE fallback for short 1-2 char CJK/ASCII queries.
		if utf8.RuneCountInString(search) >= 3 {
			escaped := `"` + strings.ReplaceAll(search, `"`, `""`) + `"`
			where = append(where, "m.id IN (SELECT message_id FROM messages_fts WHERE messages_fts MATCH ?)")
			args = append(args, escaped)
		} else {
			like := "%" + search + "%"
			where = append(where, "(m.subject LIKE ? OR m.from_name LIKE ? OR m.from_email LIKE ? OR m.body_text LIKE ?)")
			args = append(args, like, like, like, like)
		}
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	countSQL := fmt.Sprintf(`
		SELECT COUNT(*)
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		JOIN accounts a ON a.id = m.account_id
		%s`, whereSQL)
	var total int
	if err := s.DB.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	querySQL := fmt.Sprintf(`
		SELECT m.id, m.account_id, a.display_name, a.email, a.color, a.provider,
			m.folder_id, f.display_name, f.role, m.uid,
			m.subject, m.from_name, m.from_email, m.to_json, m.snippet,
			m.date, m.size_bytes, m.is_seen, m.is_flagged, m.is_answered, m.is_draft, m.has_attachments
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		JOIN accounts a ON a.id = m.account_id
		%s
		ORDER BY m.date DESC, m.uid DESC
		LIMIT ? OFFSET ?`, whereSQL)

	listArgs := append(append([]any{}, args...), q.Limit, q.Offset)
	rows, err := s.DB.Query(querySQL, listArgs...)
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
			&item.ID, &item.AccountID, &item.AccountName, &item.AccountEmail, &item.AccountColor, &item.Provider,
			&item.FolderID, &item.FolderName, &item.FolderRole, &item.UID,
			&item.Subject, &item.FromName, &item.FromEmail, &toJSON, &item.Snippet,
			&item.Date, &item.SizeBytes, &seen, &flagged, &answered, &draft, &hasAtt,
		)
		if err != nil {
			return nil, 0, err
		}
		_ = json.Unmarshal([]byte(toJSON), &item.To)
		item.IsSeen = seen != 0
		item.IsFlagged = flagged != 0
		item.IsAnswered = answered != 0
		item.IsDraft = draft != 0
		item.HasAttachments = hasAtt != 0
		out = append(out, item)
	}
	if out == nil {
		out = []MessageSummary{}
	}
	return out, total, rows.Err()
}

func (s *Store) GetMessage(id string) (*MessageDetail, error) {
	row := s.DB.QueryRow(`
		SELECT m.id, m.account_id, a.display_name, a.email, a.color, a.provider,
			m.folder_id, f.display_name, f.role, m.uid,
			m.message_id_header, m.in_reply_to, m.references_header,
			m.subject, m.from_name, m.from_email, m.to_json, m.cc_json, m.bcc_json, m.reply_to,
			m.snippet, m.body_text, m.body_html, m.date, m.size_bytes,
			m.is_seen, m.is_flagged, m.is_answered, m.is_draft, m.has_attachments
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		JOIN accounts a ON a.id = m.account_id
		WHERE m.id = ?`, id)

	var d MessageDetail
	var toJSON, ccJSON, bccJSON string
	var seen, flagged, answered, draft, hasAtt int
	err := row.Scan(
		&d.ID, &d.AccountID, &d.AccountName, &d.AccountEmail, &d.AccountColor, &d.Provider,
		&d.FolderID, &d.FolderName, &d.FolderRole, &d.UID,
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
	_ = json.Unmarshal([]byte(toJSON), &d.To)
	_ = json.Unmarshal([]byte(ccJSON), &d.Cc)
	_ = json.Unmarshal([]byte(bccJSON), &d.Bcc)
	d.IsSeen = seen != 0
	d.IsFlagged = flagged != 0
	d.IsAnswered = answered != 0
	d.IsDraft = draft != 0
	d.HasAttachments = hasAtt != 0

	atts, err := s.ListAttachments(d.ID)
	if err != nil {
		return nil, err
	}
	d.Attachments = atts
	return &d, nil
}

func (s *Store) ListAttachments(messageID string) ([]Attachment, error) {
	rows, err := s.DB.Query(`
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
		a.IsInline = isInline != 0
		out = append(out, a)
	}
	if out == nil {
		out = []Attachment{}
	}
	return out, rows.Err()
}

func (s *Store) GetAttachment(id string) (*Attachment, error) {
	var a Attachment
	var isInline int
	err := s.DB.QueryRow(`
		SELECT id, message_id, filename, content_type, content_id, is_inline, size_bytes, storage_path
		FROM attachments WHERE id = ?`, id).
		Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.ContentID, &isInline, &a.SizeBytes, &a.StoragePath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.IsInline = isInline != 0
	return &a, nil
}

func (s *Store) UpdateMessageFlags(id string, isSeen, isFlagged *bool) error {
	if isSeen != nil {
		if _, err := s.DB.Exec(`UPDATE messages SET is_seen = ? WHERE id = ?`, boolToInt(*isSeen), id); err != nil {
			return err
		}
	}
	if isFlagged != nil {
		if _, err := s.DB.Exec(`UPDATE messages SET is_flagged = ? WHERE id = ?`, boolToInt(*isFlagged), id); err != nil {
			return err
		}
	}
	var folderID string
	if err := s.DB.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&folderID); err == nil {
		_ = s.RefreshFolderCounts(folderID)
	}
	return nil
}

func (s *Store) MoveMessageLocal(id, targetFolderID string) error {
	var oldFolderID string
	_ = s.DB.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&oldFolderID)
	if _, err := s.DB.Exec(`UPDATE messages SET folder_id = ? WHERE id = ?`, targetFolderID, id); err != nil {
		return err
	}
	if oldFolderID != "" {
		_ = s.RefreshFolderCounts(oldFolderID)
	}
	_ = s.RefreshFolderCounts(targetFolderID)
	return nil
}

func (s *Store) DeleteMessageLocal(id string) error {
	var folderID string
	_ = s.DB.QueryRow(`SELECT folder_id FROM messages WHERE id = ?`, id).Scan(&folderID)
	_, _ = s.DB.Exec(`DELETE FROM messages_fts WHERE message_id = ?`, id)
	if _, err := s.DB.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
		return err
	}
	if folderID != "" {
		_ = s.RefreshFolderCounts(folderID)
	}
	return nil
}

// Drafts CRUD

func (s *Store) UpsertDraft(d *Draft) error {
	toJSON, _ := json.Marshal(d.To)
	ccJSON, _ := json.Marshal(d.Cc)
	bccJSON, _ := json.Marshal(d.Bcc)
	_, err := s.DB.Exec(`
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
	var rows *sql.Rows
	var err error
	if accountID != "" {
		rows, err = s.DB.Query(`
			SELECT id, account_id, to_json, cc_json, bcc_json, subject, body_html, body_text, in_reply_to, references_header, updated_at
			FROM drafts WHERE account_id = ? ORDER BY updated_at DESC`, accountID)
	} else {
		rows, err = s.DB.Query(`
			SELECT id, account_id, to_json, cc_json, bcc_json, subject, body_html, body_text, in_reply_to, references_header, updated_at
			FROM drafts ORDER BY updated_at DESC`)
	}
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
	_, err := s.DB.Exec(`DELETE FROM drafts WHERE id = ?`, id)
	return err
}
