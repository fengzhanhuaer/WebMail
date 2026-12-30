package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"webmail/internal/applog"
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

	mu       sync.Mutex
	inFlight map[string]bool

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

// SyncAllAsync triggers non-blocking sync for every enabled account.
func (sy *Syncer) SyncAllAsync() {
	accounts, err := sy.Client.Store.ListAccounts()
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if acc.SyncEnabled {
			sy.TriggerAccountSync(acc.ID)
		}
	}
}

// TriggerAccountSync starts a background sync for an account if not already syncing.
func (sy *Syncer) TriggerAccountSync(accountID string) bool {
	sy.mu.Lock()
	if sy.inFlight[accountID] {
		sy.mu.Unlock()
		return false
	}
	sy.inFlight[accountID] = true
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

		sy.Broadcast(Event{Type: "sync_start", AccountID: acc.ID})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		applog.Info("sync", fmt.Sprintf("开始同步邮箱 %s (%s)", acc.Email, acc.Provider))
		n, err := sy.Client.SyncAccount(ctx, acc, func(batchCount int) {
			sy.Broadcast(Event{Type: "sync_progress", AccountID: acc.ID, NewCount: batchCount})
		})
		if err != nil {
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
