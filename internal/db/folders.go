package db

import (
	"database/sql"
	"errors"
)

// Folder represents an IMAP mailbox folder belonging to an account.
type Folder struct {
	ID          string `json:"id"`
	AccountID   string `json:"accountId"`
	RemoteName  string `json:"remoteName"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"` // inbox, sent, drafts, trash, junk, archive, all, custom
	Delimiter   string `json:"delimiter"`
	UIDValidity uint32 `json:"uidValidity"`
	LastUID     uint32 `json:"lastUid"`
	TotalCount  int    `json:"totalCount"`
	UnreadCount int    `json:"unreadCount"`
	SortOrder   int    `json:"sortOrder"`
}

func (s *Store) UpsertFolder(f *Folder) (*Folder, error) {
	existing, err := s.GetFolderByRemoteName(f.AccountID, f.RemoteName)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		_, err = s.DB.Exec(`
			UPDATE folders SET display_name = ?, role = ?, delimiter = ?, sort_order = ?
			WHERE id = ?`,
			f.DisplayName, f.Role, f.Delimiter, f.SortOrder, existing.ID,
		)
		if err != nil {
			return nil, err
		}
		existing.DisplayName = f.DisplayName
		existing.Role = f.Role
		existing.Delimiter = f.Delimiter
		existing.SortOrder = f.SortOrder
		return existing, nil
	}

	_, err = s.DB.Exec(`
		INSERT INTO folders (id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.AccountID, f.RemoteName, f.DisplayName, f.Role, f.Delimiter,
		f.UIDValidity, f.LastUID, f.TotalCount, f.UnreadCount, f.SortOrder,
	)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (s *Store) GetFolder(id string) (*Folder, error) {
	row := s.DB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order
		FROM folders WHERE id = ?`, id)
	var f Folder
	err := row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

func (s *Store) GetFolderByRemoteName(accountID, remoteName string) (*Folder, error) {
	row := s.DB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order
		FROM folders WHERE account_id = ? AND remote_name = ?`, accountID, remoteName)
	var f Folder
	err := row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

func (s *Store) GetFolderByRole(accountID, role string) (*Folder, error) {
	row := s.DB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order
		FROM folders WHERE account_id = ? AND role = ? ORDER BY sort_order ASC LIMIT 1`, accountID, role)
	var f Folder
	err := row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

func (s *Store) ListFolders(accountID string) ([]*Folder, error) {
	var rows *sql.Rows
	var err error
	if accountID != "" {
		rows, err = s.DB.Query(`
			SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order
			FROM folders WHERE account_id = ? ORDER BY sort_order ASC, display_name ASC`, accountID)
	} else {
		rows, err = s.DB.Query(`
			SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, total_count, unread_count, sort_order
			FROM folders ORDER BY account_id, sort_order ASC, display_name ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &f.TotalCount, &f.UnreadCount, &f.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

func (s *Store) UpdateFolderSyncState(folderID string, uidValidity, lastUID uint32) error {
	_, err := s.DB.Exec(`UPDATE folders SET uid_validity = ?, last_uid = ? WHERE id = ?`, uidValidity, lastUID, folderID)
	return err
}

func (s *Store) RefreshFolderCounts(folderID string) error {
	_, err := s.DB.Exec(`
		UPDATE folders SET
			total_count = (SELECT COUNT(*) FROM messages WHERE folder_id = folders.id),
			unread_count = (SELECT COUNT(*) FROM messages WHERE folder_id = folders.id AND is_seen = 0)
		WHERE id = ?`, folderID)
	return err
}

// UnifiedCounts summarizes unread/total counts for Thunderbird-style Unified Folders.
type UnifiedCounts struct {
	InboxUnread   int `json:"inboxUnread"`
	InboxTotal    int `json:"inboxTotal"`
	StarredTotal  int `json:"starredTotal"`
	SentTotal     int `json:"sentTotal"`
	DraftsTotal   int `json:"draftsTotal"`
	TrashTotal    int `json:"trashTotal"`
	JunkTotal     int `json:"junkTotal"`
}

func (s *Store) GetUnifiedCounts() (*UnifiedCounts, error) {
	var c UnifiedCounts
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(unread_count),0), COALESCE(SUM(total_count),0) FROM folders WHERE role = 'inbox'`).Scan(&c.InboxUnread, &c.InboxTotal)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM messages WHERE is_flagged = 1`).Scan(&c.StarredTotal)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'sent'`).Scan(&c.SentTotal)
	var imapDrafts, localDrafts int
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'drafts'`).Scan(&imapDrafts)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM drafts`).Scan(&localDrafts)
	c.DraftsTotal = imapDrafts + localDrafts
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'trash'`).Scan(&c.TrashTotal)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'junk'`).Scan(&c.JunkTotal)
	return &c, nil
}
