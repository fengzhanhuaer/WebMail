package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"webmail/internal/applog"
)

const (
	rateLimitRetryDelay        = 15 * time.Minute
	outlookWarmupRetryDelay    = 45 * time.Second
	outlookWarmupWindow        = 10 * time.Minute
)

// Event is pushed to connected web clients over SSE (/api/events).
type Event struct {
	Type      string `json:"type"` // sync_start, sync_complete, sync_error, accounts_changed
	AccountID string `json:"accountId,omitempty"`
	NewCount  int    `json:"newCount,omitempty"`
	Message   string `json:"message,omitempty"`
	Timestamp string `json:"timestamp"`
}

// Syncer runs periodic background sync and broadcasts SSE events.
type Syncer struct {
	Client          *ClientService
	DefaultInterval time.Duration

	mu             sync.Mutex
	inFlight       map[string]bool
	cooldownUntil  map[string]time.Time
	warmupPending  map[string]bool
	outlookSem     chan struct{} // Serialize Outlook syncs (1 at a time) to prevent Microsoft IMAP proxy bursts

	subMu       sync.RWMutex
	subscribers map[chan Event]struct{}

	stopCh chan struct{}
}

func NewSyncer(client *ClientService, defaultInterval time.Duration) *Syncer {
	if defaultInterval < 30*time.Second {
		defaultInterval = 3 * time.Minute
	}
	return &Syncer{
		Client:          client,
		DefaultInterval: defaultInterval,
		inFlight:        make(map[string]bool),
		cooldownUntil:   make(map[string]time.Time),
		warmupPending:   make(map[string]bool),
		outlookSem:      make(chan struct{}, 1),
		subscribers:     make(map[chan Event]struct{}),
		stopCh:          make(chan struct{}),
	}
}

func (sy *Syncer) Subscribe() chan Event {
	ch := make(chan Event, 32)
	sy.subMu.Lock()
	sy.subscribers[ch] = struct{}{}
	sy.subMu.Unlock()
	return ch
}

func (sy *Syncer) Unsubscribe(ch chan Event) {
	sy.subMu.Lock()
	delete(sy.subscribers, ch)
	sy.subMu.Unlock()
	close(ch)
}

func (sy *Syncer) Broadcast(ev Event) {
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	sy.subMu.RLock()
	defer sy.subMu.RUnlock()
	for ch := range sy.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

// MarshalEvent encodes an Event to JSON bytes.
func (ev Event) JSON() []byte {
	b, _ := json.Marshal(ev)
	return b
}

// Start launches the background periodic sync loop.
func (sy *Syncer) Start() {
	go func() {
		// Brief startup delay before first background pass
		select {
		case <-time.After(5 * time.Second):
			sy.SyncAllAsync()
		case <-sy.stopCh:
			return
		}

		for {
			interval := sy.currentInterval()
			select {
			case <-time.After(interval):
				sy.SyncAllAsync()
			case <-sy.stopCh:
				return
			}
		}
	}()
}

func (sy *Syncer) Stop() {
	close(sy.stopCh)
}

func (sy *Syncer) currentInterval() time.Duration {
	if raw, err := sy.Client.Store.GetSetting("sync_interval_seconds"); err == nil && raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec >= 30 {
			return time.Duration(sec) * time.Second
		}
	}
	return sy.DefaultInterval
}

// SyncAllAsync triggers non-blocking sync for every enabled account (skipping accounts
// currently in automatic rate-limit cooldown). Multiple accounts on the same provider
// (e.g. two Outlook mailboxes) are staggered slightly to avoid provider proxy bursts.
func (sy *Syncer) SyncAllAsync() {
	accounts, err := sy.Client.Store.ListAccounts()
	if err != nil {
		return
	}
	now := time.Now()
	providerIdx := make(map[string]int)
	for _, acc := range accounts {
		if !acc.SyncEnabled {
			continue
		}
		sy.mu.Lock()
		until := sy.cooldownUntil[acc.ID]
		sy.mu.Unlock()
		if now.Before(until) {
			continue
		}
		idx := providerIdx[acc.Provider]
		providerIdx[acc.Provider] = idx + 1
		if idx == 0 {
			sy.TriggerAccountSync(acc.ID)
			continue
		}
		accountID := acc.ID
		delay := time.Duration(idx) * 1500 * time.Millisecond
		go func() {
			select {
			case <-time.After(delay):
				sy.TriggerAccountSync(accountID)
			case <-sy.stopCh:
			}
		}()
	}
}

func (sy *Syncer) scheduleRateLimitRetry(accountID, email string, delay time.Duration) {
	retryAt := time.Now().Add(delay)
	sy.mu.Lock()
	sy.cooldownUntil[accountID] = retryAt
	sy.mu.Unlock()

	applog.Info("sync",
		fmt.Sprintf("已为 %s 安排限流后自动重试", email),
		fmt.Sprintf("retry_in=%s retry_at=%s", delay, retryAt.Format("15:04:05")))

	go func() {
		select {
		case <-time.After(delay):
			sy.mu.Lock()
			if cur, ok := sy.cooldownUntil[accountID]; ok && !time.Now().Before(cur) {
				delete(sy.cooldownUntil, accountID)
			}
			sy.mu.Unlock()
			sy.TriggerAccountSync(accountID)
		case <-sy.stopCh:
			return
		}
	}()
}

func (sy *Syncer) scheduleOutlookWarmupRetry(accountID, email string, delay time.Duration) {
	sy.mu.Lock()
	if sy.warmupPending[accountID] {
		sy.mu.Unlock()
		return
	}
	sy.warmupPending[accountID] = true
	sy.mu.Unlock()

	applog.Info("sync",
		fmt.Sprintf("微软新授权权限正在云端生效 (%s)，%s 后自动重试同步", email, delay),
		"Microsoft Exchange IMAP4 首次 OAuth 授权生效通常需 1～3 分钟")

	go func() {
		defer func() {
			sy.mu.Lock()
			delete(sy.warmupPending, accountID)
			sy.mu.Unlock()
		}()
		select {
		case <-time.After(delay):
			sy.TriggerAccountSync(accountID)
		case <-sy.stopCh:
			return
		}
	}()
}

// TriggerAccountSync starts a background sync for an account if not already syncing.
func (sy *Syncer) TriggerAccountSync(accountID string) bool {
	sy.mu.Lock()
	if sy.inFlight[accountID] {
		sy.mu.Unlock()
		return false
	}
	sy.inFlight[accountID] = true
	delete(sy.cooldownUntil, accountID)
	sy.mu.Unlock()

	go func() {
		defer func() {
			sy.mu.Lock()
			delete(sy.inFlight, accountID)
			sy.mu.Unlock()
		}()

		acc, err := sy.Client.Store.GetAccount(accountID)
		if err != nil || acc == nil {
			return
		}

		// Serialize Outlook accounts strictly 1-at-a-time so multiple Outlook mailboxes on the same
		// server IP never open concurrent sessions to outlook.office365.com:993 simultaneously.
		if acc.Provider == "outlook" && sy.outlookSem != nil {
			select {
			case sy.outlookSem <- struct{}{}:
				defer func() { <-sy.outlookSem }()
			case <-sy.stopCh:
				return
			}
		}

		sy.Broadcast(Event{Type: "sync_start", AccountID: acc.ID})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		applog.Info("sync", fmt.Sprintf("开始同步邮箱 %s (%s)", acc.Email, acc.Provider))
		n, err := sy.Client.SyncAccount(ctx, acc, func(batchCount int) {
			sy.Broadcast(Event{Type: "sync_progress", AccountID: acc.ID, NewCount: batchCount})
		})
		if err != nil {
			if errors.Is(err, ErrRateLimited) || IsRateLimitError(err) {
				sy.scheduleRateLimitRetry(acc.ID, acc.Email, rateLimitRetryDelay)
				sy.Broadcast(Event{Type: "sync_complete", AccountID: acc.ID, NewCount: n})
				return
			}
			// Brand-new Outlook OAuth consents often take 1-4 minutes to propagate to Exchange IMAP4.
			// Schedule an automatic 45s retry instead of making the user wait or think setup broke.
			if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && acc.LastSyncAt == nil &&
				isTransientOutlookIMAPAuthErr(err) && time.Since(acc.CreatedAt) < outlookWarmupWindow {
				hint := "微软新授权权限正在云端生效（通常需 1～3 分钟），系统将在 45 秒后自动重试同步"
				_ = sy.Client.Store.UpdateAccountSyncStatus(acc.ID, nil, hint)
				sy.scheduleOutlookWarmupRetry(acc.ID, acc.Email, outlookWarmupRetryDelay)
				sy.Broadcast(Event{Type: "sync_error", AccountID: acc.ID, Message: hint})
				return
			}
			applog.Error("sync", fmt.Sprintf("同步邮箱 %s 失败", acc.Email), err.Error())
			sy.Broadcast(Event{Type: "sync_error", AccountID: acc.ID, Message: err.Error()})
			return
		}
		if n > 0 {
			applog.Info("sync", fmt.Sprintf("同步邮箱 %s 完成，拉取 %d 封新邮件", acc.Email, n))
		} else {
			applog.Info("sync", fmt.Sprintf("同步邮箱 %s 完成，无新增邮件", acc.Email))
		}
		sy.Broadcast(Event{Type: "sync_complete", AccountID: acc.ID, NewCount: n})
	}()

	return true
}

// IsSyncing returns whether an account is currently being synced.
func (sy *Syncer) IsSyncing(accountID string) bool {
	sy.mu.Lock()
	defer sy.mu.Unlock()
	return sy.inFlight[accountID]
}
