package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Account represents a configured email account stored in master.db.
// Its emails, folders, drafts, and attachments live in an isolated DB at accounts/<DBDir>/mail.db.
type Account struct {
	ID              string     `json:"id"`
	Provider        string     `json:"provider"`
	DisplayName     string     `json:"displayName"`
	Email           string     `json:"email"`
	Color           string     `json:"color"`
	AuthMethod      string     `json:"authMethod"`
	IMAPHost        string     `json:"imapHost"`
	IMAPPort        int        `json:"imapPort"`
	IMAPSecurity    string     `json:"imapSecurity"`
	SMTPHost        string     `json:"smtpHost"`
	SMTPPort        int        `json:"smtpPort"`
	SMTPSecurity    string     `json:"smtpSecurity"`
	Username        string     `json:"username"`
	PasswordEnc     string     `json:"-"`
	AccessTokenEnc  string     `json:"-"`
	RefreshTokenEnc string     `json:"-"`
	TokenExpiry     *time.Time `json:"tokenExpiry,omitempty"`
	RequiresIMAPID  bool       `json:"requiresImapId"`
	SyncEnabled     bool       `json:"syncEnabled"`
	DBDir           string     `json:"dbDir"`
	CardDAVURL      string     `json:"carddavUrl"`
	SortOrder       int        `json:"sortOrder"`
	LastSyncAt      *time.Time `json:"lastSyncAt,omitempty"`
	LastError       string     `json:"lastError"`
	CreatedAt       time.Time  `json:"createdAt"`
}

func (s *Store) CreateAccount(a *Account) error {
	if a.DBDir == "" {
		a.DBDir = MakeAccountDBDir(a.Provider, a.Email, a.ID)
	}
	if a.SortOrder == 0 {
		var maxOrder int
		if err := s.MasterDB.QueryRow(`SELECT COALESCE(MAX(sort_order), 0) FROM accounts`).Scan(&maxOrder); err == nil {
			a.SortOrder = maxOrder + 1
		}
	}
	_, err := s.MasterDB.Exec(`
		INSERT INTO accounts (
			id, provider, display_name, email, color, auth_method,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, password_enc, access_token_enc, refresh_token_enc, token_expiry,
			requires_imap_id, sync_enabled, db_dir, carddav_url, sort_order, last_error, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Provider, a.DisplayName, a.Email, a.Color, a.AuthMethod,
		a.IMAPHost, a.IMAPPort, a.IMAPSecurity, a.SMTPHost, a.SMTPPort, a.SMTPSecurity,
		a.Username, a.PasswordEnc, a.AccessTokenEnc, a.RefreshTokenEnc, a.TokenExpiry,
		boolToInt(a.RequiresIMAPID), boolToInt(a.SyncEnabled), a.DBDir, a.CardDAVURL, a.SortOrder, a.LastError, a.CreatedAt.UTC(),
	)
	if err != nil {
		return err
	}
	// Pre-initialize the account's dedicated meta.db and mail_0001.db shard immediately.
	_, err = s.getAccountPool(a.ID)
	return err
}

func (s *Store) UpdateAccount(a *Account) error {
	_, err := s.MasterDB.Exec(`
		UPDATE accounts SET
			provider = ?, display_name = ?, email = ?, color = ?, auth_method = ?,
			imap_host = ?, imap_port = ?, imap_security = ?,
			smtp_host = ?, smtp_port = ?, smtp_security = ?,
			username = ?, password_enc = ?, access_token_enc = ?, refresh_token_enc = ?, token_expiry = ?,
			requires_imap_id = ?, sync_enabled = ?, carddav_url = ?
		WHERE id = ?`,
		a.Provider, a.DisplayName, a.Email, a.Color, a.AuthMethod,
		a.IMAPHost, a.IMAPPort, a.IMAPSecurity,
		a.SMTPHost, a.SMTPPort, a.SMTPSecurity,
		a.Username, a.PasswordEnc, a.AccessTokenEnc, a.RefreshTokenEnc, a.TokenExpiry,
		boolToInt(a.RequiresIMAPID), boolToInt(a.SyncEnabled), a.CardDAVURL, a.ID,
	)
	return err
}

func (s *Store) UpdateAccountTokens(id, accessEnc, refreshEnc string, expiry time.Time) error {
	_, err := s.MasterDB.Exec(`
		UPDATE accounts SET auth_method = 'oauth2', access_token_enc = ?, refresh_token_enc = ?, token_expiry = ?, last_error = ''
		WHERE id = ?`,
		accessEnc, refreshEnc, expiry.UTC(), id,
	)
	return err
}

func (s *Store) UpdateAccountSyncStatus(id string, syncedAt *time.Time, lastErr string) error {
	if syncedAt != nil {
		t := syncedAt.UTC()
		_, err := s.MasterDB.Exec(`UPDATE accounts SET last_sync_at = ?, last_error = ? WHERE id = ?`, t, lastErr, id)
		return err
	}
	_, err := s.MasterDB.Exec(`UPDATE accounts SET last_error = ? WHERE id = ?`, lastErr, id)
	return err
}

func (s *Store) DeleteAccount(id string) error {
	acc, _ := s.GetAccount(id)
	s.CloseAccountDB(id)

	_, err := s.MasterDB.Exec(`DELETE FROM accounts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if acc != nil && acc.DBDir != "" {
		_ = os.RemoveAll(filepath.Join(s.DataDir, "accounts", acc.DBDir))
	}
	return nil
}

// ReorderAccounts updates sort_order for the supplied account IDs in order.
func (s *Store) ReorderAccounts(ids []string) error {
	tx, err := s.MasterDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for idx, id := range ids {
		if _, err := tx.Exec(`UPDATE accounts SET sort_order = ? WHERE id = ?`, idx+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetAccount(id string) (*Account, error) {
	row := s.MasterDB.QueryRow(`
		SELECT id, provider, display_name, email, color, auth_method,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, password_enc, access_token_enc, refresh_token_enc, token_expiry,
			requires_imap_id, sync_enabled, db_dir, carddav_url, sort_order, last_sync_at, last_error, created_at
		FROM accounts WHERE id = ?`, id)
	a, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) FindAccountByEmailAndProvider(email, provider string) (*Account, error) {
	row := s.MasterDB.QueryRow(`
		SELECT id, provider, display_name, email, color, auth_method,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, password_enc, access_token_enc, refresh_token_enc, token_expiry,
			requires_imap_id, sync_enabled, db_dir, carddav_url, sort_order, last_sync_at, last_error, created_at
		FROM accounts WHERE lower(email) = lower(?) AND provider = ? LIMIT 1`, email, provider)
	a, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

func (s *Store) ListAccounts() ([]*Account, error) {
	rows, err := s.MasterDB.Query(`
		SELECT id, provider, display_name, email, color, auth_method,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, password_enc, access_token_enc, refresh_token_enc, token_expiry,
			requires_imap_id, sync_enabled, db_dir, carddav_url, sort_order, last_sync_at, last_error, created_at
		FROM accounts ORDER BY sort_order ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanAccount(sc scanner) (*Account, error) {
	var a Account
	var reqID, syncEn int
	var tokenExp, lastSync sql.NullTime
	err := sc.Scan(
		&a.ID, &a.Provider, &a.DisplayName, &a.Email, &a.Color, &a.AuthMethod,
		&a.IMAPHost, &a.IMAPPort, &a.IMAPSecurity, &a.SMTPHost, &a.SMTPPort, &a.SMTPSecurity,
		&a.Username, &a.PasswordEnc, &a.AccessTokenEnc, &a.RefreshTokenEnc, &tokenExp,
		&reqID, &syncEn, &a.DBDir, &a.CardDAVURL, &a.SortOrder, &lastSync, &a.LastError, &a.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	a.RequiresIMAPID = reqID != 0
	a.SyncEnabled = syncEn != 0
	if tokenExp.Valid {
		t := tokenExp.Time
		a.TokenExpiry = &t
	}
	if lastSync.Valid {
		t := lastSync.Time
		a.LastSyncAt = &t
	}
	return &a, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
