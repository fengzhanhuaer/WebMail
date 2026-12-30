package db

import (
	"database/sql"
	"errors"
	"time"
)

// GetSetting retrieves a setting value by key from master.db. Returns ("", nil) if not found.
func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.MasterDB.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

// SetSetting upserts a setting key/value into master.db.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.MasterDB.Exec(
		`INSERT INTO settings(key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UTC(),
	)
	return err
}
