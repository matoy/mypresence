package o365

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/matoy/mypresence/internal/i18n"
)

// Debouncer coordinates debounced background synchronization calls.
type Debouncer struct {
	client   *Client
	interval time.Duration
	mu       sync.Mutex
	timers   map[string]*time.Timer
}

// NewDebouncer creates a Debouncer with the given delay (default 3 seconds if 0).
func NewDebouncer(client *Client, interval time.Duration) *Debouncer {
	if interval <= 0 {
		interval = 3 * time.Second
	}
	return &Debouncer{
		client:   client,
		interval: interval,
		timers:   make(map[string]*time.Timer),
	}
}

// Trigger schedules a debounced sync for the given user, year, and month.
// If another call arrives before the timer fires, the timer is reset.
func (d *Debouncer) Trigger(userID int64, year, month int) {
	if d == nil || d.client == nil {
		return
	}

	key := fmt.Sprintf("%d:%d:%d", userID, year, month)
	d.mu.Lock()
	defer d.mu.Unlock()

	if t, exists := d.timers[key]; exists {
		t.Stop()
	}

	d.timers[key] = time.AfterFunc(d.interval, func() {
		d.mu.Lock()
		delete(d.timers, key)
		d.mu.Unlock()

		rep, err := d.client.SyncMonth(userID, year, month)
		if err != nil {
			if errors.Is(err, ErrReauthRequired) {
				slog.Warn("o365.debouncer: re-authentication required", "user_id", userID, "year", year, "month", month, "err", err)
				d.notifyReauthRequired(userID)
				return
			}
			slog.Warn("o365.debouncer: background sync failed", "user_id", userID, "year", year, "month", month, "err", err)
			return
		}
		slog.Debug("o365.debouncer: background sync finished", "user_id", userID, "year", year, "month", month, "created", rep.Created, "updated", rep.Updated, "deleted", rep.Deleted)
	})
}

func (d *Debouncer) notifyReauthRequired(userID int64) {
	if d.client == nil || d.client.db == nil {
		return
	}
	exists, err := d.client.db.HasUnacknowledgedNotificationOfType(userID, NotifTypeO365Reauth)
	if err != nil || exists {
		return
	}
	lang := "fr"
	if u, err := d.client.db.GetUserByID(userID); err == nil && u != nil && u.Language != "" {
		lang = u.Language
	}
	tr := i18n.T(lang)
	title := tr["o365.reauth_notif_title"]
	if title == "" {
		title = "Outlook sync paused — re-authentication required"
	}
	body := tr["o365.reauth_notif_body"]
	if body == "" {
		body = "Your Microsoft 365 OAuth session was revoked or expired. Click to reconnect Outlook and resume auto-sync."
	}
	if _, err := d.client.db.CreateNotification(userID, 0, NotifTypeO365Reauth, title, body, "/auth/o365/connect?return_to=/"); err != nil {
		slog.Warn("o365.debouncer: failed to create reauth notification", "user_id", userID, "err", err)
	}
}
