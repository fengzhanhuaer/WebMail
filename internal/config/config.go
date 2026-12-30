package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port                string
	DataDir             string
	PublicURL           string
	MasterKey           string
	AuthUsername        string
	AuthPassword        string
	MaxMailDBMB         int64
	SyncIntervalSeconds int

	GoogleClientID     string
	GoogleClientSecret string

	MicrosoftClientID     string
	MicrosoftClientSecret string
	MicrosoftTenantID     string
}

// Load reads environment variables with sensible defaults and persists an
// auto-generated master encryption key inside DataDir if MASTER_KEY is unset.
func Load() (*Config, error) {
	port := envOr("PORT", "8080")
	dataDir := envOr("DATA_DIR", "./data")
	publicURL := strings.TrimRight(envOr("PUBLIC_URL", fmt.Sprintf("http://localhost:%s", port)), "/")
	syncInterval := 180
	if raw := os.Getenv("SYNC_INTERVAL_SECONDS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 30 {
			syncInterval = v
		}
	}
	var maxMailDBMB int64 = 2048 // 2GB per shard by default
	if raw := os.Getenv("MAX_MAIL_DB_MB"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 16 {
			maxMailDBMB = v
		}
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "accounts"), 0o700); err != nil {
		return nil, fmt.Errorf("create accounts dir: %w", err)
	}

	masterKey := strings.TrimSpace(os.Getenv("MASTER_KEY"))
	if masterKey == "" {
		keyPath := filepath.Join(dataDir, ".master_key")
		b, err := os.ReadFile(keyPath)
		if err == nil && len(strings.TrimSpace(string(b))) >= 32 {
			masterKey = strings.TrimSpace(string(b))
		} else {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				return nil, fmt.Errorf("generate master key: %w", err)
			}
			masterKey = hex.EncodeToString(buf)
			if err := os.WriteFile(keyPath, []byte(masterKey+"\n"), 0o600); err != nil {
				return nil, fmt.Errorf("persist master key: %w", err)
			}
		}
	}

	return &Config{
		Port:                  port,
		DataDir:               dataDir,
		PublicURL:             publicURL,
		MasterKey:             masterKey,
		AuthUsername:          envOr("AUTH_USERNAME", "admin"),
		AuthPassword:          envOr("AUTH_PASSWORD", "admin123"),
		MaxMailDBMB:           maxMailDBMB,
		SyncIntervalSeconds:   syncInterval,
		GoogleClientID:        strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		GoogleClientSecret:    strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")),
		MicrosoftClientID:     strings.TrimSpace(os.Getenv("MICROSOFT_CLIENT_ID")),
		MicrosoftClientSecret: strings.TrimSpace(os.Getenv("MICROSOFT_CLIENT_SECRET")),
		MicrosoftTenantID:     envOr("MICROSOFT_TENANT_ID", "common"),
	}, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
