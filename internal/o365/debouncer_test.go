package o365

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/matoy/mypresence/internal/testhelper"
)

func TestDebouncer(t *testing.T) {
	// Dummy debouncer test verifying timer resets
	var counter int32
	d := &Debouncer{
		interval: 50 * time.Millisecond,
		timers:   make(map[string]*time.Timer),
	}

	// Mock Trigger action
	d.timers["1:2026:6"] = time.AfterFunc(d.interval, func() {
		atomic.AddInt32(&counter, 1)
	})

	// Reset before it fires
	d.mu.Lock()
	if old, ok := d.timers["1:2026:6"]; ok {
		old.Stop()
	}
	d.timers["1:2026:6"] = time.AfterFunc(d.interval, func() {
		atomic.AddInt32(&counter, 1)
	})
	d.mu.Unlock()

	time.Sleep(100 * time.Millisecond)

	if atomic.LoadInt32(&counter) != 1 {
		t.Fatalf("Expected counter to be 1 after debounced execution, got %d", atomic.LoadInt32(&counter))
	}
}

func TestDebouncer_ReauthNotificationDeduplicatedAndClearedOnReconnect(t *testing.T) {
	env := testhelper.NewEnv(t)
	uid, _ := env.DB.CreateLocalUser("deb@example.com", "Deb User", "pass")

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			_ = r.ParseForm()
			if r.FormValue("grant_type") == "authorization_code" {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"token_type":    "Bearer",
					"access_token":  "new-access",
					"refresh_token": "new-refresh",
					"expires_in":    3600,
				})
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		if r.URL.Path == "/me" {
			_ = json.NewEncoder(w).Encode(map[string]string{"mail": "deb@company.com"})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer mockServer.Close()

	cfg := &Config{
		TenantID:     "common",
		ClientID:     "mock-client-id",
		SecretKey:    "test-secret-32-chars-long-must-be-ok",
		AppName:      "MyPresence",
		GraphBaseURL: mockServer.URL,
		LoginBaseURL: mockServer.URL,
	}
	client := NewClient(cfg, env.DB)
	encAccess, _ := EncryptToken("stale-access", cfg.SecretKey)
	encRefresh, _ := EncryptToken("revoked-refresh", cfg.SecretKey)
	_ = env.DB.SaveUserO365Token(uid, "deb@company.com", encAccess, encRefresh, time.Now().Add(1*time.Minute), true)

	deb := NewDebouncer(client, 20*time.Millisecond)
	deb.Trigger(uid, 2026, 6)
	time.Sleep(120 * time.Millisecond)
	// Second trigger while needs_reauth must not create duplicate notification
	deb.Trigger(uid, 2026, 6)
	time.Sleep(120 * time.Millisecond)

	notifs, err := env.DB.GetUnreadNotifications(uid)
	if err != nil {
		t.Fatalf("GetUnreadNotifications: %v", err)
	}
	if len(notifs) != 1 || notifs[0].Type != NotifTypeO365Reauth {
		t.Fatalf("expected exactly 1 o365_reauth notification, got %+v", notifs)
	}

	// Re-authenticating clears needs_reauth, preserves auto_sync, and acknowledges notification
	state := client.GenerateState(uid, "/")
	if _, _, tokRec, err := client.ExchangeCode("fresh-code", state); err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	} else if tokRec.NeedsReauth || !tokRec.AutoSync {
		t.Fatalf("expected needs_reauth=false and auto_sync=true, got %+v", tokRec)
	}
	after, _ := env.DB.GetUnreadNotifications(uid)
	if len(after) != 0 {
		t.Fatalf("expected o365_reauth notification acknowledged on reconnect, got %+v", after)
	}
}
