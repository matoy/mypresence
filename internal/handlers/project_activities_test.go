package handlers

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/matoy/mypresence/internal/config"
	"github.com/matoy/mypresence/internal/i18n"
	"github.com/matoy/mypresence/internal/middleware"
	"github.com/matoy/mypresence/internal/models"
)

// ─── resolveManualTeam ─────────────────────────────────────────────────────────

func TestResolveManualTeam_NoTeams(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("noteam@test.com", "NoTeam", "password1")

	if got := h.resolveManualTeam(uid); got != nil {
		t.Errorf("expected nil, got %+v", got)
	}
}

func TestResolveManualTeam_NonManualTeam(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("normal@test.com", "Normal", "password1")
	tid, _ := d.CreateTeam("Regular Team")
	d.AddTeamMember(tid, uid) //nolint:errcheck

	if got := h.resolveManualTeam(uid); got != nil {
		t.Errorf("expected nil for non-manual team, got %+v", got)
	}
}

func TestResolveManualTeam_ReturnsManualTeam(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("manual@test.com", "Manual", "password1")
	tid, _ := d.CreateTeamWithDetails("Manual Team", "PROJ", true, false)
	d.AddTeamMember(tid, uid) //nolint:errcheck

	got := h.resolveManualTeam(uid)
	if got == nil {
		t.Fatal("expected a manual team")
	}
	if got.ID != tid || got.JiraSpaceKey != "PROJ" {
		t.Errorf("unexpected team: %+v", got)
	}
}

func TestResolveManualTeam_MultipleManualTeams_PicksFirstByName(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("multi@test.com", "Multi", "password1")
	tidB, _ := d.CreateTeamWithDetails("Bravo Team", "BRV", true, false)
	tidA, _ := d.CreateTeamWithDetails("Alpha Team", "ALP", true, false)
	d.AddTeamMember(tidB, uid) //nolint:errcheck
	d.AddTeamMember(tidA, uid) //nolint:errcheck

	got := h.resolveManualTeam(uid)
	if got == nil || got.ID != tidA {
		t.Errorf("expected Alpha Team (alphabetically first), got %+v", got)
	}
}

// ─── validateActivityRequest ──────────────────────────────────────────────────

func TestValidateActivityRequest_InvalidType(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid1@test.com", "Valid1", "password1")

	if err := h.validateActivityRequest(uid, "2026-05-04", "bogus", "", "", 50, 0); err == nil {
		t.Error("expected error for invalid activity type")
	}
}

func TestValidateActivityRequest_JiraWithoutKey(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid2@test.com", "Valid2", "password1")

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeJira, "", "", 50, 0); err == nil {
		t.Error("expected error when jira type has no key")
	}
}

func TestValidateActivityRequest_PercentageOutOfRange(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid3@test.com", "Valid3", "password1")

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 0, 0); err == nil {
		t.Error("expected error for percentage <= 0")
	}
	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 101, 0); err == nil {
		t.Error("expected error for percentage > 100")
	}
}

func TestValidateActivityRequest_NonBillableDate(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid4@test.com", "Valid4", "password1")

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 50, 0); err == nil {
		t.Error("expected error for a date with no billable presence")
	}
}

func TestValidateActivityRequest_ExceedsDayAllocation(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid5@test.com", "Valid5", "password1")
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 60, 0); err != nil {
		t.Fatalf("expected first 60%% to be valid: %v", err)
	}
	d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "", 60) //nolint:errcheck

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 60, 0); err == nil {
		t.Error("expected error when total would exceed 100%")
	}
}

func TestValidateActivityRequest_HalfDayCapsAt50(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("valid6@test.com", "Valid6", "password1")
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "AM") //nolint:errcheck

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 50, 0); err != nil {
		t.Fatalf("expected 50%% to be valid on a half day: %v", err)
	}
	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 51, 0); err == nil {
		t.Error("expected error exceeding the 50% cap on a half day")
	}
}

func TestValidateActivityRequest_RequireComment(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("reqcomm@test.com", "Req Comm", "password1")
	tid, _ := d.CreateTeamWithDetails("Req Comm Team", "", true, true)
	d.AddTeamMember(tid, uid) //nolint:errcheck
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "", 50, 0); err == nil || !strings.Contains(err.Error(), "comment is required") {
		t.Errorf("expected comment required error for Other, got %v", err)
	}
	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeServiceNow, "", "  ", 50, 0); err == nil || !strings.Contains(err.Error(), "comment is required") {
		t.Errorf("expected comment required error for ServiceNow, got %v", err)
	}
	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeOther, "", "Done some work", 50, 0); err != nil {
		t.Errorf("expected success with comment, got %v", err)
	}
	if err := h.validateActivityRequest(uid, "2026-05-04", models.ActivityTypeJira, "PROJ-1", "", 50, 0); err != nil {
		t.Errorf("expected Jira activity without comment to succeed even when team requires comments, got %v", err)
	}
}

// ─── CreateProjectActivity / UpdateProjectActivity / DeleteProjectActivity ────

func createActivityTestUser(t *testing.T, d interface {
	CreateLocalUser(string, string, string) (int64, error)
	CreateSession(int64) (string, error)
}, email string) (int64, string) {
	t.Helper()
	uid, err := d.CreateLocalUser(email, "Test User", "password1")
	if err != nil {
		t.Fatalf("CreateLocalUser: %v", err)
	}
	tok, err := d.CreateSession(uid)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return uid, tok
}

func TestCreateProjectActivity_Success(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "createact1@test.com")
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	body := []byte(`{"date":"2026-05-04","activity_type":"other","comment":"support","percentage":40}`)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.CreateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateProjectActivity_ValidationError(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	_, tok := createActivityTestUser(t, d, "createact2@test.com")

	body := []byte(`{"date":"2026-05-04","activity_type":"other","percentage":40}`)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.CreateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 (non-billable date), got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateProjectActivity_BadJSON(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	_, tok := createActivityTestUser(t, d, "createact3@test.com")

	req := httptest.NewRequest(http.MethodPost, "/api/project-activities", bytes.NewReader([]byte("{bad")))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.CreateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestUpdateProjectActivity_OwnerCanUpdate(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "updateact1@test.com")
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck
	id, _ := d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "old", 40)

	body := []byte(`{"activity_type":"other","comment":"new","percentage":80}`)
	req := httptest.NewRequest(http.MethodPut, "/api/project-activities/"+strconvI64(id), bytes.NewReader(body))
	req.SetPathValue("id", strconvI64(id))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.UpdateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	a, _ := d.GetProjectActivity(id)
	if a.Comment != "new" || a.Percentage != 80 {
		t.Errorf("unexpected activity after update: %+v", a)
	}
}

func TestUpdateProjectActivity_NotOwner_Returns403(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	owner, _ := createActivityTestUser(t, d, "owner1@test.com")
	_, otherTok := createActivityTestUser(t, d, "other1@test.com")
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(owner, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck
	id, _ := d.CreateProjectActivity(owner, "2026-05-04", models.ActivityTypeOther, "", "", "", 40)

	body := []byte(`{"activity_type":"other","comment":"hacked","percentage":10}`)
	req := httptest.NewRequest(http.MethodPut, "/api/project-activities/"+strconvI64(id), bytes.NewReader(body))
	req.SetPathValue("id", strconvI64(id))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: otherTok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.UpdateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateProjectActivity_NotFound(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	_, tok := createActivityTestUser(t, d, "notfound1@test.com")

	body := []byte(`{"activity_type":"other","percentage":10}`)
	req := httptest.NewRequest(http.MethodPut, "/api/project-activities/99999", bytes.NewReader(body))
	req.SetPathValue("id", "99999")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.UpdateProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestDeleteProjectActivity_OwnerCanDelete(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "deleteact1@test.com")
	id, _ := d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "", 40)

	req := httptest.NewRequest(http.MethodDelete, "/api/project-activities/"+strconvI64(id), nil)
	req.SetPathValue("id", strconvI64(id))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.DeleteProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := d.GetProjectActivity(id); err == nil {
		t.Error("expected activity to be deleted")
	}
}

func TestDeleteProjectActivity_NotOwner_Returns403(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	owner, _ := createActivityTestUser(t, d, "owner2@test.com")
	_, otherTok := createActivityTestUser(t, d, "other2@test.com")
	id, _ := d.CreateProjectActivity(owner, "2026-05-04", models.ActivityTypeOther, "", "", "", 40)

	req := httptest.NewRequest(http.MethodDelete, "/api/project-activities/"+strconvI64(id), nil)
	req.SetPathValue("id", strconvI64(id))
	req.AddCookie(&http.Cookie{Name: "session", Value: otherTok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.DeleteProjectActivity)).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
}

// ─── ListProjectActivitiesAPI ──────────────────────────────────────────────────

func TestListProjectActivitiesAPI_ReturnsMonthActivities(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "listact1@test.com")
	d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "", 40) //nolint:errcheck

	req := httptest.NewRequest(http.MethodGet, "/api/project-activities?year=2026&month=5", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ListProjectActivitiesAPI)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &out) //nolint:errcheck
	activities := out["activities"].([]interface{})
	if len(activities) != 1 {
		t.Errorf("expected 1 activity, got %d", len(activities))
	}
}

func TestListProjectActivitiesAPI_InvalidMonth(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	_, tok := createActivityTestUser(t, d, "listact2@test.com")

	req := httptest.NewRequest(http.MethodGet, "/api/project-activities?year=2026&month=13", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ListProjectActivitiesAPI)).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// ─── ListJiraTicketsAPI ─────────────────────────────────────────────────────────

func TestListJiraTicketsAPI_JiraDisabled_ReturnsEmpty(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d, Config: &config.Config{JiraEnabled: false}}
	_, tok := createActivityTestUser(t, d, "jira1@test.com")

	req := httptest.NewRequest(http.MethodGet, "/api/project-activities/jira-tickets", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ListJiraTicketsAPI)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &out) //nolint:errcheck
	if len(out["tickets"].([]interface{})) != 0 {
		t.Error("expected empty ticket list when Jira is disabled")
	}
}

func TestListJiraTicketsAPI_NoManualTeam_ReturnsEmpty(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d, Config: &config.Config{JiraEnabled: true, JiraBaseURL: "https://x.atlassian.net", JiraEmail: "a@a.com", JiraToken: "t"}}
	_, tok := createActivityTestUser(t, d, "jira2@test.com")

	req := httptest.NewRequest(http.MethodGet, "/api/project-activities/jira-tickets", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ListJiraTicketsAPI)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &out) //nolint:errcheck
	if len(out["tickets"].([]interface{})) != 0 {
		t.Error("expected empty ticket list when user has no manual team")
	}
}

// ─── ProjectsPage manual mode ───────────────────────────────────────────────────

func TestProjectsPage_ManualMode_RendersManualData(t *testing.T) {
	d := newExtraTestDB(t)
	var rendered map[string]interface{}
	h := &ProjectsHandler{DB: d, Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
		rendered = data.(map[string]interface{})
	}}
	uid, tok := createActivityTestUser(t, d, "manualpage1@test.com")
	tid, _ := d.CreateTeamWithDetails("Manual Team", "PROJ", true, false)
	d.AddTeamMember(tid, uid) //nolint:errcheck
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	req := httptest.NewRequest(http.MethodGet, "/projects?year=2026&month=5", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsPage)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if rendered["ManualMode"] != true {
		t.Fatalf("expected ManualMode=true, got %+v", rendered["ManualMode"])
	}
	dates := rendered["ManualDates"].([]string)
	if len(dates) != 31 || dates[0] != "2026-05-31" || dates[len(dates)-1] != "2026-05-01" {
		t.Errorf("unexpected ManualDates order/length: len=%d first=%s last=%s", len(dates), dates[0], dates[len(dates)-1])
	}
	weights := rendered["ManualWeights"].(map[string]float64)
	if weights["2026-05-04"] != 1.0 {
		t.Errorf("expected weight 1.0 for 2026-05-04, got %v", weights["2026-05-04"])
	}
	if weights["2026-05-01"] != 0.0 {
		t.Errorf("expected weight 0.0 for non-billable 2026-05-01, got %v", weights["2026-05-01"])
	}
}

func TestProjectsPage_NormalMode_WhenNoManualTeam(t *testing.T) {
	d := newExtraTestDB(t)
	var rendered map[string]interface{}
	h := &ProjectsHandler{DB: d, Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
		rendered = data.(map[string]interface{})
	}}
	_, tok := createActivityTestUser(t, d, "normalpage1@test.com")

	req := httptest.NewRequest(http.MethodGet, "/projects", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsPage)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if _, ok := rendered["ManualMode"]; ok {
		t.Error("expected no ManualMode key in normal mode")
	}
	if _, ok := rendered["Projects"]; !ok {
		t.Error("expected Projects key in normal mode")
	}
}

// ─── Team activities report ─────────────────────────────────────────────────────

func TestAccessibleManualTeams_ProjectsAdmin_SeesAll(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	tid1, _ := d.CreateTeamWithDetails("Alpha", "ALP", true, false)
	d.CreateTeamWithDetails("Beta", "BET", false, false) //nolint:errcheck
	tid3, _ := d.CreateTeamWithDetails("Gamma", "GAM", true, false)

	admin := &models.User{Roles: models.RoleProjectsManager}
	teams := h.accessibleManualTeams(admin)
	if len(teams) != 2 {
		t.Fatalf("expected 2 manual teams, got %d", len(teams))
	}
	if teams[0].ID != tid1 || teams[1].ID != tid3 {
		t.Errorf("unexpected teams order: %+v", teams)
	}
}

func TestAccessibleManualTeams_TeamLeader_SeesOwnOnly(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, _ := d.CreateLocalUser("tlmanual@test.com", "TL Manual", "password1")
	myTeam, _ := d.CreateTeamWithDetails("My Manual Team", "MYT", true, false)
	d.CreateTeamWithDetails("Other Manual Team", "OTH", true, false) //nolint:errcheck
	d.AddTeamMember(myTeam, uid)                                     //nolint:errcheck
	d.SetTeamLeaders(myTeam, []int64{uid})                           //nolint:errcheck

	leader := &models.User{ID: uid, Roles: "basic"}
	teams := h.accessibleManualTeams(leader)
	if len(teams) != 1 || teams[0].ID != myTeam {
		t.Errorf("expected only own manual team, got %+v", teams)
	}
}

func TestTeamActivitiesForMonth_EnrichesUserNames(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	tid, _ := d.CreateTeamWithDetails("Reporting Team", "REP", true, false)
	uid, _ := d.CreateLocalUser("reportmember@test.com", "Report Member", "password1")
	d.AddTeamMember(tid, uid)                                                            //nolint:errcheck
	d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "", 40) //nolint:errcheck

	activities, err := h.teamActivitiesForMonth(tid, 2026, 5)
	if err != nil {
		t.Fatalf("teamActivitiesForMonth: %v", err)
	}
	if len(activities) != 1 || activities[0].UserName != "Report Member" {
		t.Errorf("unexpected activities: %+v", activities)
	}
}

func TestProjectsReportPage_ActivitiesView_Renders(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d, Render: noRender}
	tid, _ := d.CreateTeamWithDetails("View Team", "VWT", true, false)
	uid, _ := d.CreateLocalUser("viewmember@test.com", "View Member", "password1")
	d.AddTeamMember(tid, uid) //nolint:errcheck

	req := createAdminReq(t, d, http.MethodGet, "/admin/projects-report?view=activities&team="+strconvI64(tid)+"&year=2026&month=5", nil)
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestProjectsReportPage_ActivitiesView_PassesJiraBaseURL(t *testing.T) {
	d := newExtraTestDB(t)
	var gotJiraBaseURL interface{}
	h := &ProjectsHandler{
		DB:     d,
		Config: &config.Config{JiraEnabled: true, JiraBaseURL: "https://acme.atlassian.net", JiraEmail: "a@a.com", JiraToken: "t"},
		Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
			m := data.(map[string]interface{})
			gotJiraBaseURL = m["JiraBaseURL"]
		},
	}
	tid, _ := d.CreateTeamWithDetails("Jira URL Team", "JUT", true, false)
	uid, _ := d.CreateLocalUser("jiraurlmember@test.com", "Jira URL Member", "password1")
	d.AddTeamMember(tid, uid) //nolint:errcheck

	req := createAdminReq(t, d, http.MethodGet, "/admin/projects-report?view=activities&team="+strconvI64(tid), nil)
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w, req)
	if gotJiraBaseURL != "https://acme.atlassian.net" {
		t.Errorf("expected JiraBaseURL to be passed through, got %v", gotJiraBaseURL)
	}
}

func TestProjectsReportPage_ActivitiesView_JiraBaseURLEmptyWhenNoConfig(t *testing.T) {
	d := newExtraTestDB(t)
	var gotJiraBaseURL interface{}
	h := &ProjectsHandler{DB: d, Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
		m := data.(map[string]interface{})
		gotJiraBaseURL = m["JiraBaseURL"]
	}}

	req := createAdminReq(t, d, http.MethodGet, "/admin/projects-report?view=activities", nil)
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w, req)
	if gotJiraBaseURL != "" {
		t.Errorf("expected empty JiraBaseURL when Config is nil, got %v", gotJiraBaseURL)
	}
}

func TestProjectsReportAPI_ActivitiesView_ReturnsJSON(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d, Render: noRender}
	tid, _ := d.CreateTeamWithDetails("API View Team", "AVT", true, false)
	uid, _ := d.CreateLocalUser("apiviewmember@test.com", "API View Member", "password1")
	d.AddTeamMember(tid, uid)                                                            //nolint:errcheck
	d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "", 40) //nolint:errcheck

	req := createAdminReq(t, d, http.MethodGet, "/api/projects-report?view=activities&team="+strconvI64(tid)+"&year=2026&month=5", nil)
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportAPI)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	activities := out["activities"].([]interface{})
	if len(activities) != 1 {
		t.Errorf("expected 1 activity, got %d", len(activities))
	}
}

// ─── SetDayActivities ───────────────────────────────────────────────────────────

func TestSetDayActivities_SuccessAndReplace(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "dayacts@test.com")
	tid, _ := d.CreateTeamWithDetails("Day Acts Team", "DAT", true, false)
	d.AddTeamMember(tid, uid) //nolint:errcheck
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	// Initial single activity
	d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeOther, "", "", "old", 50) //nolint:errcheck

	// Save batch of two new activities for the day
	body := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeOther, "comment": "Act 1", "percentage": 25.0},
			{"activity_type": models.ActivityTypeServiceNow, "comment": "Act 2", "percentage": 75.0},
		},
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(bodyBytes))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	acts, _ := d.ListUserActivitiesForMonth(uid, 2026, 5)
	if len(acts) != 2 {
		t.Fatalf("expected 2 activities, got %d", len(acts))
	}
	if acts[0].Percentage != 25 || acts[1].Percentage != 75 {
		t.Errorf("unexpected percentages: %+v", acts)
	}
}

func TestSetDayActivities_ExceedAllocation(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "dayactsexceed@test.com")
	tid, _ := d.CreateTeamWithDetails("Exceed Team", "EXT", true, false)
	d.AddTeamMember(tid, uid) //nolint:errcheck
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	body := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeOther, "comment": "Act 1", "percentage": 60.0},
			{"activity_type": models.ActivityTypeOther, "comment": "Act 2", "percentage": 50.0},
		},
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(bodyBytes))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
}

func TestSetDayActivities_RequireCommentValidation(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "dayactsreqcomm@test.com")
	tid, _ := d.CreateTeamWithDetails("Req Comm Team", "RCT", true, true)
	d.AddTeamMember(tid, uid) //nolint:errcheck
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full") //nolint:errcheck

	// 1. Other activity without comment fails
	bodyOther := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeOther, "comment": "", "percentage": 50.0},
		},
	}
	bodyBytes, _ := json.Marshal(bodyOther)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(bodyBytes))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing required comment on other activity, got %d", w.Code)
	}

	// 2. ServiceNow activity without comment fails
	bodySN := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeServiceNow, "comment": "", "percentage": 50.0},
		},
	}
	bodyBytes, _ = json.Marshal(bodySN)
	req = httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(bodyBytes))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w = httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing required comment on servicenow activity, got %d", w.Code)
	}

	// 3. Jira activity with ticket key but empty comment succeeds
	bodyJira := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeJira, "jira_key": "RCT-123", "jira_title": "Fix bug", "comment": "", "percentage": 50.0},
		},
	}
	bodyBytes, _ = json.Marshal(bodyJira)
	req = httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(bodyBytes))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w = httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for Jira activity with empty comment, got %d: %s", w.Code, w.Body.String())
	}
}

func TestProjectsReport_ActivitiesView_DateRangeAndMultiTeam(t *testing.T) {
	d := newExtraTestDB(t)
	var captured map[string]interface{}
	h := &ProjectsHandler{
		DB: d,
		Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
			captured = data.(map[string]interface{})
		},
	}

	tid1, _ := d.CreateTeamWithDetails("Alpha Manual", "ALP", true, false)
	tid2, _ := d.CreateTeamWithDetails("Beta Manual", "BET", true, false)
	tid3, _ := d.CreateTeamWithDetails("Unled Manual", "UNL", true, false)
	leaderID, tok := createActivityTestUser(t, d, "multileader@test.com")
	u1, _ := d.CreateLocalUser("m1@test.com", "Alice M1", "password1")
	u2, _ := d.CreateLocalUser("m2@test.com", "Bob M2", "password1")
	u3, _ := d.CreateLocalUser("m3@test.com", "Carol M3", "password1")
	d.AddTeamMember(tid1, u1)                    //nolint:errcheck
	d.AddTeamMember(tid2, u2)                    //nolint:errcheck
	d.AddTeamMember(tid3, u3)                    //nolint:errcheck
	d.SetTeamLeaders(tid1, []int64{leaderID})    //nolint:errcheck
	d.SetTeamLeaders(tid2, []int64{leaderID})    //nolint:errcheck
	if _, err := d.CreateProjectActivity(u1, "2026-04-28", models.ActivityTypeJira, "ALP-1", "April Ticket", "work", 100); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProjectActivity(u2, "2026-05-05", models.ActivityTypeServiceNow, "", "", "INC-10", 50); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProjectActivity(u3, "2026-05-05", models.ActivityTypeOther, "", "", "should not leak", 100); err != nil {
		t.Fatal(err)
	}

	// 1. Default multi-team leader request with cross-month date_from/date_to -> AllTeamsMode=true
	req := httptest.NewRequest(http.MethodGet, "/admin/projects-report?view=activities&date_from=2026-04-15&date_to=2026-05-15", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if captured["AllTeamsMode"] != true {
		t.Errorf("expected AllTeamsMode=true for multi-team leader, got %v", captured["AllTeamsMode"])
	}
	if captured["IsRestrictedLeader"] != true {
		t.Errorf("expected IsRestrictedLeader=true, got %v", captured["IsRestrictedLeader"])
	}
	if captured["IsRange"] != true || captured["FilterDateFrom"] != "2026-04-15" || captured["FilterDateTo"] != "2026-05-15" {
		t.Errorf("unexpected range params: isRange=%v from=%v to=%v", captured["IsRange"], captured["FilterDateFrom"], captured["FilterDateTo"])
	}
	acts := captured["Activities"].([]models.ProjectActivity)
	if len(acts) != 2 {
		t.Fatalf("expected 2 activities across both led teams & months, got %d: %+v", len(acts), acts)
	}
	for _, a := range acts {
		if a.UserID == u3 {
			t.Fatalf("unled team activity leaked into multi-team leader report")
		}
	}

	// 2. Explicit team selection narrows scope and disables AllTeamsMode
	req2 := httptest.NewRequest(http.MethodGet, "/admin/projects-report?view=activities&team="+strconvI64(tid1)+"&date_from=2026-04-15&date_to=2026-05-15", nil)
	req2.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w2 := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}
	if captured["AllTeamsMode"] != false || captured["SelectedTeamID"] != tid1 {
		t.Errorf("expected single team %d with AllTeamsMode=false, got team=%v all=%v", tid1, captured["SelectedTeamID"], captured["AllTeamsMode"])
	}
	acts2 := captured["Activities"].([]models.ProjectActivity)
	if len(acts2) != 1 || acts2[0].JiraKey != "ALP-1" {
		t.Errorf("expected only ALP-1 from team 1, got %+v", acts2)
	}

	// 3. API endpoint with ?team=all and range
	reqAPI := httptest.NewRequest(http.MethodGet, "/api/projects-report?view=activities&team=all&date_from=2026-04-01&date_to=2026-05-31", nil)
	reqAPI.AddCookie(&http.Cookie{Name: "session", Value: tok})
	wAPI := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportAPI)).ServeHTTP(wAPI, reqAPI)
	if wAPI.Code != http.StatusOK {
		t.Fatalf("expected 200 on API, got %d: %s", wAPI.Code, wAPI.Body.String())
	}
	var out map[string]interface{}
	if err := json.Unmarshal(wAPI.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal api json: %v", err)
	}
	if out["all_teams"] != true || out["is_range"] != true || out["start_date"] != "2026-04-01" || out["end_date"] != "2026-05-31" {
		t.Errorf("unexpected API metadata: %+v", out)
	}
	apiActs := out["activities"].([]interface{})
	if len(apiActs) != 2 {
		t.Errorf("expected 2 API activities across range, got %d", len(apiActs))
	}
}

func TestAdminProjectsReportTemplate_ActivitiesViewRendersSynthesis(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	tplPath := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../web/templates/admin_projects_report.html"))
	tplBytes, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read admin_projects_report template: %v", err)
	}
	funcMap := buildActivityTemplateFuncMap()
	funcMap["json"] = func(v interface{}) template.JS {
		b, _ := json.Marshal(v)
		return template.JS(b) //nolint:gosec
	}
	tmpl, err := template.New("admin_projects_report.html").Funcs(funcMap).Parse(string(tplBytes))
	if err != nil {
		t.Fatalf("parse admin_projects_report template: %v", err)
	}

	acts := []models.ProjectActivity{
		{ID: 1, UserID: 1, UserName: "Alice Dupont", Date: "2026-05-04", ActivityType: models.ActivityTypeJira, JiraKey: "PRJ-10", JiraTitle: "Feature A", JiraDomainCC: "Retail", Comment: "dev", Percentage: 100},
		{ID: 2, UserID: 2, UserName: "Bob Martin", Date: "2026-05-05", ActivityType: models.ActivityTypeServiceNow, Comment: "INC-1", Percentage: 50},
	}

	root := models.PageData{
		T: i18n.T("fr"),
		Data: map[string]interface{}{
			"ViewMode":           "activities",
			"ManualTeams":        []models.Team{{ID: 1, Name: "Team A"}, {ID: 2, Name: "Team B"}},
			"SelectedTeamID":     int64(0),
			"SelectedDomainID":   int64(0),
			"AllTeamsMode":       true,
			"IsRestrictedLeader": true,
			"DomainGroups":       []domainGroupView{},
			"ExtraLedTeams":      []models.Team{},
			"IsDomainManager":    false,
			"Activities":         acts,
			"ActivityYear":       2026,
			"ActivityMonth":      5,
			"IsRange":            true,
			"FilterDateFrom":     "2026-05-01",
			"FilterDateTo":       "2026-05-31",
			"PeriodStartDay":     1,
			"PeriodStartMonth":   5,
			"PeriodStartYear":    2026,
			"PeriodEndDay":       31,
			"PeriodEndMonth":     5,
			"PeriodEndYear":      2026,
			"PrevDateFrom":       "2026-03-31",
			"PrevDateTo":         "2026-04-30",
			"NextDateFrom":       "2026-06-01",
			"NextDateTo":         "2026-07-01",
			"PrevYear":           2026,
			"PrevMonth":          4,
			"NextYear":           2026,
			"NextMonth":          6,
			"JiraBaseURL":        "https://jira.example.com",
			"ShowProjectsTab":    true,
			"ShowTasksTab":       true,
		},
	}

	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "content", root); err != nil {
		t.Fatalf("execute admin_projects_report content template: %v", err)
	}
	html := out.String()
	for _, want := range []string{
		`id="activities-report-data"`,
		`x-data="activitiesReportApp()"`,
		`id="activities-kpi-cards"`,
		`id="jira-tickets-summary"`,
		`id="collaborators-summary"`,
		`id="daily-detail-section"`,
		`id="team-activities-table"`,
		`id="filter-domain-cc"`,
		`id="filter-issue-type"`,
		`id="filter-epic"`,
		`id="jira-issue-types-breakdown"`,
		`id="jira-epics-summary"`,
		`colspan="9"`,
		`colspan="11"`,
		`sortJiraBy`,
		`sortCollabBy`,
		`table-fixed`,
		`PRJ-10`,
		`Retail`,
		`Toutes mes équipes`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("expected rendered template to contain %q", want)
		}
	}
}

func TestProjectActivities_PersistsDomainCCViaHandlers(t *testing.T) {
	d := newExtraTestDB(t)
	h := &ProjectsHandler{DB: d}
	uid, tok := createActivityTestUser(t, d, "handlerdomaincc@test.com")
	tid, _ := d.CreateTeamWithDetails("DomainCC Team", "DCC", true, false)
	if err := d.AddTeamMember(tid, uid); err != nil {
		t.Fatal(err)
	}
	statusID, _ := d.CreateStatus(models.Status{Name: "Billable", Color: "#22c55e", Billable: true, SortOrder: 1})
	if err := d.SetPresences(uid, []string{"2026-05-04"}, statusID, "full"); err != nil {
		t.Fatal(err)
	}

	// 1. SetDayActivities stores jira_domain_cc, jira_issue_type, jira_epic_key and jira_epic_title for jira and clears all for other
	body := map[string]interface{}{
		"date": "2026-05-04",
		"activities": []map[string]interface{}{
			{"activity_type": models.ActivityTypeJira, "jira_key": "DCC-1", "jira_title": "Story", "jira_domain_cc": "Retail", "jira_issue_type": "Improvement", "jira_epic_key": "DCC-0", "jira_epic_title": "Retail Program", "percentage": 50.0},
			{"activity_type": models.ActivityTypeOther, "jira_domain_cc": "ShouldClear", "jira_issue_type": "Bug", "jira_epic_key": "SHOULD-CLEAR", "jira_epic_title": "Should Clear", "comment": "Ops", "percentage": 50.0},
		},
	}
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/project-activities/day", bytes.NewReader(b))
	req.AddCookie(&http.Cookie{Name: "session", Value: tok})
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.SetDayActivities)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("SetDayActivities returned %d: %s", w.Code, w.Body.String())
	}

	acts, err := d.ListUserActivitiesForMonth(uid, 2026, 5)
	if err != nil || len(acts) != 2 {
		t.Fatalf("expected 2 activities, got %d err=%v", len(acts), err)
	}
	if acts[0].JiraDomainCC != "Retail" || acts[0].JiraIssueType != "Improvement" || acts[0].JiraEpicKey != "DCC-0" || acts[0].JiraEpicTitle != "Retail Program" || acts[1].JiraDomainCC != "" || acts[1].JiraIssueType != "" || acts[1].JiraEpicKey != "" || acts[1].JiraEpicTitle != "" {
		t.Errorf("unexpected Jira metadata values: %+v, %+v", acts[0], acts[1])
	}

	// 2. UpdateProjectActivity updates jira_domain_cc, jira_issue_type, and epic metadata
	updBody := map[string]interface{}{
		"activity_type":   models.ActivityTypeJira,
		"jira_key":        "DCC-1",
		"jira_title":      "Story",
		"jira_domain_cc":  "Supply Chain",
		"jira_issue_type": "Bug",
		"jira_epic_key":   "DCC-9",
		"jira_epic_title": "Supply Initiative",
		"percentage":      50.0,
	}
	ub, _ := json.Marshal(updBody)
	uReq := httptest.NewRequest(http.MethodPut, "/api/project-activities/"+strconvI64(acts[0].ID), bytes.NewReader(ub))
	uReq.SetPathValue("id", strconvI64(acts[0].ID))
	uReq.AddCookie(&http.Cookie{Name: "session", Value: tok})
	uW := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.UpdateProjectActivity)).ServeHTTP(uW, uReq)
	if uW.Code != http.StatusOK {
		t.Fatalf("UpdateProjectActivity returned %d: %s", uW.Code, uW.Body.String())
	}

	updated, err := d.GetProjectActivity(acts[0].ID)
	if err != nil || updated.JiraDomainCC != "Supply Chain" || updated.JiraIssueType != "Bug" || updated.JiraEpicKey != "DCC-9" || updated.JiraEpicTitle != "Supply Initiative" {
		t.Errorf("expected updated Jira metadata, got %+v err=%v", updated, err)
	}
}

func TestProjectsReport_ActivitiesView_BackfillsDomainCCFromJira(t *testing.T) {
	d := newExtraTestDB(t)
	var calls int
	var gotRawQuery string
	jiraSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"issues": [
				{
					"key": "INT-2780",
					"fields": {
						"summary": "US_SUP_I_5838 Send PO confirmation from INFOR to SAP",
						"issuetype": {"name": "Story"},
						"customfield_12304": {
							"self": "https://api.atlassian.com/ex/jira/cloud/rest/api/3/customFieldOption/17550",
							"value": "SET - SUPPLY UPSTREAM",
							"id": "17550"
						},
						"parent": {
							"key": "INT-2700",
							"fields": {
								"summary": "Supply Chain Digitization",
								"issuetype": {"name": "Epic"}
							}
						}
					}
				},
				{
					"key": "INT-2781",
					"fields": {
						"summary": "No domain ticket",
						"issuetype": {"name": "Bug"},
						"customfield_12304": null
					}
				},
				{
					"key": "INT-2782",
					"fields": {
						"summary": "Legacy DomainCC set, IssueType & Epic missing in DB",
						"issuetype": {"name": "Improvement"},
						"customfield_12304": {"value": "SET - SUPPLY"},
						"parent": {
							"key": "INT-2700",
							"fields": {
								"summary": "Supply Chain Digitization",
								"issuetype": {"name": "Epic"}
							}
						}
					}
				}
			],
			"isLast": true
		}`))
	}))
	defer jiraSrv.Close()

	var captured map[string]interface{}
	h := &ProjectsHandler{
		DB: d,
		Config: &config.Config{
			JiraEnabled: true,
			JiraBaseURL: jiraSrv.URL,
			JiraCloudID: "5e3ef691-2b17-4839-896e-6d003ace88f1",
			JiraToken:   "scoped-tok",
		},
		Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
			captured = data.(map[string]interface{})
		},
	}

	tid, _ := d.CreateTeamWithDetails("Supply Team", "INT", true, false)
	uid, _ := d.CreateLocalUser("supply@test.com", "Alice Supply", "password1")
	if err := d.AddTeamMember(tid, uid); err != nil {
		t.Fatal(err)
	}
	id1, err := d.CreateProjectActivity(uid, "2026-05-04", models.ActivityTypeJira, "INT-2780", "Old summary", "dev", 40)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateProjectActivity(uid, "2026-05-05", models.ActivityTypeJira, "INT-2781", "No domain ticket", "dev", 30); err != nil {
		t.Fatal(err)
	}
	// Already has JiraDomainCC populated, but JiraIssueType is still empty in DB -> must still backfill JiraIssueType!
	id3, err := d.CreateProjectActivityWithDomainCC(uid, "2026-05-06", models.ActivityTypeJira, "INT-2782", "Perf improvement", "ExistingDCC", "dev", 30)
	if err != nil {
		t.Fatal(err)
	}

	// First request backfills missing metadata from Jira and persists it to DB
	req1 := createAdminReq(t, d, http.MethodGet, "/admin/projects-report?view=activities&team="+strconvI64(tid)+"&year=2026&month=5", nil)
	w1 := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}
	if calls != 1 {
		t.Fatalf("expected 1 Jira backfill call, got %d", calls)
	}
	if !strings.Contains(gotRawQuery, "fields=summary,issuetype,customfield_12304,parent") {
		t.Errorf("expected literal comma in fields query, got %q", gotRawQuery)
	}
	acts := captured["Activities"].([]models.ProjectActivity)
	if len(acts) != 3 ||
		acts[0].JiraDomainCC != "SET - SUPPLY UPSTREAM" || acts[0].JiraIssueType != "Story" || acts[0].JiraEpicKey != "INT-2700" || acts[0].JiraEpicTitle != "Supply Chain Digitization" ||
		acts[1].JiraDomainCC != "" || acts[1].JiraIssueType != "Bug" || acts[1].JiraEpicKey != "" ||
		acts[2].JiraDomainCC != "ExistingDCC" || acts[2].JiraIssueType != "Improvement" || acts[2].JiraEpicKey != "INT-2700" {
		t.Errorf("unexpected enriched activities: %+v", acts)
	}
	persisted, err := d.GetProjectActivity(id1)
	if err != nil || persisted.JiraDomainCC != "SET - SUPPLY UPSTREAM" || persisted.JiraIssueType != "Story" || persisted.JiraEpicKey != "INT-2700" || persisted.JiraEpicTitle != "Supply Chain Digitization" {
		t.Errorf("expected persisted INT-2780 metadata, got %+v err=%v", persisted, err)
	}
	persisted3, err := d.GetProjectActivity(id3)
	if err != nil || persisted3.JiraDomainCC != "ExistingDCC" || persisted3.JiraIssueType != "Improvement" || persisted3.JiraEpicKey != "INT-2700" {
		t.Errorf("expected INT-2782 to keep ExistingDCC and backfill Improvement+Epic, got %+v err=%v", persisted3, err)
	}

	// Second request hits DB for INT-2780 and negative cache for INT-2781 (no extra Jira calls)
	req2 := createAdminReq(t, d, http.MethodGet, "/admin/projects-report?view=activities&team="+strconvI64(tid)+"&year=2026&month=5", nil)
	w2 := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ProjectsReportPage)).ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second call, got %d", w2.Code)
	}
	if calls != 1 {
		t.Errorf("expected 0 extra Jira calls on second load, got total %d", calls)
	}
}

func TestBuildProjectsReportJSON_IncludesDisplayNameAndScheduleFields(t *testing.T) {
	rows := []models.ProjectReportRow{
		{
			Project: models.Project{
				ID:             7,
				Code:           "PRJ-07",
				Name:           "Platform",
				TeamName:       "Core",
				Active:         true,
				MiniProject:    true,
				StartDate:      "2026-01-01",
				EndDate:        "2026-06-30",
				InitialEndDate: "2026-03-31",
			},
			MonthTotals:     map[string]float64{"2026-05": 12},
			TotalPastDays:   5,
			TotalToDateDays: 12,
			TotalDays:       15,
			UserRows: []models.ProjectUserMonth{
				{
					User:            models.User{ID: 42, Name: "Bertrand PERRIN (EXTERNE)"},
					MonthlyDays:     map[string]float64{"2026-05": 12},
					TotalPastDays:   5,
					TotalToDateDays: 12,
					TotalDays:       15,
				},
			},
		},
	}

	got := buildProjectsReportJSON(rows)
	if len(got) != 1 || got[0].Code != "PRJ-07" || got[0].InitialEndDate != "2026-03-31" || !got[0].MiniProject {
		t.Fatalf("unexpected JSON row: %+v", got)
	}
	if len(got[0].UserRows) != 1 || got[0].UserRows[0].DisplayName != "BPE - Bertrand PERRIN (EXTERNE)" {
		t.Fatalf("expected trigram display name 'BPE - Bertrand PERRIN (EXTERNE)', got %+v", got[0].UserRows)
	}
}

func TestAdminProjectsReportTemplate_SummaryViewRendersSyntheticDashboard(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	tplPath := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../web/templates/admin_projects_report.html"))
	tplBytes, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read admin_projects_report template: %v", err)
	}
	funcMap := buildActivityTemplateFuncMap()
	funcMap["json"] = func(v interface{}) template.JS {
		b, _ := json.Marshal(v)
		return template.JS(b) //nolint:gosec
	}
	tmpl, err := template.New("admin_projects_report.html").Funcs(funcMap).Parse(string(tplBytes))
	if err != nil {
		t.Fatalf("parse admin_projects_report template: %v", err)
	}

	rawRows := []models.ProjectReportRow{
		{
			Project: models.Project{
				ID:             1,
				Code:           "ERP-1",
				Name:           "SAP Migration",
				TeamName:       "Core",
				Active:         true,
				StartDate:      "2026-01-01",
				EndDate:        "2026-06-30",
				InitialEndDate: "2026-03-31",
			},
			MonthTotals:     map[string]float64{"2026-05": 8},
			TotalPastDays:   4,
			TotalToDateDays: 8,
			TotalDays:       10,
			UserRows: []models.ProjectUserMonth{
				{User: models.User{ID: 1, Name: "Jonathan BECKER"}, MonthlyDays: map[string]float64{"2026-05": 8}, TotalPastDays: 4, TotalToDateDays: 8, TotalDays: 10},
			},
		},
	}

	root := models.PageData{
		T: i18n.T("fr"),
		Data: map[string]interface{}{
			"ViewMode":        "summary",
			"Rows":            rawRows,
			"ReportRowsJSON":  buildProjectsReportJSON(rawRows),
			"MonthKeys":       []string{"2026-05"},
			"CurrentMonth":    "2026-05",
			"Today":           "2026-12-01",
			"Teams":           []models.Team{{ID: 1, Name: "Core"}},
			"FilterText":      "",
			"FilterActive":    "1",
			"FilterTeam":      int64(0),
			"FilterMini":      "",
			"FilterDateFrom":  "",
			"FilterDateTo":    "",
			"ShowProjectsTab": true,
			"ShowTasksTab":    true,
		},
	}

	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "content", root); err != nil {
		t.Fatalf("execute admin_projects_report summary template: %v", err)
	}
	html := out.String()
	for _, want := range []string{
		`id="projects-report-data"`,
		`x-data="projectsSummaryReportApp()"`,
		`id="projects-filter-user"`,
		`id="projects-kpi-cards"`,
		`id="projects-summary-table"`,
		`id="projects-collaborators-summary"`,
		`onclick="exportProjectsReport()"`,
		`JBE - Jonathan BECKER`,
		`ERP-1`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("expected rendered summary template to contain %q", want)
		}
	}
}
