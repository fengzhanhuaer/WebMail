package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// DefaultMaxShardBytes is 2 GiB per mail shard database file.
const DefaultMaxShardBytes int64 = 2 * 1024 * 1024 * 1024

// ShardInfo describes a single mail_XXXX.db shard file belonging to an email account.
type ShardInfo struct {
	ShardIndex   int       `json:"shardIndex"`
	FileName     string    `json:"fileName"`
	IsActive     bool      `json:"isActive"`
	SizeBytes    int64     `json:"sizeBytes"`
	MessageCount int       `json:"messageCount"`
	CreatedAt    time.Time `json:"createdAt"`
}

type accountPool struct {
	mu      sync.Mutex
	dirName string
	baseDir string
	metaDB  *sql.DB
	shards  map[int]*sql.DB // shardIndex -> open *sql.DB
}

// Store manages:
//   - master.db: system login info (settings) & email account registry (accounts)
//   - accounts/<db_dir>/meta.db: per-account folders, drafts, and shard directory
//   - accounts/<db_dir>/mail_0001.db, mail_0002.db, ...: per-account sharded mail DBs (<= MaxShardBytes each)
type Store struct {
	MasterDB      *sql.DB
	DataDir       string
	MaxShardBytes int64

	mu    sync.RWMutex
	pools map[string]*accountPool // keyed by account.ID
}

// Open opens (or creates) master.db inside dataDir with the default 2GB shard limit.
func Open(dataDir string) (*Store, error) {
	return OpenWithShardLimit(dataDir, DefaultMaxShardBytes)
}

// OpenWithShardLimit opens (or creates) master.db with a custom per-shard max size in bytes.
func OpenWithShardLimit(dataDir string, maxShardBytes int64) (*Store, error) {
	if maxShardBytes <= 0 {
		maxShardBytes = DefaultMaxShardBytes
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "accounts"), 0o700); err != nil {
		return nil, fmt.Errorf("create accounts dir: %w", err)
	}

	masterPath := filepath.Join(dataDir, "master.db")
	sqlDB, err := openSQLite(masterPath)
	if err != nil {
		return nil, fmt.Errorf("open master sqlite: %w", err)
	}

	s := &Store{
		MasterDB:      sqlDB,
		DataDir:       dataDir,
		MaxShardBytes: maxShardBytes,
		pools:         make(map[string]*accountPool),
	}
	if err := s.migrateMaster(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate master sqlite: %w", err)
	}
	return s, nil
}

// Close cleanly closes all per-account meta/shard SQLite handles and master.db.
func (s *Store) Close() error {
	s.mu.Lock()
	for id, p := range s.pools {
		p.closeAll()
		delete(s.pools, id)
	}
	s.mu.Unlock()
	return s.MasterDB.Close()
}

func (p *accountPool) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for idx, sdb := range p.shards {
		_ = sdb.Close()
		delete(p.shards, idx)
	}
	if p.metaDB != nil {
		_ = p.metaDB.Close()
		p.metaDB = nil
	}
}

func openSQLite(dbPath string) (*sql.DB, error) {
	dsn := fmt.Sprintf(
		"file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)",
		filepath.ToSlash(dbPath),
	)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(4)
	sqlDB.SetMaxIdleConns(4)
	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return sqlDB, nil
}

func (s *Store) migrateMaster() error {
	schema := `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY,
	provider TEXT NOT NULL,
	display_name TEXT NOT NULL,
	email TEXT NOT NULL,
	color TEXT NOT NULL DEFAULT '#0A84FF',
	auth_method TEXT NOT NULL DEFAULT 'password',
	imap_host TEXT NOT NULL,
	imap_port INTEGER NOT NULL DEFAULT 993,
	imap_security TEXT NOT NULL DEFAULT 'tls',
	smtp_host TEXT NOT NULL,
	smtp_port INTEGER NOT NULL DEFAULT 465,
	smtp_security TEXT NOT NULL DEFAULT 'tls',
	username TEXT NOT NULL,
	password_enc TEXT NOT NULL DEFAULT '',
	access_token_enc TEXT NOT NULL DEFAULT '',
	refresh_token_enc TEXT NOT NULL DEFAULT '',
	token_expiry DATETIME,
	requires_imap_id INTEGER NOT NULL DEFAULT 0,
	sync_enabled INTEGER NOT NULL DEFAULT 1,
	db_dir TEXT NOT NULL DEFAULT '',
	last_sync_at DATETIME,
	last_error TEXT NOT NULL DEFAULT '',
	carddav_url TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS remote_image_whitelist (
	domain TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'domain',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	PRIMARY KEY (domain, kind)
);

CREATE TABLE IF NOT EXISTS contacts (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL DEFAULT '',
	email TEXT NOT NULL UNIQUE,
	notes TEXT NOT NULL DEFAULT '',
	group_name TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'manual',
	account_id TEXT NOT NULL DEFAULT '',
	send_count INTEGER NOT NULL DEFAULT 0,
	last_contacted_at DATETIME,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_contacts_email ON contacts(email);
CREATE INDEX IF NOT EXISTS idx_contacts_name ON contacts(name);
`
	if _, err := s.MasterDB.Exec(schema); err != nil {
		return err
	}
	// Idempotent schema upgrades for existing master.db files
	_, _ = s.MasterDB.Exec(`ALTER TABLE accounts ADD COLUMN carddav_url TEXT NOT NULL DEFAULT ''`)
	_, _ = s.MasterDB.Exec(`ALTER TABLE accounts ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.MasterDB.Exec(`ALTER TABLE contacts ADD COLUMN account_id TEXT NOT NULL DEFAULT ''`)
	return nil
}

func migrateAccountMetaDB(mdb *sql.DB, acc *Account) error {
	schema := `
CREATE TABLE IF NOT EXISTS account_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS shards (
	shard_index INTEGER PRIMARY KEY,
	file_name TEXT NOT NULL UNIQUE,
	is_active INTEGER NOT NULL DEFAULT 1,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	message_count INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS folders (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	remote_name TEXT NOT NULL,
	display_name TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'custom',
	delimiter TEXT NOT NULL DEFAULT '/',
	uid_validity INTEGER NOT NULL DEFAULT 0,
	last_uid INTEGER NOT NULL DEFAULT 0,
	history_synced INTEGER NOT NULL DEFAULT 0,
	total_count INTEGER NOT NULL DEFAULT 0,
	unread_count INTEGER NOT NULL DEFAULT 0,
	sort_order INTEGER NOT NULL DEFAULT 100,
	UNIQUE(account_id, remote_name)
);

CREATE INDEX IF NOT EXISTS idx_folders_role ON folders(role);

CREATE TABLE IF NOT EXISTS drafts (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	to_json TEXT NOT NULL DEFAULT '[]',
	cc_json TEXT NOT NULL DEFAULT '[]',
	bcc_json TEXT NOT NULL DEFAULT '[]',
	subject TEXT NOT NULL DEFAULT '',
	body_html TEXT NOT NULL DEFAULT '',
	body_text TEXT NOT NULL DEFAULT '',
	in_reply_to TEXT NOT NULL DEFAULT '',
	references_header TEXT NOT NULL DEFAULT '',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS remote_image_cache (
	url_hash TEXT PRIMARY KEY,
	url TEXT NOT NULL,
	domain TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT '',
	size_bytes INTEGER NOT NULL DEFAULT 0,
	storage_path TEXT NOT NULL,
	fetched_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_remote_image_cache_domain ON remote_image_cache(domain);

CREATE TABLE IF NOT EXISTS graph_messages (
	folder_id TEXT NOT NULL,
	uid INTEGER NOT NULL,
	graph_id TEXT NOT NULL,
	PRIMARY KEY (folder_id, uid),
	UNIQUE (folder_id, graph_id)
);
`
	if _, err := mdb.Exec(schema); err != nil {
		return err
	}
	// Idempotent schema upgrade for existing per-account meta.db files
	_, _ = mdb.Exec(`ALTER TABLE folders ADD COLUMN history_synced INTEGER NOT NULL DEFAULT 0`)
	if acc != nil {
		_, _ = mdb.Exec(
			`INSERT OR REPLACE INTO account_meta(key, value) VALUES ('account_id', ?), ('email', ?), ('provider', ?)`,
			acc.ID, acc.Email, acc.Provider,
		)
	}
	return nil
}

func migrateMailShardDB(sdb *sql.DB) error {
	schema := `
CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	folder_id TEXT NOT NULL,
	uid INTEGER NOT NULL,
	message_id_header TEXT NOT NULL DEFAULT '',
	in_reply_to TEXT NOT NULL DEFAULT '',
	references_header TEXT NOT NULL DEFAULT '',
	subject TEXT NOT NULL DEFAULT '',
	from_name TEXT NOT NULL DEFAULT '',
	from_email TEXT NOT NULL DEFAULT '',
	to_json TEXT NOT NULL DEFAULT '[]',
	cc_json TEXT NOT NULL DEFAULT '[]',
	bcc_json TEXT NOT NULL DEFAULT '[]',
	reply_to TEXT NOT NULL DEFAULT '',
	snippet TEXT NOT NULL DEFAULT '',
	body_text TEXT NOT NULL DEFAULT '',
	body_html TEXT NOT NULL DEFAULT '',
	date DATETIME NOT NULL,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	is_seen INTEGER NOT NULL DEFAULT 0,
	is_flagged INTEGER NOT NULL DEFAULT 0,
	is_answered INTEGER NOT NULL DEFAULT 0,
	is_draft INTEGER NOT NULL DEFAULT 0,
	has_attachments INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(folder_id, uid)
);

CREATE INDEX IF NOT EXISTS idx_messages_folder_date ON messages(folder_id, date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_date ON messages(date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_flagged ON messages(is_flagged, date DESC);
CREATE INDEX IF NOT EXISTS idx_messages_seen ON messages(is_seen);

CREATE TABLE IF NOT EXISTS attachments (
	id TEXT PRIMARY KEY,
	message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
	filename TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
	content_id TEXT NOT NULL DEFAULT '',
	is_inline INTEGER NOT NULL DEFAULT 0,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	storage_path TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_attachments_message ON attachments(message_id);

CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
	message_id UNINDEXED,
	subject,
	from_text,
	to_text,
	body_text,
	tokenize='trigram'
);
`
	if _, err := sdb.Exec(schema); err != nil {
		return err
	}
	repairRawMultipartDumps(sdb)
	repairNonUTF8Messages(sdb)
	return nil
}

// repairNonUTF8Messages decodes previously stored legacy emails that contained raw 8-bit GBK/GB18030
// bytes in Subject/From/Snippet/Body so both list views and FTS search work cleanly without re-downloading.
func repairNonUTF8Messages(sdb *sql.DB) {
	rows, err := sdb.Query(`SELECT id, subject, from_name, snippet FROM messages`)
	if err != nil {
		return
	}
	var dirtyIDs []string
	for rows.Next() {
		var id, subj, fromName, snip string
		if err := rows.Scan(&id, &subj, &fromName, &snip); err == nil {
			if !utf8.ValidString(subj) || !utf8.ValidString(fromName) || !utf8.ValidString(snip) {
				dirtyIDs = append(dirtyIDs, id)
			}
		}
	}
	_ = rows.Close()
	for _, id := range dirtyIDs {
		var subj, fromName, fromEmail, toJSON, snip, bodyText, bodyHTML string
		if err := sdb.QueryRow(`SELECT subject, from_name, from_email, to_json, snippet, body_text, body_html FROM messages WHERE id = ?`, id).
			Scan(&subj, &fromName, &fromEmail, &toJSON, &snip, &bodyText, &bodyHTML); err != nil {
			continue
		}
		fixedSubj := DecodeRFC2047(subj)
		fixedFrom := DecodeRFC2047(fromName)
		fixedSnip := EnsureUTF8(snip)
		fixedText := EnsureUTF8(bodyText)
		fixedHTML := EnsureUTF8(bodyHTML)
		_, _ = sdb.Exec(`
			UPDATE messages SET subject = ?, from_name = ?, snippet = ?, body_text = ?, body_html = ?
			WHERE id = ?`,
			fixedSubj, fixedFrom, fixedSnip, fixedText, fixedHTML, id,
		)
		fromText := strings.TrimSpace(fixedFrom + " " + fromEmail)
		_, _ = sdb.Exec(`UPDATE messages_fts SET subject = ?, from_text = ?, body_text = ? WHERE message_id = ?`,
			fixedSubj, fromText, fixedText, id)
	}
}

// repairRawMultipartDumps cleans up previously stored attachment-only multipart emails where
// an older parser dumped raw MIME boundaries + base64 payloads into body_text/snippet.
func repairRawMultipartDumps(sdb *sql.DB) {
	rows, err := sdb.Query(`
		SELECT id, has_attachments FROM messages
		WHERE body_html = ''
		  AND (
			(body_text LIKE '%This is a multi-part message in MIME format%' AND body_text LIKE '%Content-Type:%')
			OR (body_text LIKE '%Content-Transfer-Encoding: base64%' AND body_text LIKE '%Content-Disposition:%')
		  )
	`)
	if err != nil {
		return
	}
	type dirtyRow struct {
		id     string
		hasAtt int
	}
	var dirty []dirtyRow
	for rows.Next() {
		var r dirtyRow
		if err := rows.Scan(&r.id, &r.hasAtt); err == nil {
			dirty = append(dirty, r)
		}
	}
	_ = rows.Close()
	if len(dirty) == 0 {
		return
	}
	for _, r := range dirty {
		snip := ""
		if r.hasAtt == 1 {
			snip = "（包含附件）"
		}
		_, _ = sdb.Exec(`UPDATE messages SET body_text = '', snippet = ? WHERE id = ?`, snip, r.id)
		_, _ = sdb.Exec(`UPDATE messages_fts SET body_text = '' WHERE message_id = ?`, r.id)
	}
}

var reSafeSlug = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// MakeAccountDBDir builds a human-readable, filesystem-safe directory name for an account's isolated DBs.
// Example: "qq_123456_at_qq.com_a1b2c3d4"
func MakeAccountDBDir(provider, email, accountID string) string {
	emailPart := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(email)), "@", "_at_")
	emailPart = reSafeSlug.ReplaceAllString(emailPart, "_")
	emailPart = strings.Trim(emailPart, "._-")
	if len(emailPart) > 48 {
		emailPart = emailPart[:48]
	}
	provPart := reSafeSlug.ReplaceAllString(strings.ToLower(strings.TrimSpace(provider)), "_")
	if provPart == "" {
		provPart = "mail"
	}
	shortID := accountID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	return fmt.Sprintf("%s_%s_%s", provPart, emailPart, shortID)
}

func shardFileName(index int) string {
	return fmt.Sprintf("mail_%04d.db", index)
}

func (s *Store) getAccountPool(accountID string) (*accountPool, error) {
	s.mu.RLock()
	if p, ok := s.pools[accountID]; ok {
		s.mu.RUnlock()
		return p, nil
	}
	s.mu.RUnlock()

	acc, err := s.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, fmt.Errorf("account not found: %s", accountID)
	}

	dirName := acc.DBDir
	if dirName == "" {
		dirName = MakeAccountDBDir(acc.Provider, acc.Email, acc.ID)
		_, _ = s.MasterDB.Exec(`UPDATE accounts SET db_dir = ? WHERE id = ?`, dirName, acc.ID)
		acc.DBDir = dirName
	}

	baseDir := filepath.Join(s.DataDir, "accounts", dirName)
	if err := os.MkdirAll(filepath.Join(baseDir, "attachments"), 0o700); err != nil {
		return nil, fmt.Errorf("create account data dir: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pools[accountID]; ok {
		return p, nil
	}

	mdb, err := openSQLite(filepath.Join(baseDir, "meta.db"))
	if err != nil {
		return nil, fmt.Errorf("open account meta.db (%s): %w", dirName, err)
	}
	if err := migrateAccountMetaDB(mdb, acc); err != nil {
		_ = mdb.Close()
		return nil, fmt.Errorf("migrate account meta.db (%s): %w", dirName, err)
	}

	p := &accountPool{
		dirName: dirName,
		baseDir: baseDir,
		metaDB:  mdb,
		shards:  make(map[int]*sql.DB),
	}
	// Ensure shard #1 exists right away so every account always has at least mail_0001.db
	if _, _, err := s.ensureActiveShardLocked(p, 0); err != nil {
		p.closeAll()
		return nil, err
	}

	s.pools[accountID] = p
	return p, nil
}

// AccountDirPath returns the absolute directory holding an account's meta.db, mail_XXXX.db shards, and attachments.
func (s *Store) AccountDirPath(accountID string) (string, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return "", err
	}
	return p.baseDir, nil
}

// AccountAttachmentsDir returns the portable attachments directory inside an account's isolated directory.
func (s *Store) AccountAttachmentsDir(accountID string) (string, error) {
	base, err := s.AccountDirPath(accountID)
	if err != nil {
		return "", err
	}
	attDir := filepath.Join(base, "attachments")
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		return "", err
	}
	return attDir, nil
}

// AccountRemoteImagesDir returns the portable remote_images cache directory inside an account's isolated directory.
func (s *Store) AccountRemoteImagesDir(accountID string) (string, error) {
	base, err := s.AccountDirPath(accountID)
	if err != nil {
		return "", err
	}
	imgDir := filepath.Join(base, "remote_images")
	if err := os.MkdirAll(imgDir, 0o700); err != nil {
		return "", err
	}
	return imgDir, nil
}

// CloseAccountDB closes and evicts an account's meta & shard SQLite handles.
func (s *Store) CloseAccountDB(accountID string) {
	s.mu.Lock()
	p, ok := s.pools[accountID]
	if ok {
		delete(s.pools, accountID)
	}
	s.mu.Unlock()
	if ok {
		p.closeAll()
	}
}

// ListAccountShards returns all mail_XXXX.db shards for an account ordered newest-first.
func (s *Store) ListAccountShards(accountID string) ([]ShardInfo, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return listShardsFromMeta(p.metaDB, p.baseDir)
}

func listShardsFromMeta(mdb *sql.DB, baseDir string) ([]ShardInfo, error) {
	rows, err := mdb.Query(`
		SELECT shard_index, file_name, is_active, size_bytes, message_count, created_at
		FROM shards ORDER BY shard_index DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ShardInfo
	for rows.Next() {
		var sh ShardInfo
		var active int
		if err := rows.Scan(&sh.ShardIndex, &sh.FileName, &active, &sh.SizeBytes, &sh.MessageCount, &sh.CreatedAt); err != nil {
			return nil, err
		}
		sh.IsActive = active != 0
		if live := shardDiskSize(filepath.Join(baseDir, sh.FileName)); live > 0 {
			sh.SizeBytes = live
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (s *Store) openShardHandleLocked(p *accountPool, shardIndex int, fileName string) (*sql.DB, error) {
	if sdb, ok := p.shards[shardIndex]; ok {
		return sdb, nil
	}
	sdb, err := openSQLite(filepath.Join(p.baseDir, fileName))
	if err != nil {
		return nil, err
	}
	if err := migrateMailShardDB(sdb); err != nil {
		_ = sdb.Close()
		return nil, err
	}
	p.shards[shardIndex] = sdb
	return sdb, nil
}

// allShardHandles returns open *sql.DB handles for every shard of an account (newest shard first).
func (s *Store) allShardHandles(accountID string) (*accountPool, []*sql.DB, []ShardInfo, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, nil, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	infos, err := listShardsFromMeta(p.metaDB, p.baseDir)
	if err != nil {
		return nil, nil, nil, err
	}
	handles := make([]*sql.DB, 0, len(infos))
	for _, sh := range infos {
		sdb, err := s.openShardHandleLocked(p, sh.ShardIndex, sh.FileName)
		if err != nil {
			return nil, nil, nil, err
		}
		handles = append(handles, sdb)
	}
	return p, handles, infos, nil
}

// activeShardForWrite returns the active writable shard DB for accountID.
// If the active shard's on-disk size (+ estimated incoming bytes) has reached MaxShardBytes (2GB default),
// it automatically seals the current shard and creates the next shard (mail_{N+1:04d}.db).
func (s *Store) activeShardForWrite(accountID string, incomingBytes int64) (*accountPool, int, *sql.DB, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, 0, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	idx, sdb, err := s.ensureActiveShardLocked(p, incomingBytes)
	return p, idx, sdb, err
}

func (s *Store) ensureActiveShardLocked(p *accountPool, incomingBytes int64) (int, *sql.DB, error) {
	var activeIdx int
	var activeFile string
	var msgCount int
	err := p.metaDB.QueryRow(`
		SELECT shard_index, file_name, message_count
		FROM shards WHERE is_active = 1 ORDER BY shard_index DESC LIMIT 1`).
		Scan(&activeIdx, &activeFile, &msgCount)

	if err == sql.ErrNoRows {
		// Create initial shard mail_0001.db
		return s.createNextShardLocked(p, 1)
	}
	if err != nil {
		return 0, nil, err
	}

	sdb, err := s.openShardHandleLocked(p, activeIdx, activeFile)
	if err != nil {
		return 0, nil, err
	}

	dbPath := filepath.Join(p.baseDir, activeFile)
	diskSize := shardDiskSize(dbPath)

	// Only roll over if this shard already has at least 1 message (so a single huge email still lands cleanly)
	// and diskSize + incomingBytes >= MaxShardBytes.
	if msgCount > 0 && diskSize+incomingBytes >= s.MaxShardBytes {
		// Flush WAL to main DB file so the sealed shard is compact and self-contained for migration
		_, _ = sdb.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		diskSize = shardDiskSize(dbPath)
		if diskSize+incomingBytes >= s.MaxShardBytes {
			_, _ = p.metaDB.Exec(`UPDATE shards SET is_active = 0, size_bytes = ? WHERE shard_index = ?`, diskSize, activeIdx)
			return s.createNextShardLocked(p, activeIdx+1)
		}
	}

	return activeIdx, sdb, nil
}

func (s *Store) createNextShardLocked(p *accountPool, nextIdx int) (int, *sql.DB, error) {
	fileName := shardFileName(nextIdx)
	sdb, err := s.openShardHandleLocked(p, nextIdx, fileName)
	if err != nil {
		return 0, nil, err
	}
	sizeBytes := shardDiskSize(filepath.Join(p.baseDir, fileName))
	_, err = p.metaDB.Exec(`
		INSERT INTO shards (shard_index, file_name, is_active, size_bytes, message_count, created_at)
		VALUES (?, ?, 1, ?, 0, ?)`,
		nextIdx, fileName, sizeBytes, time.Now().UTC(),
	)
	if err != nil {
		return 0, nil, err
	}
	return nextIdx, sdb, nil
}

func (s *Store) recordShardStats(p *accountPool, shardIdx int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fileName := shardFileName(shardIdx)
	sizeBytes := shardDiskSize(filepath.Join(p.baseDir, fileName))
	var cnt int
	if sdb, ok := p.shards[shardIdx]; ok {
		_ = sdb.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&cnt)
	}
	_, _ = p.metaDB.Exec(`UPDATE shards SET size_bytes = ?, message_count = ? WHERE shard_index = ?`, sizeBytes, cnt, shardIdx)
}

func shardDiskSize(dbPath string) int64 {
	var total int64
	if st, err := os.Stat(dbPath); err == nil {
		total += st.Size()
	}
	if st, err := os.Stat(dbPath + "-wal"); err == nil {
		total += st.Size()
	}
	return total
}
