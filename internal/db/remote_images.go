package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WhitelistKind distinguishes remote image host domains from sender domains.
const (
	WhitelistKindDomain = "domain" // Matches remote image URL host (exact or subdomain)
	WhitelistKindSender = "sender" // Matches email From address domain (exact or subdomain)
)

// RemoteImageRule represents a whitelisted domain rule for automatic remote image downloading.
type RemoteImageRule struct {
	Domain    string    `json:"domain"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
}

// RemoteImageCacheEntry records a locally downloaded remote image file belonging to an account.
type RemoteImageCacheEntry struct {
	AccountID   string    `json:"accountId"`
	URLHash     string    `json:"urlHash"`
	URL         string    `json:"url"`
	Domain      string    `json:"domain"`
	ContentType string    `json:"contentType"`
	SizeBytes   int64     `json:"sizeBytes"`
	StoragePath string    `json:"storagePath"`
	FetchedAt   time.Time `json:"fetchedAt"`
}

// RemoteImageCacheStats summarizes disk usage of locally cached remote images.
type RemoteImageCacheStats struct {
	Count      int   `json:"count"`
	TotalBytes int64 `json:"totalBytes"`
}

// AccountStorageStats breaks down local disk usage inside accounts/<db_dir>/.
type AccountStorageStats struct {
	DBDir             string      `json:"dbDir"`
	MetaDBBytes       int64       `json:"metaDbBytes"`
	MailDBBytes       int64       `json:"mailDbBytes"`
	MaxShardBytes     int64       `json:"maxShardBytes"`
	AttachmentsCount  int         `json:"attachmentsCount"`
	AttachmentsBytes  int64       `json:"attachmentsBytes"`
	RemoteImagesCount int         `json:"remoteImagesCount"`
	RemoteImagesBytes int64       `json:"remoteImagesBytes"`
	TotalBytes        int64       `json:"totalBytes"`
	Shards            []ShardInfo `json:"shards"`
}

// AccountSummaryStats summarizes folder & message sync counts for an account.
type AccountSummaryStats struct {
	FolderCount    int  `json:"folderCount"`
	TotalMessages  int  `json:"totalMessages"`
	UnreadMessages int  `json:"unreadMessages"`
	HistorySynced  bool `json:"historySynced"`
}

// NormalizeWhitelistDomain cleans user-supplied domains, URLs, or email addresses into
// a canonical lowercase domain name (e.g. "https://CDN.Example.com/img" -> "cdn.example.com").
func NormalizeWhitelistDomain(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	} else if idx := strings.Index(s, "@"); idx >= 0 {
		s = s[idx+1:]
	}
	if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.Index(s, ":"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.Trim(s, ". ")
	if s == "" || strings.ContainsAny(s, " \t\r\n/\\") {
		return ""
	}
	return s
}

// NormalizeWhitelistKind ensures kind is either "domain" or "sender".
func NormalizeWhitelistKind(kind string) string {
	if strings.EqualFold(strings.TrimSpace(kind), WhitelistKindSender) {
		return WhitelistKindSender
	}
	return WhitelistKindDomain
}

// DomainMatchesRule returns true if host equals ruleDomain or is a subdomain of ruleDomain.
func DomainMatchesRule(host, ruleDomain string) bool {
	h := NormalizeWhitelistDomain(host)
	r := NormalizeWhitelistDomain(ruleDomain)
	if h == "" || r == "" {
		return false
	}
	return h == r || strings.HasSuffix(h, "."+r)
}

// ListRemoteImageWhitelist returns all whitelisted remote image / sender domains newest-first.
func (s *Store) ListRemoteImageWhitelist() ([]RemoteImageRule, error) {
	rows, err := s.MasterDB.Query(`
		SELECT domain, kind, created_at
		FROM remote_image_whitelist
		ORDER BY created_at DESC, domain ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RemoteImageRule, 0)
	for rows.Next() {
		var r RemoteImageRule
		if err := rows.Scan(&r.Domain, &r.Kind, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddRemoteImageWhitelist adds one or more normalized domains to the whitelist.
func (s *Store) AddRemoteImageWhitelist(domains []string, kind string) error {
	k := NormalizeWhitelistKind(kind)
	now := time.Now().UTC()
	for _, raw := range domains {
		d := NormalizeWhitelistDomain(raw)
		if d == "" {
			continue
		}
		if _, err := s.MasterDB.Exec(
			`INSERT INTO remote_image_whitelist (domain, kind, created_at)
			 VALUES (?, ?, ?)
			 ON CONFLICT(domain, kind) DO NOTHING`,
			d, k, now,
		); err != nil {
			return err
		}
	}
	return nil
}

// RemoveRemoteImageWhitelist removes a domain rule from the whitelist.
func (s *Store) RemoveRemoteImageWhitelist(domain, kind string) error {
	d := NormalizeWhitelistDomain(domain)
	if d == "" {
		return nil
	}
	k := NormalizeWhitelistKind(kind)
	_, err := s.MasterDB.Exec(
		`DELETE FROM remote_image_whitelist WHERE domain = ? AND kind = ?`,
		d, k,
	)
	return err
}

// IsRemoteImageAllowed checks whether a remote image host or email sender domain matches
// any rule in the whitelist.
func (s *Store) IsRemoteImageAllowed(imageHost, senderEmail string) (bool, error) {
	rules, err := s.ListRemoteImageWhitelist()
	if err != nil {
		return false, err
	}
	return MatchRemoteImageRules(rules, imageHost, senderEmail), nil
}

// MatchRemoteImageRules evaluates a preloaded rule slice against an image host and optional sender email.
func MatchRemoteImageRules(rules []RemoteImageRule, imageHost, senderEmail string) bool {
	if len(rules) == 0 {
		return false
	}
	senderDomain := NormalizeWhitelistDomain(senderEmail)
	for _, r := range rules {
		switch r.Kind {
		case WhitelistKindSender:
			if senderDomain != "" && DomainMatchesRule(senderDomain, r.Domain) {
				return true
			}
		default:
			if imageHost != "" && DomainMatchesRule(imageHost, r.Domain) {
				return true
			}
		}
	}
	return false
}

// GetAccountRemoteImageCache looks up a cached remote image entry inside an account's meta.db.
func (s *Store) GetAccountRemoteImageCache(accountID, urlHash string) (*RemoteImageCacheEntry, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, err
	}
	var e RemoteImageCacheEntry
	err = p.metaDB.QueryRow(`
		SELECT url_hash, url, domain, content_type, size_bytes, storage_path, fetched_at
		FROM remote_image_cache WHERE url_hash = ?`, urlHash).
		Scan(&e.URLHash, &e.URL, &e.Domain, &e.ContentType, &e.SizeBytes, &e.StoragePath, &e.FetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.AccountID = accountID
	return &e, nil
}

// UpsertAccountRemoteImageCache stores or updates a cached remote image record in an account's meta.db.
func (s *Store) UpsertAccountRemoteImageCache(accountID string, e *RemoteImageCacheEntry) error {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return err
	}
	if e.FetchedAt.IsZero() {
		e.FetchedAt = time.Now().UTC()
	}
	_, err = p.metaDB.Exec(`
		INSERT INTO remote_image_cache (url_hash, url, domain, content_type, size_bytes, storage_path, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url_hash) DO UPDATE SET
			content_type = excluded.content_type,
			size_bytes = excluded.size_bytes,
			storage_path = excluded.storage_path,
			fetched_at = excluded.fetched_at`,
		e.URLHash, e.URL, e.Domain, e.ContentType, e.SizeBytes, e.StoragePath, e.FetchedAt,
	)
	return err
}

// ResolveAccountRemoteImagePath resolves a portable relative storage_path to an absolute path
// strictly inside <DataDir>/accounts/<db_dir>/remote_images/.
func (s *Store) ResolveAccountRemoteImagePath(accountID, storagePath string) (string, error) {
	if storagePath == "" {
		return "", errors.New("empty storage path")
	}
	root, err := s.AccountRemoteImagesDir(accountID)
	if err != nil {
		return "", err
	}
	cleanRoot := filepath.Clean(root)
	rel := filepath.FromSlash(strings.TrimPrefix(storagePath, "remote_images/"))
	full := filepath.Clean(filepath.Join(cleanRoot, rel))
	if !strings.HasPrefix(full, cleanRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("invalid remote image path: %s", storagePath)
	}
	return full, nil
}

// GetAccountRemoteImageCacheStats returns cached remote image count and bytes for a single account.
func (s *Store) GetAccountRemoteImageCacheStats(accountID string) (RemoteImageCacheStats, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return RemoteImageCacheStats{}, err
	}
	var st RemoteImageCacheStats
	err = p.metaDB.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0)
		FROM remote_image_cache`).Scan(&st.Count, &st.TotalBytes)
	return st, err
}

// ClearAccountRemoteImageCache clears cached remote images on disk and in meta.db for a single account.
func (s *Store) ClearAccountRemoteImageCache(accountID string) (RemoteImageCacheStats, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return RemoteImageCacheStats{}, err
	}
	prev, _ := s.GetAccountRemoteImageCacheStats(accountID)
	if _, err := p.metaDB.Exec(`DELETE FROM remote_image_cache`); err != nil {
		return prev, err
	}
	_ = os.RemoveAll(filepath.Join(p.baseDir, "remote_images"))
	return prev, nil
}

// GetRemoteImageCacheStats aggregates cached remote image count and size across all accounts.
func (s *Store) GetRemoteImageCacheStats() (RemoteImageCacheStats, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return RemoteImageCacheStats{}, err
	}
	var total RemoteImageCacheStats
	for _, acc := range accounts {
		st, err := s.GetAccountRemoteImageCacheStats(acc.ID)
		if err != nil {
			continue
		}
		total.Count += st.Count
		total.TotalBytes += st.TotalBytes
	}
	return total, nil
}

// ClearAllRemoteImageCaches clears remote image caches across every account.
func (s *Store) ClearAllRemoteImageCaches() (RemoteImageCacheStats, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return RemoteImageCacheStats{}, err
	}
	var cleared RemoteImageCacheStats
	for _, acc := range accounts {
		st, err := s.ClearAccountRemoteImageCache(acc.ID)
		if err != nil {
			continue
		}
		cleared.Count += st.Count
		cleared.TotalBytes += st.TotalBytes
	}
	// Clean up any legacy root-level remote_images folder if present
	_ = os.RemoveAll(filepath.Join(s.DataDir, "remote_images"))
	return cleared, nil
}

// GetAccountStorageAndSummary computes live disk usage (meta.db, mail shards, attachments, remote_images)
// and sync summary metrics for a single account.
func (s *Store) GetAccountStorageAndSummary(accountID string) (*AccountStorageStats, *AccountSummaryStats, error) {
	p, err := s.getAccountPool(accountID)
	if err != nil {
		return nil, nil, err
	}

	shards, err := s.ListAccountShards(accountID)
	if err != nil {
		return nil, nil, err
	}
	if shards == nil {
		shards = []ShardInfo{}
	}

	var mailDBBytes int64
	for _, sh := range shards {
		mailDBBytes += sh.SizeBytes
	}

	metaDBBytes := shardDiskSize(filepath.Join(p.baseDir, "meta.db"))
	attCount, attBytes := scanDirUsage(filepath.Join(p.baseDir, "attachments"))
	imgStats, _ := s.GetAccountRemoteImageCacheStats(accountID)
	// Also check actual disk usage of remote_images directory if non-empty
	diskImgCount, diskImgBytes := scanDirUsage(filepath.Join(p.baseDir, "remote_images"))
	if diskImgBytes > imgStats.TotalBytes {
		imgStats.TotalBytes = diskImgBytes
	}
	if diskImgCount > imgStats.Count {
		imgStats.Count = diskImgCount
	}

	storage := &AccountStorageStats{
		DBDir:             p.dirName,
		MetaDBBytes:       metaDBBytes,
		MailDBBytes:       mailDBBytes,
		MaxShardBytes:     s.MaxShardBytes,
		AttachmentsCount:  attCount,
		AttachmentsBytes:  attBytes,
		RemoteImagesCount: imgStats.Count,
		RemoteImagesBytes: imgStats.TotalBytes,
		TotalBytes:        metaDBBytes + mailDBBytes + attBytes + imgStats.TotalBytes,
		Shards:            shards,
	}

	folders, err := s.ListFolders(accountID)
	if err != nil {
		return storage, nil, err
	}
	summary := &AccountSummaryStats{
		HistorySynced: len(folders) > 0,
	}
	for _, f := range folders {
		if f.Role == "all" {
			continue
		}
		summary.FolderCount++
		summary.TotalMessages += f.TotalCount
		summary.UnreadMessages += f.UnreadCount
		if !f.HistorySynced {
			summary.HistorySynced = false
		}
	}

	return storage, summary, nil
}

// AccountStatsOverview holds per-account message & disk usage metrics for the system overview.
type AccountStatsOverview struct {
	ID                string     `json:"id"`
	DisplayName       string     `json:"displayName"`
	Email             string     `json:"email"`
	Provider          string     `json:"provider"`
	Color             string     `json:"color"`
	SyncEnabled       bool       `json:"syncEnabled"`
	Syncing           bool       `json:"syncing"`
	LastSyncAt        *time.Time `json:"lastSyncAt,omitempty"`
	LastError         string     `json:"lastError"`
	FolderCount       int        `json:"folderCount"`
	TotalMessages     int        `json:"totalMessages"`
	UnreadMessages    int        `json:"unreadMessages"`
	HistorySynced     bool       `json:"historySynced"`
	ShardsCount       int        `json:"shardsCount"`
	MetaDBBytes       int64      `json:"metaDbBytes"`
	MailDBBytes       int64      `json:"mailDbBytes"`
	AttachmentsCount  int        `json:"attachmentsCount"`
	AttachmentsBytes  int64      `json:"attachmentsBytes"`
	RemoteImagesCount int        `json:"remoteImagesCount"`
	RemoteImagesBytes int64      `json:"remoteImagesBytes"`
	TotalBytes        int64      `json:"totalBytes"`
}

// SystemStats aggregates global counts and storage usage across all accounts and master DB.
type SystemStats struct {
	AccountCount        int                    `json:"accountCount"`
	SyncingCount        int                    `json:"syncingCount"`
	TotalFolders        int                    `json:"totalFolders"`
	TotalMessages       int                    `json:"totalMessages"`
	UnreadMessages      int                    `json:"unreadMessages"`
	TotalDrafts         int                    `json:"totalDrafts"`
	ContactsCount       int                    `json:"contactsCount"`
	WhitelistRulesCount int                    `json:"whitelistRulesCount"`
	TotalShards         int                    `json:"totalShards"`
	MasterDBBytes       int64                  `json:"masterDbBytes"`
	MetaDBBytes         int64                  `json:"metaDbBytes"`
	MailDBBytes         int64                  `json:"mailDbBytes"`
	AttachmentsCount    int                    `json:"attachmentsCount"`
	AttachmentsBytes    int64                  `json:"attachmentsBytes"`
	RemoteImagesCount   int                    `json:"remoteImagesCount"`
	RemoteImagesBytes   int64                  `json:"remoteImagesBytes"`
	TotalBytes          int64                  `json:"totalBytes"`
	DataDir             string                 `json:"dataDir"`
	Accounts            []AccountStatsOverview `json:"accounts"`
}

// GetSystemStats aggregates global message, contact, draft, and disk storage statistics across the entire WebMail instance.
func (s *Store) GetSystemStats() (*SystemStats, error) {
	accounts, err := s.ListAccounts()
	if err != nil {
		return nil, err
	}

	masterBytes := shardDiskSize(filepath.Join(s.DataDir, "master.db"))
	var contactsCount, whitelistCount int
	_ = s.MasterDB.QueryRow(`SELECT COUNT(*) FROM contacts`).Scan(&contactsCount)
	_ = s.MasterDB.QueryRow(`SELECT COUNT(*) FROM remote_image_whitelist`).Scan(&whitelistCount)

	out := &SystemStats{
		AccountCount:        len(accounts),
		ContactsCount:       contactsCount,
		WhitelistRulesCount: whitelistCount,
		MasterDBBytes:       masterBytes,
		TotalBytes:          masterBytes,
		DataDir:             s.DataDir,
		Accounts:            make([]AccountStatsOverview, 0, len(accounts)),
	}

	for _, acc := range accounts {
		storage, summary, err := s.GetAccountStorageAndSummary(acc.ID)
		if err != nil || storage == nil || summary == nil {
			continue
		}
		var draftsCount int
		if p, pErr := s.getAccountPool(acc.ID); pErr == nil && p != nil {
			_ = p.metaDB.QueryRow(`SELECT COUNT(*) FROM drafts`).Scan(&draftsCount)
		}

		item := AccountStatsOverview{
			ID:                acc.ID,
			DisplayName:       acc.DisplayName,
			Email:             acc.Email,
			Provider:          acc.Provider,
			Color:             acc.Color,
			SyncEnabled:       acc.SyncEnabled,
			LastSyncAt:        acc.LastSyncAt,
			LastError:         acc.LastError,
			FolderCount:       summary.FolderCount,
			TotalMessages:     summary.TotalMessages,
			UnreadMessages:    summary.UnreadMessages,
			HistorySynced:     summary.HistorySynced,
			ShardsCount:       len(storage.Shards),
			MetaDBBytes:       storage.MetaDBBytes,
			MailDBBytes:       storage.MailDBBytes,
			AttachmentsCount:  storage.AttachmentsCount,
			AttachmentsBytes:  storage.AttachmentsBytes,
			RemoteImagesCount: storage.RemoteImagesCount,
			RemoteImagesBytes: storage.RemoteImagesBytes,
			TotalBytes:        storage.TotalBytes,
		}
		out.Accounts = append(out.Accounts, item)
		out.TotalFolders += item.FolderCount
		out.TotalMessages += item.TotalMessages
		out.UnreadMessages += item.UnreadMessages
		out.TotalDrafts += draftsCount
		out.TotalShards += item.ShardsCount
		out.MetaDBBytes += item.MetaDBBytes
		out.MailDBBytes += item.MailDBBytes
		out.AttachmentsCount += item.AttachmentsCount
		out.AttachmentsBytes += item.AttachmentsBytes
		out.RemoteImagesCount += item.RemoteImagesCount
		out.RemoteImagesBytes += item.RemoteImagesBytes
		out.TotalBytes += item.TotalBytes
	}

	return out, nil
}

func scanDirUsage(dir string) (count int, totalBytes int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		if info, err := d.Info(); err == nil {
			count++
			totalBytes += info.Size()
		}
		return nil
	})
	return count, totalBytes
}
