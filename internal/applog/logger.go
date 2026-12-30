package applog

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Entry represents a single structured application log record.
type Entry struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`    // info, warn, error
	Category  string `json:"category"` // auth, oauth, sync, imap, smtp, system
	Message   string `json:"message"`
	Detail    string `json:"detail,omitempty"`
}

// Logger stores recent structured logs in memory (ring buffer) and mirrors them
// to stdout (for `docker logs`) and an optional file inside DATA_DIR.
type Logger struct {
	mu       sync.RWMutex
	entries  []Entry
	maxItems int
	nextID   int64
	filePath string
}

var defaultLogger = New(500, "")

// Init configures the global logger with a persistent log file path inside dataDir.
func Init(dataDir string) {
	defaultLogger.mu.Lock()
	defer defaultLogger.mu.Unlock()
	if dataDir != "" {
		defaultLogger.filePath = filepath.Join(dataDir, "webmail.log")
	}
}

// New creates a new ring-buffered Logger.
func New(maxItems int, filePath string) *Logger {
	if maxItems <= 0 {
		maxItems = 500
	}
	return &Logger{
		entries:  make([]Entry, 0, maxItems),
		maxItems: maxItems,
		filePath: filePath,
	}
}

func (l *Logger) Add(level, category, message, detail string) {
	now := time.Now().Format("2006-01-02 15:04:05")
	l.mu.Lock()
	l.nextID++
	e := Entry{
		ID:        l.nextID,
		Timestamp: now,
		Level:     strings.ToLower(level),
		Category:  strings.ToLower(category),
		Message:   message,
		Detail:    detail,
	}
	if len(l.entries) >= l.maxItems {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = e
	} else {
		l.entries = append(l.entries, e)
	}
	fp := l.filePath
	l.mu.Unlock()

	line := fmt.Sprintf("[%s] [%s] %s", strings.ToUpper(e.Level), e.Category, e.Message)
	if e.Detail != "" {
		line += " | " + e.Detail
	}
	log.Println(line)

	if fp != "" {
		if f, err := os.OpenFile(fp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintf(f, "%s %s\n", now, line)
			_ = f.Close()
		}
	}
}

// List returns recent log entries newest-first, optionally filtered by level and category.
func (l *Logger) List(level, category string, limit int) []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()

	level = strings.ToLower(strings.TrimSpace(level))
	category = strings.ToLower(strings.TrimSpace(category))
	if limit <= 0 || limit > l.maxItems {
		limit = 200
	}

	out := make([]Entry, 0, min(limit, len(l.entries)))
	for i := len(l.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := l.entries[i]
		if level != "" && level != "all" && e.Level != level {
			continue
		}
		if category != "" && category != "all" && e.Category != category {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Clear removes all buffered log entries.
func (l *Logger) Clear() {
	l.mu.Lock()
	l.entries = l.entries[:0]
	fp := l.filePath
	l.mu.Unlock()
	if fp != "" {
		_ = os.WriteFile(fp, nil, 0o600)
	}
}

// Package-level helpers

func Info(category, message string, detail ...string) {
	defaultLogger.Add("info", category, message, joinDetail(detail))
}

func Warn(category, message string, detail ...string) {
	defaultLogger.Add("warn", category, message, joinDetail(detail))
}

func Error(category, message string, detail ...string) {
	defaultLogger.Add("error", category, message, joinDetail(detail))
}

func List(level, category string, limit int) []Entry {
	return defaultLogger.List(level, category, limit)
}

func Clear() {
	defaultLogger.Clear()
}

func joinDetail(parts []string) string {
	return strings.TrimSpace(strings.Join(parts, " "))
}
