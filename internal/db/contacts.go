package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Contact represents a personal or auto-collected address book entry stored in master.db.
type Contact struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Notes           string     `json:"notes"`
	GroupName       string     `json:"groupName"`
	Source          string     `json:"source"` // "manual" | "collected" | "remote"
	AccountID       string     `json:"accountId,omitempty"`
	SendCount       int        `json:"sendCount"`
	LastContactedAt *time.Time `json:"lastContactedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// NormalizeContactEmail cleans an email address (or "Name <addr>" string) and returns (name, lowercaseEmail).
func NormalizeContactEmail(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if addr, err := mail.ParseAddress(s); err == nil && addr.Address != "" {
		return strings.TrimSpace(DecodeRFC2047(addr.Name)), strings.ToLower(strings.TrimSpace(addr.Address))
	}
	s = strings.Trim(s, "<>\"' ")
	if !strings.Contains(s, "@") || strings.ContainsAny(s, " \t\r\n") {
		return "", ""
	}
	return "", strings.ToLower(s)
}

// ListContacts returns contacts filtered by optional query (name/email/notes/group) and optional groupName.
func (s *Store) ListContacts(query, groupName string) ([]Contact, error) {
	var where []string
	var args []any

	if q := strings.TrimSpace(strings.ToLower(query)); q != "" {
		like := "%" + q + "%"
		where = append(where, `(lower(name) LIKE ? OR lower(email) LIKE ? OR lower(notes) LIKE ? OR lower(group_name) LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	if g := strings.TrimSpace(groupName); g != "" {
		where = append(where, `group_name = ?`)
		args = append(args, g)
	}

	sqlStr := `
		SELECT id, name, email, notes, group_name, source, account_id, send_count, last_contacted_at, created_at, updated_at
		FROM contacts`
	if len(where) > 0 {
		sqlStr += " WHERE " + strings.Join(where, " AND ")
	}
	sqlStr += ` ORDER BY send_count DESC, COALESCE(last_contacted_at, updated_at) DESC, lower(name) ASC, lower(email) ASC`

	rows, err := s.MasterDB.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Contact, 0)
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListContactGroups returns distinct non-empty group names sorted alphabetically.
func (s *Store) ListContactGroups() ([]string, error) {
	rows, err := s.MasterDB.Query(`
		SELECT DISTINCT group_name FROM contacts
		WHERE TRIM(group_name) != ''
		ORDER BY lower(group_name) ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetContact fetches a single contact by ID.
func (s *Store) GetContact(id string) (*Contact, error) {
	row := s.MasterDB.QueryRow(`
		SELECT id, name, email, notes, group_name, source, account_id, send_count, last_contacted_at, created_at, updated_at
		FROM contacts WHERE id = ?`, id)
	c, err := scanContact(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpsertManualContact creates or updates a manually-managed contact by email.
func (s *Store) UpsertManualContact(c *Contact) (*Contact, error) {
	parsedName, email := NormalizeContactEmail(c.Email)
	if email == "" {
		return nil, errors.New("请输入有效的邮箱地址")
	}
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = parsedName
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}

	now := time.Now().UTC()
	id := c.ID
	if id == "" {
		id = uuid.NewString()
	}

	// Check if email already exists
	var existingID string
	err := s.MasterDB.QueryRow(`SELECT id FROM contacts WHERE lower(email) = lower(?)`, email).Scan(&existingID)
	if err == nil && existingID != "" {
		_, err = s.MasterDB.Exec(`
			UPDATE contacts
			SET name = ?, email = ?, notes = ?, group_name = ?, source = 'manual', updated_at = ?
			WHERE id = ?`,
			name, email, strings.TrimSpace(c.Notes), strings.TrimSpace(c.GroupName), now, existingID,
		)
		if err != nil {
			return nil, err
		}
		return s.GetContact(existingID)
	}

	_, err = s.MasterDB.Exec(`
		INSERT INTO contacts (id, name, email, notes, group_name, source, send_count, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'manual', 0, ?, ?)`,
		id, name, email, strings.TrimSpace(c.Notes), strings.TrimSpace(c.GroupName), now, now,
	)
	if err != nil {
		return nil, err
	}
	return s.GetContact(id)
}

// UpdateContact updates an existing contact by ID.
func (s *Store) UpdateContact(id string, name, rawEmail, groupName, notes string) (*Contact, error) {
	parsedName, email := NormalizeContactEmail(rawEmail)
	if email == "" {
		return nil, errors.New("请输入有效的邮箱地址")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = parsedName
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}

	_, err := s.MasterDB.Exec(`
		UPDATE contacts
		SET name = ?, email = ?, group_name = ?, notes = ?, source = 'manual', updated_at = ?
		WHERE id = ?`,
		name, email, strings.TrimSpace(groupName), strings.TrimSpace(notes), time.Now().UTC(), id,
	)
	if err != nil {
		return nil, err
	}
	return s.GetContact(id)
}

// DeleteContact removes a contact by ID.
func (s *Store) DeleteContact(id string) error {
	_, err := s.MasterDB.Exec(`DELETE FROM contacts WHERE id = ?`, id)
	return err
}

// RecordContactInteraction inserts or increments usage stats for auto-collected addresses
// (e.g. when sending an email) without overwriting a user's manually-edited contact name.
func (s *Store) RecordContactInteraction(name, rawEmail string, incrementSend bool) error {
	parsedName, email := NormalizeContactEmail(rawEmail)
	if email == "" {
		return nil
	}
	n := strings.TrimSpace(name)
	if n == "" {
		n = parsedName
	}
	if n == "" {
		n = strings.Split(email, "@")[0]
	}

	now := time.Now().UTC()
	inc := 0
	var lastContacted any
	if incrementSend {
		inc = 1
		lastContacted = now
	}

	_, err := s.MasterDB.Exec(`
		INSERT INTO contacts (id, name, email, notes, group_name, source, send_count, last_contacted_at, created_at, updated_at)
		VALUES (?, ?, ?, '', '', 'collected', ?, ?, ?, ?)
		ON CONFLICT(email) DO UPDATE SET
			name = CASE
				WHEN contacts.source = 'manual' AND TRIM(contacts.name) != '' THEN contacts.name
				WHEN TRIM(contacts.name) = '' OR lower(contacts.name) = lower(substr(contacts.email, 1, instr(contacts.email, '@') - 1)) THEN excluded.name
				ELSE contacts.name
			END,
			send_count = contacts.send_count + ?,
			last_contacted_at = COALESCE(?, contacts.last_contacted_at),
			updated_at = ?`,
		uuid.NewString(), n, email, inc, lastContacted, now, now,
		inc, lastContacted, now,
	)
	return err
}

// ImportContactsFromLocalMessages scans all synced accounts' mail shards and extracts unique
// sender/recipient addresses into the contacts table (preserving manually-edited contacts).
func (s *Store) ImportContactsFromLocalMessages() (imported int, scanned int, err error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return 0, 0, err
	}

	ownEmails := make(map[string]struct{}, len(accounts))
	for _, a := range accounts {
		ownEmails[strings.ToLower(strings.TrimSpace(a.Email))] = struct{}{}
	}

	collected := make(map[string]string) // lowercase email -> best display name
	record := func(name, rawEmail string) {
		parsedName, email := NormalizeContactEmail(rawEmail)
		if email == "" {
			return
		}
		if _, isOwn := ownEmails[email]; isOwn {
			return
		}
		n := strings.TrimSpace(DecodeRFC2047(name))
		if n == "" {
			n = parsedName
		}
		prev, exists := collected[email]
		if !exists || (prev == "" && n != "") {
			collected[email] = n
		}
	}

	for _, acc := range accounts {
		_, handles, _, err := s.allShardHandles(acc.ID)
		if err != nil {
			continue
		}
		for _, sdb := range handles {
			rows, err := sdb.Query(`SELECT from_name, from_email, to_json, cc_json FROM messages`)
			if err != nil {
				continue
			}
			for rows.Next() {
				var fromName, fromEmail, toJSON, ccJSON string
				if err := rows.Scan(&fromName, &fromEmail, &toJSON, &ccJSON); err != nil {
					continue
				}
				scanned++
				record(fromName, fromEmail)
				var toList, ccList []Address
				if toJSON != "" && toJSON != "[]" {
					_ = json.Unmarshal([]byte(toJSON), &toList)
					for _, a := range toList {
						record(a.Name, a.Email)
					}
				}
				if ccJSON != "" && ccJSON != "[]" {
					_ = json.Unmarshal([]byte(ccJSON), &ccList)
					for _, a := range ccList {
						record(a.Name, a.Email)
					}
				}
			}
			_ = rows.Close()
		}
	}

	var beforeCount int
	_ = s.MasterDB.QueryRow(`SELECT COUNT(*) FROM contacts`).Scan(&beforeCount)

	for email, name := range collected {
		_ = s.RecordContactInteraction(name, email, false)
	}

	var afterCount int
	_ = s.MasterDB.QueryRow(`SELECT COUNT(*) FROM contacts`).Scan(&afterCount)
	if afterCount > beforeCount {
		imported = afterCount - beforeCount
	}
	return imported, scanned, nil
}

// UpsertRemoteContact inserts or updates a contact synced from a remote address book
// (Google People API, Microsoft Graph, or CardDAV) without overwriting manual edits.
// Returns (added, updated, err).
func (s *Store) UpsertRemoteContact(accountID, rawName, rawEmail, groupName, notes string) (bool, bool, error) {
	parsedName, email := NormalizeContactEmail(rawEmail)
	if email == "" {
		return false, false, nil
	}
	name := strings.TrimSpace(DecodeRFC2047(rawName))
	if name == "" {
		name = parsedName
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	groupName = strings.TrimSpace(groupName)
	notes = strings.TrimSpace(notes)
	now := time.Now().UTC()

	var existingID, existingSource, existingName, existingGroup, existingNotes string
	err := s.MasterDB.QueryRow(`
		SELECT id, source, name, group_name, notes FROM contacts WHERE lower(email) = lower(?)`, email).
		Scan(&existingID, &existingSource, &existingName, &existingGroup, &existingNotes)

	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.MasterDB.Exec(`
			INSERT INTO contacts (id, name, email, notes, group_name, source, account_id, send_count, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'remote', ?, 0, ?, ?)`,
			uuid.NewString(), name, email, notes, groupName, accountID, now, now,
		)
		return err == nil, false, err
	}
	if err != nil {
		return false, false, err
	}

	// Preserve user's manually-edited contact fields, only fill empty fields if needed
	if existingSource == "manual" {
		return false, false, nil
	}

	nextName := existingName
	if name != "" && (existingName == "" || strings.EqualFold(existingName, strings.Split(email, "@")[0]) || existingSource == "remote") {
		nextName = name
	}
	nextGroup := existingGroup
	if groupName != "" && (existingGroup == "" || existingSource == "remote") {
		nextGroup = groupName
	}
	nextNotes := existingNotes
	if notes != "" && (existingNotes == "" || existingSource == "remote") {
		nextNotes = notes
	}

	changed := nextName != existingName || nextGroup != existingGroup || nextNotes != existingNotes || existingSource != "remote"
	if !changed {
		return false, false, nil
	}

	_, err = s.MasterDB.Exec(`
		UPDATE contacts
		SET name = ?, group_name = ?, notes = ?, source = 'remote', account_id = ?, updated_at = ?
		WHERE id = ?`,
		nextName, nextGroup, nextNotes, accountID, now, existingID,
	)
	return false, err == nil, err
}

func scanContact(sc scanner) (Contact, error) {
	var c Contact
	var lastContacted sql.NullTime
	err := sc.Scan(
		&c.ID, &c.Name, &c.Email, &c.Notes, &c.GroupName, &c.Source, &c.AccountID,
		&c.SendCount, &lastContacted, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return Contact{}, err
	}
	if lastContacted.Valid {
		t := lastContacted.Time
		c.LastContactedAt = &t
	}
	return c, nil
}
