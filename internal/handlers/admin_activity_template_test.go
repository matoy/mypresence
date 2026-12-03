package handlers

import (
	"bytes"
	"encoding/json"
	"html/template"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/matoy/mypresence/internal/i18n"
	"github.com/matoy/mypresence/internal/models"
)

func renderAdminActivityContentWithT(t *testing.T, pageData map[string]interface{}, tr map[string]string) string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	tplPath := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../web/templates/admin_activity.html"))
	tplBytes, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read admin_activity template: %v", err)
	}

	funcMap := buildActivityTemplateFuncMap()

	tmpl, err := template.New("admin_activity.html").Funcs(funcMap).Parse(string(tplBytes))
	if err != nil {
		t.Fatalf("parse admin_activity template: %v", err)
	}

	root := models.PageData{
		Data: pageData,
		T:    tr,
	}

	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "content", root); err != nil {
		t.Fatalf("execute admin_activity content template: %v", err)
	}
	return out.String()
}

func renderAdminActivityContent(t *testing.T, pageData map[string]interface{}) string {
	return renderAdminActivityContentWithT(t, pageData, map[string]string{})
}

func baseActivityPageData() map[string]interface{} {
	return map[string]interface{}{
		"Teams":    []models.Team{{ID: 1, Name: "Team A"}},
		"Statuses": []models.Status{{ID: 1, Name: "On Site", Color: "#22c55e"}},
		"Stats": []models.UserStats{{
			User:         models.User{ID: 1, Name: "Alice"},
			StatusCounts: map[int64]float64{1: 20},
			BillableDays: 20,
			OnSiteDays:   13,
		}},
		"ShowProjectActivity":   true,
		"ProjectActivityByUser": map[int64]float64{1: 100},
		"TotalProjectDeclared":  20.0,
		"SelectedTeamID":        int64(1),
		"SelectedDomainID":      int64(0),
		"IsDomainManager":       false,
		"DomainGroups":          []interface{}{},
		"ShowDailyBreakdown":    true,
		"Year":                  2026,
		"Month":                 5,
		"TotalBillable":         20.0,
		"TotalNotSet":           0.0,
		"TotalOnSite":           13.0,
		"TotalWorkingDays":      20.0,
		"WorkingDays":           22,
		"WorkingDaysExcl":       20,
		"HolidayCount":          2,
		"DayBillable":           map[string]float64{"2026-05-05": 1.0},
		"DayOnSite":             map[string]float64{"2026-05-05": 1.0},
		"StatusTotals":          map[int64]float64{1: 20},
		"PrevYear":              2026,
		"PrevMonth":             4,
		"NextYear":              2026,
		"NextMonth":             6,
		"Days": []models.DayInfo{{
			Day:       5,
			Date:      "2026-05-05",
			DayIndex:  2,
			IsWeekend: false,
			IsHoliday: false,
		}},
		"Users": []models.User{{ID: 1, Name: "Alice"}},
		"PresenceMap": map[int64]map[string]map[string]int64{
			1: {
				"2026-05-05": {"full": 1},
			},
		},
		"ShowExecSummary":        false,
		"ExecStatusTotals":       map[int64]float64{},
		"ExecTotalBillable":      0.0,
		"ExecTotalOnSite":        0.0,
		"ExecTotalNotSet":        0.0,
		"ExecTotalWorkingDays":   0.0,
		"ExecProjectActivityPct": 0.0,
		"ExecUserCount":          0,
		"YTDBillableByUser":      map[int64]float64{1: 60.0},
		"TotalYTDBillable":       60.0,
	}
}

func TestAdminActivityTemplate_RendersSummaryAndDailyTables(t *testing.T) {
	html := renderAdminActivityContent(t, baseActivityPageData())

	if !strings.Contains(html, `id="summary-table"`) {
		t.Fatal("summary table should be rendered")
	}
	if !strings.Contains(html, `id="daily-table"`) {
		t.Fatal("daily table should be rendered")
	}
}

func TestAdminActivityTemplate_RocketRule(t *testing.T) {
	data := baseActivityPageData()
	html := renderAdminActivityContent(t, data)

	if c := strings.Count(html, `title="Goal achieved"`); c != 1 {
		t.Fatalf("expected one row rocket marker, got %d", c)
	}

	stats := data["Stats"].([]models.UserStats)
	stats[0].StatusCounts[1] = 19
	data["Stats"] = stats

	html = renderAdminActivityContent(t, data)
	if c := strings.Count(html, `title="Goal achieved"`); c != 0 {
		t.Fatalf("expected no row rocket marker when rule is not met, got %d", c)
	}
}

// TestAdminActivityTemplate_CertifiedBadgeForNonAdmin covers the read-only
// seal badge shown for a certified user when the viewer is not a global admin.
func TestAdminActivityTemplate_CertifiedBadgeForNonAdmin(t *testing.T) {
	data := baseActivityPageData()
	data["Certified"] = map[int64]bool{1: true}
	data["CanDecertify"] = false

	html := renderAdminActivityContent(t, data)
	if !strings.Contains(html, "text-amber-500") {
		t.Fatal("expected certified seal badge to render")
	}
	if strings.Contains(html, `onclick="openDecertifyModal(`) {
		t.Fatal("non-admin viewer must not get a clickable decertify button")
	}
}

// TestAdminActivityTemplate_DecertifyButtonForGlobalAdmin reproduces the
// real production data shape (root PageData with a nested Data map) to catch
// regressions like referencing $.Month/$.Year instead of .Month/.Year inside
// the {{with .Data}} block, which previously crashed template execution as
// soon as a certified user's row was rendered for a global admin viewer.
func TestAdminActivityTemplate_DecertifyButtonForGlobalAdmin(t *testing.T) {
	data := baseActivityPageData()
	data["Certified"] = map[int64]bool{1: true}
	data["CanDecertify"] = true

	html := renderAdminActivityContent(t, data)
	if !strings.Contains(html, "text-amber-500") {
		t.Fatal("expected certified seal button to render")
	}
	// The decertify button uses data-* attributes to avoid inline Go template
	// interpolation inside onclick (which confuses JS linters). Verify that
	// the rendered HTML contains the correct data attributes for user/month/year.
	normalized := strings.Join(strings.Fields(html), " ")
	if !strings.Contains(normalized, `data-uid="1"`) {
		t.Fatalf("expected decertify button to have data-uid=\"1\", got: %s", html)
	}
	if !strings.Contains(normalized, `data-uname="Alice"`) {
		t.Fatalf("expected decertify button to have data-uname=\"Alice\", got: %s", html)
	}
	if !strings.Contains(normalized, `data-month="5"`) {
		t.Fatalf("expected decertify button to have data-month=\"5\", got: %s", html)
	}
	if !strings.Contains(normalized, `data-year="2026"`) {
		t.Fatalf("expected decertify button to have data-year=\"2026\", got: %s", html)
	}
	if !strings.Contains(normalized, "openDecertifyModal(this.dataset.uid") {
		t.Fatalf("expected decertify button to call openDecertifyModal via dataset, got: %s", html)
	}
}

// buildActivityTemplateFuncMap constructs the template.FuncMap used by the
// admin_activity.html template tests.
func buildActivityTemplateFuncMap() template.FuncMap {
	return template.FuncMap{
		"flagFor":     models.FlagForCountry,
		"displayName": models.FormatDisplayName,
		"fmtF": func(f float64) string {
			if f == float64(int64(f)) {
				return strconv.FormatInt(int64(f), 10)
			}
			return strconv.FormatFloat(f, 'f', 1, 64)
		},
		"percentF": func(a, b float64) int {
			if b == 0 {
				return 0
			}
			return int(a * 100 / b)
		},
		"i2f":          func(i int) float64 { return float64(i) },
		"subF":         func(a, b float64) float64 { return a - b },
		"getCountF":    func(m map[int64]float64, key int64) float64 { return m[key] },
		"getStrCountF": func(m map[string]float64, key string) float64 { return m[key] },
		"sumMapF": func(m map[int64]float64) float64 {
			total := 0.0
			for _, v := range m {
				total += v
			}
			return total
		},
		"presenceHalf": func(m map[string]map[string]int64, date, half string) int64 {
			if halves, ok := m[date]; ok {
				return halves[half]
			}
			return 0
		},
		"userDayHoliday": func(m map[int64]map[string]models.Holiday, userID int64, date string) *models.Holiday {
			if m == nil {
				return nil
			}
			byDate, ok := m[userID]
			if !ok || byDate == nil {
				return nil
			}
			hol, ok := byDate[date]
			if !ok {
				return nil
			}
			return &hol
		},
		"statusColor": func(statuses []models.Status, id int64) string {
			for _, s := range statuses {
				if s.ID == id {
					return s.Color
				}
			}
			return "#e5e7eb"
		},
		"statusName": func(statuses []models.Status, id int64) string {
			for _, s := range statuses {
				if s.ID == id {
					return s.Name
				}
			}
			return ""
		},
		"statusBillable": func(statuses []models.Status, id int64) bool {
			for _, s := range statuses {
				if s.ID == id {
					return s.Billable
				}
			}
			return false
		},
		"safeStyle": func(args ...string) template.HTMLAttr {
			if len(args) == 0 {
				return ""
			}
			if len(args) == 1 {
				return template.HTMLAttr("style=\"" + args[0] + "\"")
			}
			return template.HTMLAttr("style=\"" + args[0] + ": " + args[1] + ";\"")
		},
		"activityRocket": testActivityRocket,
	}
}

// testActivityRocket mirrors the production activityRocket template function
// with a fixed 60% on-site threshold (used in template tests).
func testActivityRocket(notSet, onSiteDays, billableDays, projectActivity float64) bool {
	if notSet > 0.001 || billableDays <= 0 {
		return false
	}
	if (onSiteDays/billableDays)*100.0 <= 60.0 {
		return false
	}
	return projectActivity >= 99.999 && projectActivity <= 100.001
}

func TestAdminActivityTemplate_ExecSummaryHiddenForNonViewer(t *testing.T) {
	data := baseActivityPageData()
	data["ShowExecSummary"] = false
	html := renderAdminActivityContent(t, data)

	if strings.Contains(html, `id="exec-summary-table"`) {
		t.Fatal("exec summary table should not be rendered for non-viewer")
	}
}

func TestAdminActivityTemplate_ExecSummaryRendered(t *testing.T) {
	data := baseActivityPageData()
	data["ShowExecSummary"] = true
	data["ExecStatusTotals"] = map[int64]float64{1: 40.0}
	data["ExecTotalBillable"] = 40.0
	data["ExecTotalOnSite"] = 27.0
	data["ExecTotalNotSet"] = 0.0
	data["ExecTotalWorkingDays"] = 40.0
	data["ExecProjectActivityPct"] = 100.0
	data["ExecUserCount"] = 2
	html := renderAdminActivityContent(t, data)

	if !strings.Contains(html, `id="exec-summary-table"`) {
		t.Fatal("exec summary table should be rendered for activity_viewer")
	}
	if strings.Count(html, `title="Goal achieved"`) < 1 {
		t.Fatal("exec summary row should show rocket when criteria met")
	}
}

func TestAdminActivityTemplate_StatusStylesAndDailyBreakdown(t *testing.T) {
	data := baseActivityPageData()
	html := renderAdminActivityContent(t, data)

	if strings.Contains(html, ":style=") {
		t.Fatalf("template should not contain Alpine :style directives, got HTML with :style: %s", html)
	}
	if !strings.Contains(html, `style="color: #22c55e;"`) {
		t.Fatal("expected status column header to have inline style with status color")
	}
	if !strings.Contains(html, `style="background-color: #22c55e;"`) {
		t.Fatal("expected status badges to have inline style background-color")
	}
	if !strings.Contains(html, `style="background-color: #22c55e; opacity: 0.8;"`) {
		t.Fatal("expected status footer total to have inline style background-color with opacity")
	}
}

func TestAdminActivityTemplate_SiteSelector(t *testing.T) {
	data := baseActivityPageData()
	data["Sites"] = []*models.Site{
		{ID: 10, Name: "Paris HQ", CountryCode: "FR"},
		{ID: 20, Name: "London Office", CountryCode: "GB"},
	}
	data["SelectedSite"] = "10"

	html := renderAdminActivityContent(t, data)

	if !strings.Contains(html, `changeActivitySite(this.value)`) {
		t.Fatal("expected changeActivitySite handler in template")
	}
	if !strings.Contains(html, `value="unassigned"`) {
		t.Fatal("expected unassigned site option in template")
	}
	if !strings.Contains(html, `value="10" selected`) {
		t.Fatal("expected site 10 to be selected in template")
	}
	if !strings.Contains(html, `Paris HQ`) {
		t.Fatal("expected site name Paris HQ in template")
	}
}

func TestAdminActivityTemplate_DomainTeamGroups(t *testing.T) {
	data := baseActivityPageData()
	data["SelectedDomainID"] = int64(10)
	data["SelectedTeamID"] = int64(0)
	data["ShowDailyBreakdown"] = false
	data["DomainTeamGroups"] = []DomainTeamGroup{
		{
			Team: models.Team{ID: 101, Name: "Frontend Team"},
			Stats: []models.UserStats{
				{
					User:         models.User{ID: 1, Name: "Alice"},
					StatusCounts: map[int64]float64{1: 20},
					BillableDays: 20,
					OnSiteDays:   15,
				},
			},
			StatusTotals:     map[int64]float64{1: 20},
			TotalBillable:    20,
			TotalOnSite:      15,
			TotalSetDays:     20,
			TotalNotSet:      0,
			TotalWorkingDays: 20,
			WorkingDaysExcl:  20,
			YTDBillable:      40,
		},
		{
			Team:             models.Team{ID: 102, Name: "Empty QA Team"},
			Stats:            nil,
			StatusTotals:     map[int64]float64{},
			TotalBillable:    0,
			TotalOnSite:      0,
			TotalSetDays:     0,
			TotalNotSet:      0,
			TotalWorkingDays: 0,
			WorkingDaysExcl:  20,
			YTDBillable:      0,
		},
	}

	html := renderAdminActivityContent(t, data)

	// Daily table must remain hidden
	if strings.Contains(html, `id="daily-table"`) {
		t.Fatal("daily table should be hidden in domain view")
	}

	// Expand/collapse all buttons should be present
	if !strings.Contains(html, "toggleAllTeamsActivity(true)") {
		t.Fatal("expected toggleAllTeamsActivity(true) button")
	}
	if !strings.Contains(html, "toggleAllTeamsActivity(false)") {
		t.Fatal("expected toggleAllTeamsActivity(false) button")
	}

	// Team header rows
	if !strings.Contains(html, "Frontend Team") {
		t.Fatal("expected Frontend Team header row")
	}
	if !strings.Contains(html, "Empty QA Team") {
		t.Fatal("expected Empty QA Team header row")
	}

	// Empty team displays 0 members badge
	if !strings.Contains(html, `0 `) {
		t.Fatal("expected 0 members badge for empty team")
	}

	// Member row should be hidden by default with team-member-row-101 hidden class
	if !strings.Contains(html, "team-member-row-101 hidden") {
		t.Fatal("expected member row to have team-member-row-101 and hidden class")
	}

	// Empty team should have a row with team-member-row-102 hidden
	if !strings.Contains(html, "team-member-row-102 hidden") {
		t.Fatal("expected empty team placeholder row to have team-member-row-102 and hidden class")
	}
}

func TestFilterActiveOrUsedStatuses(t *testing.T) {
	statuses := []models.Status{
		{ID: 1, Name: "Active with no data", Disabled: false},
		{ID: 2, Name: "Active with data", Disabled: false},
		{ID: 3, Name: "Disabled with data", Disabled: true},
		{ID: 4, Name: "Disabled with zero data", Disabled: true},
		{ID: 5, Name: "Disabled with missing entry", Disabled: true},
	}
	totals := map[int64]float64{
		1: 0,
		2: 10,
		3: 5,
		4: 0,
	}

	filtered := filterActiveOrUsedStatuses(statuses, totals)

	if len(filtered) != 3 {
		t.Fatalf("expected 3 statuses, got %d", len(filtered))
	}
	expectedIDs := []int64{1, 2, 3}
	for i, s := range filtered {
		if s.ID != expectedIDs[i] {
			t.Errorf("expected filtered[%d].ID = %d, got %d (%s)", i, expectedIDs[i], s.ID, s.Name)
		}
	}
}

func TestAdminActivityTemplate_DisabledStatusExclusion(t *testing.T) {
	allStatuses := []models.Status{
		{ID: 1, Name: "ActiveZero", Color: "#22c55e", Disabled: false},
		{ID: 2, Name: "DisabledWithData", Color: "#3b82f6", Disabled: true},
		{ID: 3, Name: "DisabledZero", Color: "#ef4444", Disabled: true},
	}
	totals := map[int64]float64{
		1: 0,
		2: 5,
		3: 0,
	}

	execStatuses := filterActiveOrUsedStatuses(allStatuses, totals)
	teamStatuses := filterActiveOrUsedStatuses(allStatuses, totals)

	data := baseActivityPageData()
	data["Statuses"] = allStatuses
	data["ExecStatuses"] = execStatuses
	data["TeamStatuses"] = teamStatuses
	data["StatusTotals"] = totals
	data["ShowExecSummary"] = true
	data["ExecStatusTotals"] = totals

	html := renderAdminActivityContent(t, data)

	// ActiveZero should be present
	if !strings.Contains(html, "ActiveZero") {
		t.Errorf("expected ActiveZero to be rendered in tables")
	}
	// DisabledWithData should be present
	if !strings.Contains(html, "DisabledWithData") {
		t.Errorf("expected DisabledWithData to be rendered in tables")
	}
	// DisabledZero should NOT be present in Exec or Team summary tables
	if strings.Contains(html, "DisabledZero") {
		t.Errorf("expected DisabledZero to be omitted from tables, but it was found in html")
	}
}

func TestAdminStatusesTemplate_EnabledColumnAndBadges(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	tplPath := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../../web/templates/admin_statuses.html"))
	tplBytes, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read admin_statuses template: %v", err)
	}

	funcMap := template.FuncMap{
		"json": func(v interface{}) template.JS {
			b, _ := json.Marshal(v)
			return template.JS(b)
		},
	}

	tmpl, err := template.New("admin_statuses.html").Funcs(funcMap).Parse(string(tplBytes))
	if err != nil {
		t.Fatalf("parse admin_statuses template: %v", err)
	}

	translations := map[string]string{
		"statuses.enabled": "Actif",
		"admin.yes":        "Oui",
		"admin.no":         "Non",
		"admin.all":        "Tous",
	}

	statuses := []models.Status{
		{ID: 1, Name: "Office", Color: "#22c55e", Disabled: false},
		{ID: 2, Name: "Archived", Color: "#ef4444", Disabled: true},
	}

	root := models.PageData{
		Data: map[string]interface{}{
			"Statuses": statuses,
		},
		T: translations,
	}

	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "content", root); err != nil {
		t.Fatalf("execute admin_statuses template: %v", err)
	}
	html := out.String()

	if !strings.Contains(html, "Actif") {
		t.Errorf("expected 'Actif' column header/filter in html")
	}
	if !strings.Contains(html, "Oui") {
		t.Errorf("expected 'Oui' badge in html")
	}
	if !strings.Contains(html, "Non") {
		t.Errorf("expected 'Non' badge in html")
	}
}

func TestAdminActivityTemplate_DisplaysTrigramPrefix(t *testing.T) {
	data := baseActivityPageData()
	user := models.User{ID: 7, Name: "Jonathan BECKER"}
	data["Stats"] = []models.UserStats{{
		User:         user,
		StatusCounts: map[int64]float64{1: 20},
		BillableDays: 20,
		OnSiteDays:   13,
	}}
	data["Users"] = []models.User{user}
	data["DomainTeamGroups"] = []DomainTeamGroup{{
		Team: models.Team{ID: 1, Name: "Team A"},
		Stats: []models.UserStats{{
			User:         user,
			StatusCounts: map[int64]float64{1: 20},
			BillableDays: 20,
			OnSiteDays:   13,
		}},
		TotalWorkingDays: 20,
		WorkingDaysExcl:  20,
		TotalOnSite:      13,
		TotalBillable:    20,
	}}

	html := renderAdminActivityContent(t, data)
	want := "JBE - Jonathan BECKER"
	if count := strings.Count(html, want); count != 2 {
		t.Errorf("expected %q in domain group and daily tables (2 occurrences), got %d", want, count)
	}

	// Single-team mode (no DomainTeamGroups)
	data["DomainTeamGroups"] = nil
	htmlSingle := renderAdminActivityContent(t, data)
	if count := strings.Count(htmlSingle, want); count != 2 {
		t.Errorf("expected %q in single-team summary and daily tables (2 occurrences), got %d", want, count)
	}
}

func TestAdminActivityTemplate_AllTeamsModeRendersDropdownAndGroups(t *testing.T) {
	data := baseActivityPageData()
	data["Teams"] = []models.Team{
		{ID: 1, Name: "Team A"},
		{ID: 2, Name: "Team B"},
	}
	data["SelectedTeamID"] = int64(0)
	data["SelectedDomainID"] = int64(0)
	data["AllTeamsMode"] = true
	data["IsRestrictedLeader"] = true
	data["ShowDailyBreakdown"] = false
	data["DomainTeamGroups"] = []DomainTeamGroup{
		{
			Team: models.Team{ID: 1, Name: "Team A"},
			Stats: []models.UserStats{{
				User:         models.User{ID: 1, Name: "Alice Dupont"},
				StatusCounts: map[int64]float64{1: 20},
				BillableDays: 20,
				OnSiteDays:   13,
			}},
			TotalWorkingDays: 20,
			WorkingDaysExcl:  20,
			TotalOnSite:      13,
			TotalBillable:    20,
		},
		{
			Team:             models.Team{ID: 2, Name: "Team B"},
			Stats:            nil,
			TotalWorkingDays: 0,
			WorkingDaysExcl:  20,
		},
	}

	html := renderAdminActivityContent(t, data)
	if !strings.Contains(html, `<option value="all" selected>`) {
		t.Errorf("expected selected 'all' option in team dropdown")
	}
	if !strings.Contains(html, `toggleAllTeamsActivity(true)`) {
		t.Errorf("expected expand-all button in AllTeamsMode")
	}
	if !strings.Contains(html, `ADU - Alice Dupont`) {
		t.Errorf("expected grouped member 'ADU - Alice Dupont' in AllTeamsMode")
	}
	if !strings.Contains(html, `team-member-row-2`) {
		t.Errorf("expected empty team B group row in AllTeamsMode")
	}
}

func TestAdminActivityTemplate_HolidayColumnOrderingKpiRangeAndDailyCells(t *testing.T) {
	data := baseActivityPageData()
	data["ShowExecSummary"] = true
	data["ExecStatusTotals"] = map[int64]float64{1: 39}
	data["ExecTotalHolidays"] = 3
	data["ExecTotalBillable"] = 39.0
	data["ExecTotalWorkingDays"] = 39.0
	data["ExecUserCount"] = 2
	data["TotalHolidays"] = 3
	data["TotalBillable"] = 39.0
	data["TotalNotSet"] = 0.0
	data["TotalWorkingDays"] = 39.0
	data["WorkingDays"] = 21
	data["WorkingDaysExcl"] = 21 // Multi-country team where no holiday covers all countries
	data["MinHolidayCount"] = 1
	data["MaxHolidayCount"] = 2
	data["HasStatsHolidayRange"] = true
	data["ProjectActivityByUser"] = map[int64]float64{1: 100, 2: 100}

	data["Stats"] = []models.UserStats{
		{
			User:           models.User{ID: 1, Name: "Alice FR", SiteCountryCode: "FR"},
			StatusCounts:   map[int64]float64{1: 20},
			BillableDays:   20,
			OnSiteDays:     15,
			WorkingDays:    20,
			HolidayDays:    1,
			NotSetDays:     0,
			HolidayTooltip: "2026-11-11 — Armistice Day",
		},
		{
			User:           models.User{ID: 2, Name: "Karim MA", SiteCountryCode: "MA"},
			StatusCounts:   map[int64]float64{1: 19},
			BillableDays:   19,
			OnSiteDays:     15,
			WorkingDays:    19,
			HolidayDays:    2,
			NotSetDays:     0,
			HolidayTooltip: "2026-11-06 — Green March\n2026-11-18 — Independence Day",
		},
	}
	data["Days"] = []models.DayInfo{
		{Day: 6, Date: "2026-11-06", DayIndex: 5, IsWeekend: false, IsHoliday: false},  // MA holiday only
		{Day: 11, Date: "2026-11-11", DayIndex: 3, IsWeekend: false, IsHoliday: false}, // FR holiday only
		{Day: 20, Date: "2026-11-20", DayIndex: 5, IsWeekend: false, IsHoliday: true, HolidayName: "Solidarity Day", HolidayAllowImputed: true},
		{Day: 23, Date: "2026-11-23", DayIndex: 1, IsWeekend: false, IsHoliday: false}, // Genuine missing day for Alice (example cell)
	}
	data["PresenceMap"] = map[int64]map[string]map[string]int64{
		1: {
			"2026-11-06": {"full": 1},
			"2026-11-20": {"full": 1}, // Declared on imputable holiday
		},
		2: {
			"2026-11-11": {"full": 1},
		},
	}
	data["UserHolidayMap"] = map[int64]map[string]models.Holiday{
		1: {
			"2026-11-11": {Date: "2026-11-11", Name: "Armistice Day", AllowImputed: false},
			"2026-11-20": {Date: "2026-11-20", Name: "Solidarity Day", AllowImputed: true},
		},
		2: {
			"2026-11-06": {Date: "2026-11-06", Name: "Green March", AllowImputed: false},
			"2026-11-18": {Date: "2026-11-18", Name: "Independence Day", AllowImputed: false},
			"2026-11-20": {Date: "2026-11-20", Name: "Solidarity Day", AllowImputed: true},
		},
	}

	tr := i18n.T("en")
	html := renderAdminActivityContentWithT(t, data, tr)

	// Verify Public holidays header sits directly before Not set in both exec and team summary tables
	execStart := strings.Index(html, `id="exec-summary-table"`)
	execEnd := strings.Index(html[execStart:], `</table>`) + execStart
	execHTML := html[execStart:execEnd]
	holIdx := strings.Index(execHTML, tr["activity.holidays_col"])
	notSetIdx := strings.Index(execHTML, tr["activity.not_set"])
	if holIdx < 0 || notSetIdx < 0 || holIdx >= notSetIdx {
		t.Fatalf("expected %q before %q in exec summary table", tr["activity.holidays_col"], tr["activity.not_set"])
	}

	sumStart := strings.Index(html, `id="summary-table"`)
	sumEnd := strings.Index(html[sumStart:], `</table>`) + sumStart
	sumHTML := html[sumStart:sumEnd]
	sHolIdx := strings.Index(sumHTML, tr["activity.holidays_col"])
	sNotSetIdx := strings.Index(sumHTML, tr["activity.not_set"])
	if sHolIdx < 0 || sNotSetIdx < 0 || sHolIdx >= sNotSetIdx {
		t.Fatalf("expected %q before %q in summary table", tr["activity.holidays_col"], tr["activity.not_set"])
	}

	// KPI multi-country range
	if !strings.Contains(html, "(1&ndash;2 "+tr["activity.holiday_p"]+")") {
		t.Errorf("expected multi-country holiday range in KPI card")
	}

	// Both Alice (20/20) and Karim (19/19) get 100% Working Rate and 🚀 despite team WorkingDaysExcl=21
	if c := strings.Count(sumHTML, `title="Goal achieved"`); c != 2 {
		t.Errorf("expected 2 rocket markers for both FR and MA users, got %d", c)
	}
	if !strings.Contains(sumHTML, `title="2026-11-11 — Armistice Day"`) {
		t.Errorf("expected holiday tooltip on FR row")
	}

	// Daily Breakdown: PH badge for FR (Armistice Day) and MA (Green March), plus presence on allow_imputed holiday
	dailyStart := strings.Index(html, `id="daily-table"`)
	dailyHTML := html[dailyStart:]
	if c := strings.Count(dailyHTML, ">"+tr["activity.holiday_abbr"]+"</span>"); c != 2 {
		t.Errorf("expected 2 PH badges (one for Alice on 11-11, one for Karim on 11-06), got %d", c)
	}
	if !strings.Contains(dailyHTML, `title="Armistice Day"`) || !strings.Contains(dailyHTML, `title="Green March"`) {
		t.Errorf("expected individual holiday titles in daily breakdown cells")
	}
	if !strings.Contains(dailyHTML, `On Site (Solidarity Day)`) {
		t.Errorf("expected declared presence on imputable holiday to include holiday name in tooltip")
	}
}


