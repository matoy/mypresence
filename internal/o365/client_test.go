package o365

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matoy/mypresence/internal/models"
	"github.com/matoy/mypresence/internal/testhelper"
)

func TestStateGenerationAndValidation(t *testing.T) {
	cfg := &Config{
		SecretKey: "secret-key-32-chars-long-minimum-!",
		ClientID:  "test-client-id",
	}
	c := NewClient(cfg, nil)

	state := c.GenerateState(42, "/?month=5")
	userID, returnTo, err := c.ValidateState(state)
	if err != nil {
		t.Fatalf("ValidateState failed: %v", err)
	}
	if userID != 42 {
		t.Errorf("Expected userID 42, got %d", userID)
	}
	if returnTo != "/?month=5" {
		t.Errorf("Expected returnTo /?month=5, got %s", returnTo)
	}

	// Tampered state
	tampered := state + "extra"
	_, _, err = c.ValidateState(tampered)
	if err == nil {
		t.Fatal("Expected error on tampered state")
	}

	// AuthURL
	authURL := c.AuthURL(42, "/test")
	if !strings.Contains(authURL, "client_id=test-client-id") {
		t.Errorf("AuthURL missing client_id: %s", authURL)
	}
}

func TestExchangeCodeAndGraphOperations(t *testing.T) {
	env := testhelper.NewEnv(t)
	uid, err := env.DB.CreateLocalUser("user@example.com", "Alice", "password")
	if err != nil {
		t.Fatalf("CreateLocalUser: %v", err)
	}

	var createdEvents []map[string]interface{}
	var updatedEvents []string
	var updatedPayloads []map[string]interface{}
	var deletedEvents []string

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Token endpoint
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"token_type":    "Bearer",
				"access_token":  "mock-access-token",
				"refresh_token": "mock-refresh-token",
				"expires_in":    3600,
			})
			return
		}

		// /me profile endpoint
		if r.URL.Path == "/me" {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"mail":                "alice.work@company.com",
				"userPrincipalName":   "alice.work@company.com",
			})
			return
		}

		// /me/calendar/events
		if r.URL.Path == "/me/calendar/events" && r.Method == http.MethodPost {
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdEvents = append(createdEvents, body)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id": "graph-event-id-123",
			})
			return
		}

		// /me/calendar/events/{id} PATCH
		if strings.HasPrefix(r.URL.Path, "/me/calendar/events/") && r.Method == http.MethodPatch {
			id := strings.TrimPrefix(r.URL.Path, "/me/calendar/events/")
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			updatedEvents = append(updatedEvents, id)
			updatedPayloads = append(updatedPayloads, body)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": id})
			return
		}

		// /me/calendar/events/{id} DELETE
		if strings.HasPrefix(r.URL.Path, "/me/calendar/events/") && r.Method == http.MethodDelete {
			id := strings.TrimPrefix(r.URL.Path, "/me/calendar/events/")
			deletedEvents = append(deletedEvents, id)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		http.NotFound(w, r)
	}))
	defer mockServer.Close()

	cfg := &Config{
		TenantID:     "common",
		ClientID:     "mock-client-id",
		ClientSecret: "mock-secret",
		RedirectURL:  "http://localhost:8080/auth/o365/callback",
		SecretKey:    "test-secret-32-chars-long-must-be-ok",
		AppName:      "MyPresence",
		GraphBaseURL: mockServer.URL,
		LoginBaseURL: mockServer.URL,
	}

	client := NewClient(cfg, env.DB)

	state := client.GenerateState(uid, "/calendar")
	gotUID, returnTo, tokenRec, err := client.ExchangeCode("mock-auth-code", state)
	if err != nil {
		t.Fatalf("ExchangeCode failed: %v", err)
	}
	if gotUID != uid || returnTo != "/calendar" {
		t.Errorf("Unexpected UID or returnTo: %d, %s", gotUID, returnTo)
	}
	if tokenRec.MicrosoftEmail != "alice.work@company.com" {
		t.Errorf("Expected microsoft email alice.work@company.com, got %s", tokenRec.MicrosoftEmail)
	}

	// GetValidAccessToken
	token, err := client.GetValidAccessToken(uid)
	if err != nil {
		t.Fatalf("GetValidAccessToken failed: %v", err)
	}
	if token != "mock-access-token" {
		t.Errorf("Expected mock-access-token, got %s", token)
	}

	// CreateEvent
	evt := Event{
		Subject:     "[MyPresence] Remote work",
		Date:        "2026-06-02",
		Half:        "full",
		ShowAs:      "workingElsewhere",
		Description: "Sync test",
	}
	eventID, err := client.CreateEvent(token, evt)
	if err != nil {
		t.Fatalf("CreateEvent failed: %v", err)
	}
	if eventID != "graph-event-id-123" {
		t.Errorf("Unexpected event ID: %s", eventID)
	}
	if len(createdEvents) != 1 {
		t.Fatalf("Expected 1 created event, got %d", len(createdEvents))
	}
	if createdEvents[0]["showAs"] != "workingElsewhere" {
		t.Errorf("Expected showAs workingElsewhere, got %v", createdEvents[0]["showAs"])
	}
	if v, ok := createdEvents[0]["isReminderOn"].(bool); !ok || v {
		t.Errorf("Expected isReminderOn=false on created event, got %v (present=%v)", createdEvents[0]["isReminderOn"], ok)
	}

	// UpdateEvent
	evt.ShowAs = "oof"
	if err := client.UpdateEvent(token, eventID, evt); err != nil {
		t.Fatalf("UpdateEvent failed: %v", err)
	}
	if len(updatedEvents) != 1 || updatedEvents[0] != eventID {
		t.Errorf("Expected updated event %s, got %v", eventID, updatedEvents)
	}
	if len(updatedPayloads) != 1 {
		t.Fatalf("Expected 1 updated payload, got %d", len(updatedPayloads))
	}
	if v, ok := updatedPayloads[0]["isReminderOn"].(bool); !ok || v {
		t.Errorf("Expected isReminderOn=false on updated event, got %v (present=%v)", updatedPayloads[0]["isReminderOn"], ok)
	}

	// DeleteEvent
	if err := client.DeleteEvent(token, eventID); err != nil {
		t.Fatalf("DeleteEvent failed: %v", err)
	}
	if len(deletedEvents) != 1 || deletedEvents[0] != eventID {
		t.Errorf("Expected deleted event %s, got %v", eventID, deletedEvents)
	}
}

func TestBuildGraphPayload_DisablesReminder(t *testing.T) {
	c := NewClient(&Config{AppName: "MyPresence"}, nil)
	cases := []struct {
		half          string
		wantAllDay    bool
	}{
		{half: "full", wantAllDay: true},
		{half: "AM", wantAllDay: false},
		{half: "PM", wantAllDay: false},
	}
	for _, tc := range cases {
		payload := c.buildGraphPayload(Event{
			Subject:     "[MyPresence] Remote",
			Date:        "2026-06-02",
			Half:        tc.half,
			ShowAs:      "workingElsewhere",
			Description: "Reminder off check",
		})
		v, ok := payload["isReminderOn"].(bool)
		if !ok || v {
			t.Errorf("half=%s: expected isReminderOn=false, got %v (present=%v)", tc.half, payload["isReminderOn"], ok)
		}
		if payload["isAllDay"] != tc.wantAllDay {
			t.Errorf("half=%s: expected isAllDay=%v, got %v", tc.half, tc.wantAllDay, payload["isAllDay"])
		}
	}
}

func TestGetValidAccessToken_RevocationMarksNeedsReauthAndPreservesAutoSync(t *testing.T) {
	cases := []struct {
		name string
		err  string
		desc string
	}{
		{"invalid_grant", "invalid_grant", "token revoked"},
		{"interaction_required", "interaction_required", "MFA required"},
		{"aadsts50173", "server_error", "AADSTS50173: grant expired due to revocation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := testhelper.NewEnv(t)
			uid, err := env.DB.CreateLocalUser("revoked@example.com", "Revoked", "pass")
			if err != nil {
				t.Fatalf("CreateLocalUser: %v", err)
			}
			mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error":             tc.err,
					"error_description": tc.desc,
				})
			}))
			defer mockServer.Close()

			cfg := &Config{
				TenantID:     "common",
				ClientID:     "mock-client-id",
				SecretKey:    "test-secret-32-chars-long-must-be-ok",
				GraphBaseURL: mockServer.URL,
				LoginBaseURL: mockServer.URL,
			}
			client := NewClient(cfg, env.DB)
			encAccess, _ := EncryptToken("stale-access", cfg.SecretKey)
			encRefresh, _ := EncryptToken("revoked-refresh", cfg.SecretKey)
			// Save token near expiry so refresh triggers immediately, with auto_sync=true
			if err := env.DB.SaveUserO365Token(uid, "revoked@office.com", encAccess, encRefresh, time.Now().Add(1*time.Minute), true); err != nil {
				t.Fatalf("SaveUserO365Token: %v", err)
			}
			if err := env.DB.SaveCalendarSyncEvent(models.CalendarSyncEvent{
				UserID: uid, Date: "2026-06-01", Half: "full", StatusID: 2, O365EventID: "evt-keep", O365ShowAs: "workingElsewhere",
			}); err != nil {
				t.Fatalf("SaveCalendarSyncEvent: %v", err)
			}

			_, err = client.GetValidAccessToken(uid)
			if !errors.Is(err, ErrReauthRequired) {
				t.Fatalf("expected ErrReauthRequired, got %v", err)
			}

			tok, err := env.DB.GetUserO365Token(uid)
			if err != nil || tok == nil {
				t.Fatalf("expected token row preserved, got tok=%v err=%v", tok, err)
			}
			if !tok.NeedsReauth || !tok.AutoSync || tok.MicrosoftEmail != "revoked@office.com" {
				t.Errorf("unexpected token state after revocation: %+v", tok)
			}
			if tok.AccessToken != "" || tok.RefreshToken != "" {
				t.Errorf("expected revoked tokens to be wiped, got access=%q refresh=%q", tok.AccessToken, tok.RefreshToken)
			}
			syncEvents, _ := env.DB.GetCalendarSyncEvents(uid, "2026-06-01", "2026-06-30")
			if len(syncEvents) != 1 || syncEvents[0].O365EventID != "evt-keep" {
				t.Errorf("expected calendar_sync_events preserved, got %+v", syncEvents)
			}
		})
	}
}
