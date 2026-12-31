package db

import (
	"database/sql"
	"errors"
)

// ListFolderGraphIDs returns bidirectional maps between Microsoft Graph message IDs and local uint32 UIDs
// for a Graph-synced folder inside the account's meta.db.
func (s *Store) ListFolderGraphIDs(accountID, folderID string) (map[string]uint32, map[uint32]string, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := p.metaDB.Query(`SELECT graph_id, uid FROM graph_messages WHERE folder_id = ?`, folderID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	byGraphID := make(map[string]uint32)
	byUID := make(map[uint32]string)
	for rows.Next() {
		var gid string
		var uid uint32
		if err := rows.Scan(&gid, &uid); err == nil {
			byGraphID[gid] = uid
			byUID[uid] = gid
		}
	}
	return byGraphID, byUID, rows.Err()
}

// UpsertGraphMessageMapping persists the (folder_id, uid) <-> graph_id mapping for a Graph-synced email.
func (s *Store) UpsertGraphMessageMapping(accountID, folderID string, uid uint32, graphID string) error {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return err
	}
	_, err = p.metaDB.Exec(`
		INSERT INTO graph_messages (folder_id, uid, graph_id)
		VALUES (?, ?, ?)
		ON CONFLICT(folder_id, uid) DO UPDATE SET graph_id = excluded.graph_id`,
		folderID, uid, graphID,
	)
	return err
}

// GetGraphMessageID resolves the Microsoft Graph message ID for a locally stored (folder_id, uid).
func (s *Store) GetGraphMessageID(accountID, folderID string, uid uint32) (string, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return "", err
	}
	var gid string
	err = p.metaDB.QueryRow(`SELECT graph_id FROM graph_messages WHERE folder_id = ? AND uid = ?`, folderID, uid).Scan(&gid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return gid, err
}

// DeleteGraphMessageMapping removes a message mapping after remote deletion or move.
func (s *Store) DeleteGraphMessageMapping(accountID, folderID string, uid uint32) error {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return err
	}
	_, err = p.metaDB.Exec(`DELETE FROM graph_messages WHERE folder_id = ? AND uid = ?`, folderID, uid)
	return err
}

// AccountUsesGraphMail reports whether an account already has folders synced via Microsoft Graph Mail API.
func (s *Store) AccountUsesGraphMail(accountID string) bool {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return false
	}
	var n int
	if err := p.metaDB.QueryRow(`SELECT COUNT(*) FROM folders WHERE account_id = ? AND remote_name LIKE 'graph:%'`, accountID).Scan(&n); err != nil {
		return false
	}
	return n > 0
}
