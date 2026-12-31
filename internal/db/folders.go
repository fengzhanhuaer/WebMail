package db

import (
	"database/sql"
	"errors"
)

// Folder represents an IMAP mailbox folder stored in its account's meta.db.
type Folder struct {
	ID          string `json:"id"`
	AccountID   string `json:"accountId"`
	RemoteName  string `json:"remoteName"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"` // inbox, sent, drafts, trash, junk, archive, all, custom
	Delimiter     string `json:"delimiter"`
	UIDValidity   uint32 `json:"uidValidity"`
	LastUID       uint32 `json:"lastUid"`
	HistorySynced bool   `json:"historySynced"`
	TotalCount    int    `json:"totalCount"`
	UnreadCount int    `json:"unreadCount"`
	SortOrder   int    `json:"sortOrder"`
}

func (s *Store) UpsertFolder(f *Folder) (*Folder, error) {
	p, err := s.getAccountPool(f.AccountID)
	if err != nil {
		return nil, err
	}

	existing, err := s.GetFolderByRemoteName(f.AccountID, f.RemoteName)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		_, err = p.metaDB.Exec(`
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

	_, err = p.metaDB.Exec(`
		INSERT INTO folders (id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, history_synced, total_count, unread_count, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.AccountID, f.RemoteName, f.DisplayName, f.Role, f.Delimiter,
		f.UIDValidity, f.LastUID, boolToInt(f.HistorySynced), f.TotalCount, f.UnreadCount, f.SortOrder,
	)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (s *Store) GetFolder(id string) (*Folder, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		f, err := s.GetFolderInAccount(acc.ID, id)
		if err != nil {
			continue
		}
		if f != nil {
			return f, nil
		}
	}
	return nil, nil
}

func (s *Store) GetFolderInAccount(accountID, folderID string) (*Folder, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	row := p.metaDB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, history_synced, total_count, unread_count, sort_order
		FROM folders WHERE id = ?`, folderID)
	var f Folder
	var histSynced int
	err = row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &histSynced, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	f.HistorySynced = histSynced != 0
	return &f, err
}

func (s *Store) GetFolderByRemoteName(accountID, remoteName string) (*Folder, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	row := p.metaDB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, history_synced, total_count, unread_count, sort_order
		FROM folders WHERE account_id = ? AND remote_name = ?`, accountID, remoteName)
	var f Folder
	var histSynced int
	err = row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &histSynced, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	f.HistorySynced = histSynced != 0
	return &f, err
}

func (s *Store) GetFolderByRole(accountID, role string) (*Folder, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	row := p.metaDB.QueryRow(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, history_synced, total_count, unread_count, sort_order
		FROM folders WHERE account_id = ? AND role = ? ORDER BY sort_order ASC LIMIT 1`, accountID, role)
	var f Folder
	var histSynced int
	err = row.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &histSynced, &f.TotalCount, &f.UnreadCount, &f.SortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	f.HistorySynced = histSynced != 0
	return &f, err
}

func (s *Store) ListFolders(accountID string) ([]*Folder, error) {
	if accountID != "" {
		return s.listFoldersInAccount(accountID)
	}
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	var all []*Folder
	for _, acc := range accounts {
		fs, err := s.listFoldersInAccount(acc.ID)
		if err != nil {
			continue
		}
		all = append(all, fs...)
	}
	return all, nil
}

func (s *Store) listFoldersInAccount(accountID string) ([]*Folder, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	rows, err := p.metaDB.Query(`
		SELECT id, account_id, remote_name, display_name, role, delimiter, uid_validity, last_uid, history_synced, total_count, unread_count, sort_order
		FROM folders ORDER BY sort_order ASC, display_name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Folder
	for rows.Next() {
		var f Folder
		var histSynced int
		if err := rows.Scan(&f.ID, &f.AccountID, &f.RemoteName, &f.DisplayName, &f.Role, &f.Delimiter, &f.UIDValidity, &f.LastUID, &histSynced, &f.TotalCount, &f.UnreadCount, &f.SortOrder); err != nil {
			return nil, err
		}
		f.HistorySynced = histSynced != 0
		out = append(out, &f)
	}
	return out, rows.Err()
}

func (s *Store) UpdateFolderSyncState(accountID, folderID string, uidValidity, lastUID uint32, historySynced bool) error {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return err
	}
	_, err = p.metaDB.Exec(
		`UPDATE folders SET uid_validity = ?, last_uid = ?, history_synced = ? WHERE id = ?`,
		uidValidity, lastUID, boolToInt(historySynced), folderID,
	)
	return err
}

// UpdateFolderRemoteName updates a folder's remote_name in-place (used when seamlessly upgrading
// an existing IMAP Outlook folder to Microsoft Graph Mail API without duplicating folders/messages).
func (s *Store) UpdateFolderRemoteName(accountID, folderID, remoteName string) error {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return err
	}
	_, err = p.metaDB.Exec(`UPDATE folders SET remote_name = ? WHERE id = ?`, remoteName, folderID)
	return err
}

// RefreshFolderCounts aggregates message totals/unread across all mail_XXXX.db shards for an account.
func (s *Store) RefreshFolderCounts(accountID, folderID string) error {
	p, handles, _, err := s.allShardHandles(accountID)
	if err != nil {
		return err
	}
	totalCount := 0
	unreadCount := 0
	for _, sdb := range handles {
		var t, u int
		_ = sdb.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN is_seen = 0 THEN 1 ELSE 0 END), 0) FROM messages WHERE folder_id = ?`, folderID).Scan(&t, &u)
		totalCount += t
		unreadCount += u
	}
	_, err = p.metaDB.Exec(`UPDATE folders SET total_count = ?, unread_count = ? WHERE id = ?`, totalCount, unreadCount, folderID)
	return err
}

// UnifiedCounts summarizes unread/total counts across all per-account meta & sharded mail databases.
type UnifiedCounts struct {
	InboxUnread  int `json:"inboxUnread"`
	InboxTotal   int `json:"inboxTotal"`
	StarredTotal int `json:"starredTotal"`
	SentTotal    int `json:"sentTotal"`
	DraftsTotal  int `json:"draftsTotal"`
	TrashTotal   int `json:"trashTotal"`
	JunkTotal    int `json:"junkTotal"`
	JunkUnread   int `json:"junkUnread"`
}

func (s *Store) GetUnifiedCounts() (*UnifiedCounts, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}
	var c UnifiedCounts
	for _, acc := range accounts {
		p, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}
		var inU, inT, sentT, imapDr, locDr, trashT, junkT, junkU int
		_ = p.metaDB.QueryRow(`SELECT COALESCE(SUM(unread_count),0), COALESCE(SUM(total_count),0) FROM folders WHERE role = 'inbox'`).Scan(&inU, &inT)
		_ = p.metaDB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'sent'`).Scan(&sentT)
		_ = p.metaDB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'drafts'`).Scan(&imapDr)
		_ = p.metaDB.QueryRow(`SELECT COUNT(*) FROM drafts`).Scan(&locDr)
		_ = p.metaDB.QueryRow(`SELECT COALESCE(SUM(total_count),0) FROM folders WHERE role = 'trash'`).Scan(&trashT)
		_ = p.metaDB.QueryRow(`SELECT COALESCE(SUM(unread_count),0), COALESCE(SUM(total_count),0) FROM folders WHERE role = 'junk'`).Scan(&junkU, &junkT)

		starT := 0
		for _, sdb := range handles {
			var st int
			_ = sdb.QueryRow(`SELECT COUNT(*) FROM messages WHERE is_flagged = 1`).Scan(&st)
			starT += st
		}

		c.InboxUnread += inU
		c.InboxTotal += inT
		c.StarredTotal += starT
		c.SentTotal += sentT
		c.DraftsTotal += imapDr + locDr
		c.TrashTotal += trashT
		c.JunkTotal += junkT
		c.JunkUnread += junkU
	}
	return &c, nil
}
