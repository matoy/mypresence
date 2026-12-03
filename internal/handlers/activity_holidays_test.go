package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/matoy/mypresence/internal/middleware"
	"github.com/matoy/mypresence/internal/models"
)

func weekdayDatesExcluding(year int, month time.Month, skip map[string]bool) []string {
	var dates []string
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	for d := 1; d <= last; d++ {
		t := time.Date(year, month, d, 0, 0, 0, 0, time.UTC)
		if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
			continue
		}
		ds := t.Format("2006-01-02")
		if skip[ds] {
			continue
		}
		dates = append(dates, ds)
	}
	return dates
}

func TestActivity_MultiCountryHolidaysAndImputableSemantics(t *testing.T) {
	d := newExtraTestDB(t)

	siteFR, err := d.CreateSite(models.Site{Name: "Paris HQ", CountryCode: "FR", Seats: 50})
	if err != nil {
		t.Fatalf("CreateSite FR: %v", err)
	}
	siteMA, err := d.CreateSite(models.Site{Name: "Rabat Hub", CountryCode: "MA", Seats: 20})
	if err != nil {
		t.Fatalf("CreateSite MA: %v", err)
	}

	onSiteID, err := d.CreateStatus(models.Status{Name: "On site", Color: "#22c55e", Billable: true, OnSite: true, SortOrder: 1})
	if err != nil {
		t.Fatalf("CreateStatus: %v", err)
	}

	// Nov 2026 has 21 Mon-Fri weekdays:
	// - 2026-11-11: FR-only non-imputable holiday (Armistice Day) -> FR working = 20, FR hol = 1
	// - 2026-11-06 & 2026-11-18: MA-only non-imputable holidays -> MA working = 19, MA hol = 2
	// - 2026-11-20: global imputable holiday (allow_imputed = true) -> should NOT reduce working days or add to HolidayDays
	if _, err := d.CreateHoliday("2026-11-11", "Armistice Day", false, "FR"); err != nil {
		t.Fatalf("CreateHoliday FR: %v", err)
	}
	if _, err := d.CreateHoliday("2026-11-06", "Green March", false, "MA"); err != nil {
		t.Fatalf("CreateHoliday MA1: %v", err)
	}
	if _, err := d.CreateHoliday("2026-11-18", "Independence Day", false, "MA"); err != nil {
		t.Fatalf("CreateHoliday MA2: %v", err)
	}
	if _, err := d.CreateHoliday("2026-11-20", "Solidarity Day", true, ""); err != nil {
		t.Fatalf("CreateHoliday imputable: %v", err)
	}

	uFR, err := d.CreateLocalUser("alice.fr@test.com", "Alice FR", "password1")
	if err != nil {
		t.Fatalf("CreateLocalUser FR: %v", err)
	}
	if err := d.UpdateUserSite(uFR, siteFR); err != nil {
		t.Fatalf("UpdateUserSite FR: %v", err)
	}

	uMA, err := d.CreateLocalUser("karim.ma@test.com", "Karim MA", "password1")
	if err != nil {
		t.Fatalf("CreateLocalUser MA: %v", err)
	}
	if err := d.UpdateUserSite(uMA, siteMA); err != nil {
		t.Fatalf("UpdateUserSite MA: %v", err)
	}

	teamID, err := d.CreateTeamWithDetails("Platform FR+MA", "", false, false)
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	_ = d.AddTeamMember(teamID, uFR)
	_ = d.AddTeamMember(teamID, uMA)

	// FR user declares all 19 regular days EXCEPT imputable 2026-11-20 -> NotSetDays should be 1, HolidayDays = 1
	frDeclared := weekdayDatesExcluding(2026, time.November, map[string]bool{
		"2026-11-11": true, // non-imputable FR
		"2026-11-20": true, // allow_imputed = true, left undeclared
	})
	if len(frDeclared) != 19 {
		t.Fatalf("expected 19 FR declared dates, got %d", len(frDeclared))
	}
	if err := d.SetPresences(uFR, frDeclared, onSiteID, "full"); err != nil {
		t.Fatalf("SetPresences FR: %v", err)
	}

	// MA user declares ALL 19 expected days (including allow_imputed 2026-11-20, excluding MA holidays 11-06 & 11-18)
	maDeclared := weekdayDatesExcluding(2026, time.November, map[string]bool{
		"2026-11-06": true,
		"2026-11-18": true,
	})
	if len(maDeclared) != 19 {
		t.Fatalf("expected 19 MA declared dates, got %d", len(maDeclared))
	}
	if err := d.SetPresences(uMA, maDeclared, onSiteID, "full"); err != nil {
		t.Fatalf("SetPresences MA: %v", err)
	}

	var captured map[string]interface{}
	h := &ActivityHandler{
		DB: d,
		Render: func(w http.ResponseWriter, r *http.Request, page string, data interface{}) {
			captured = data.(map[string]interface{})
		},
	}

	req := createAdminReq(t, d, http.MethodGet, "/admin/activity?year=2026&month=11&team="+strconvI64(teamID), nil)
	w := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ActivityPage)).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ActivityPage status=%d: %s", w.Code, w.Body.String())
	}

	stats := captured["Stats"].([]models.UserStats)
	if len(stats) != 2 {
		t.Fatalf("expected 2 stats rows, got %d", len(stats))
	}
	byUID := make(map[int64]models.UserStats, len(stats))
	for _, s := range stats {
		byUID[s.User.ID] = s
	}

	frStat := byUID[uFR]
	if frStat.WorkingDays != 20 || frStat.HolidayDays != 1 || !almostEqualFloat(frStat.NotSetDays, 1.0) {
		t.Errorf("unexpected FR stats: %+v", frStat)
	}
	if !strings.Contains(frStat.HolidayTooltip, "2026-11-11") || !strings.Contains(frStat.HolidayTooltip, "Armistice Day") {
		t.Errorf("unexpected FR HolidayTooltip: %q", frStat.HolidayTooltip)
	}

	maStat := byUID[uMA]
	if maStat.WorkingDays != 19 || maStat.HolidayDays != 2 || !almostEqualFloat(maStat.NotSetDays, 0.0) {
		t.Errorf("unexpected MA stats: %+v", maStat)
	}
	if !strings.Contains(maStat.HolidayTooltip, "2026-11-06") || !strings.Contains(maStat.HolidayTooltip, "2026-11-18") {
		t.Errorf("unexpected MA HolidayTooltip: %q", maStat.HolidayTooltip)
	}

	if got := captured["TotalHolidays"].(int); got != 3 {
		t.Errorf("TotalHolidays = %d, want 3", got)
	}
	if got := captured["ExecTotalHolidays"].(int); got != 3 {
		t.Errorf("ExecTotalHolidays = %d, want 3", got)
	}
	if got := captured["TotalNotSet"].(float64); !almostEqualFloat(got, 1.0) {
		t.Errorf("TotalNotSet = %v, want 1.0", got)
	}
	if got := captured["MinHolidayCount"].(int); got != 1 {
		t.Errorf("MinHolidayCount = %d, want 1", got)
	}
	if got := captured["MaxHolidayCount"].(int); got != 2 {
		t.Errorf("MaxHolidayCount = %d, want 2", got)
	}
	if got := captured["HasStatsHolidayRange"].(bool); !got {
		t.Errorf("HasStatsHolidayRange = false, want true")
	}

	userHolMap := captured["UserHolidayMap"].(map[int64]map[string]models.Holiday)
	if hol, ok := userHolMap[uFR]["2026-11-11"]; !ok || hol.Name != "Armistice Day" {
		t.Errorf("expected FR user holiday map entry for 2026-11-11, got %+v", userHolMap[uFR])
	}
	if _, ok := userHolMap[uFR]["2026-11-06"]; ok {
		t.Errorf("FR user must not receive MA holiday 2026-11-06")
	}
	if _, ok := userHolMap[uMA]["2026-11-06"]; !ok {
		t.Errorf("MA user should receive MA holiday 2026-11-06")
	}
	if _, ok := userHolMap[uMA]["2026-11-20"]; !ok {
		t.Errorf("MA user should also have imputable holiday 2026-11-20 in dateMap for tooltip display")
	}

	// Verify GET /api/activity returns working_days, holiday_days, and not_set_days
	apiReq := createAdminReq(t, d, http.MethodGet, "/api/activity?year=2026&month=11&team_id="+strconvI64(teamID), nil)
	apiW := httptest.NewRecorder()
	middleware.Auth(d, http.HandlerFunc(h.ActivityAPI)).ServeHTTP(apiW, apiReq)
	if apiW.Code != http.StatusOK {
		t.Fatalf("ActivityAPI status=%d: %s", apiW.Code, apiW.Body.String())
	}
	var apiStats []models.UserStats
	if err := json.Unmarshal(apiW.Body.Bytes(), &apiStats); err != nil {
		t.Fatalf("json.Unmarshal ActivityAPI: %v", err)
	}
	if len(apiStats) != 2 {
		t.Fatalf("expected 2 API stats rows, got %d", len(apiStats))
	}
	for _, s := range apiStats {
		if s.User.ID == uFR {
			if s.WorkingDays != 20 || s.HolidayDays != 1 || !almostEqualFloat(s.NotSetDays, 1.0) {
				t.Errorf("API FR stats mismatch: %+v", s)
			}
		} else if s.User.ID == uMA {
			if s.WorkingDays != 19 || s.HolidayDays != 2 || !almostEqualFloat(s.NotSetDays, 0.0) {
				t.Errorf("API MA stats mismatch: %+v", s)
			}
		}
	}
}
