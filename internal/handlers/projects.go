package handlers

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/matoy/mypresence/internal/config"
	"github.com/matoy/mypresence/internal/db"
	"github.com/matoy/mypresence/internal/metrics"
	"github.com/matoy/mypresence/internal/middleware"
	"github.com/matoy/mypresence/internal/models"
)

// ProjectsHandler handles all project-management pages.
type ProjectsHandler struct {
	DB               *db.DB
	Config           *config.Config
	Render           func(w http.ResponseWriter, r *http.Request, page string, data interface{})
	jiraDomainCCMiss sync.Map // string jiraKey -> time.Time negative cache
}

// ProjectsAPI returns project time-declaration data for the current user.
// GET /api/projects?year=2026&month=5
func (h *ProjectsHandler) ProjectsAPI(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	now := time.Now()

	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	month, _ := strconv.Atoi(r.URL.Query().Get("month"))
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}
	if month < 1 || month > 12 {
		metrics.ProjectOpsTotal.WithLabelValues("list", "failure").Inc()
		jsonError(w, "Invalid month", http.StatusBadRequest)
		return
	}

	projects := h.listProjectsForUser(user, year, month)

	entries, _ := h.DB.GetUserProjectEntriesForMonth(user.ID, year, month)
	billableDays, _ := h.DB.GetUserBillableDaysForMonth(user.ID, year, month)
	totalDeclared, _ := h.DB.GetUserTotalDeclaredForMonth(user.ID, year, month)
	favIDs, _ := h.DB.GetUserFavoriteProjectIDs(user.ID)
	if favIDs == nil {
		favIDs = []int64{}
	}

	entryMap := make(map[int64]float64)
	for _, e := range entries {
		entryMap[e.ProjectID] = e.Days
	}

	jsonOK(w, map[string]interface{}{
		"year":           year,
		"month":          month,
		"projects":       projects,
		"entries":        entries,
		"entry_map":      entryMap,
		"billable_days":  billableDays,
		"total_declared": totalDeclared,
		"favorites":      favIDs,
	})
	metrics.ProjectOpsTotal.WithLabelValues("list", "success").Inc()
	slog.Info("project.api.list", "user", user.Email, "year", year, "month", month, "count", len(projects))
}

// ProjectTimeAPI returns the current user's project time entries for a month.
// GET /api/project-time?year=2026&month=5
func (h *ProjectsHandler) ProjectTimeAPI(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	now := time.Now()

	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	month, _ := strconv.Atoi(r.URL.Query().Get("month"))
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}
	if month < 1 || month > 12 {
		metrics.ProjectOpsTotal.WithLabelValues("list", "failure").Inc()
		jsonError(w, "Invalid month", http.StatusBadRequest)
		return
	}

	entries, _ := h.DB.GetUserProjectEntriesForMonth(user.ID, year, month)
	billableDays, _ := h.DB.GetUserBillableDaysForMonth(user.ID, year, month)
	totalDeclared, _ := h.DB.GetUserTotalDeclaredForMonth(user.ID, year, month)

	jsonOK(w, map[string]interface{}{
		"year":           year,
		"month":          month,
		"entries":        entries,
		"billable_days":  billableDays,
		"total_declared": totalDeclared,
	})
	metrics.ProjectOpsTotal.WithLabelValues("list", "success").Inc()
	slog.Info("project.api.time", "user", user.Email, "year", year, "month", month, "entries", len(entries))
}

// ─── User: time declaration ───────────────────────────────────────────────────

// ProjectsPage renders the user-facing time-declaration page (GET /projects).
func (h *ProjectsHandler) ProjectsPage(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	now := time.Now()

	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	month, _ := strconv.Atoi(r.URL.Query().Get("month"))
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}

	if manualTeam := h.resolveManualTeam(user.ID); manualTeam != nil {
		h.renderManualProjectsPage(w, r, user, manualTeam, year, month)
		return
	}

	projects := h.listProjectsForUser(user, year, month)

	entries, _ := h.DB.GetUserProjectEntriesForMonth(user.ID, year, month)
	billableDays, _ := h.DB.GetUserBillableDaysForMonth(user.ID, year, month)
	totalDeclared, _ := h.DB.GetUserTotalDeclaredForMonth(user.ID, year, month)
	favIDs, _ := h.DB.GetUserFavoriteProjectIDs(user.ID)
	if favIDs == nil {
		favIDs = []int64{}
	}

	// Build entry map: projectID -> days
	entryMap := make(map[int64]float64)
	for _, e := range entries {
		entryMap[e.ProjectID] = e.Days
	}

	certified, _ := h.DB.IsProjectMonthCertified(user.ID, year, month)

	h.Render(w, r, "projects", map[string]interface{}{
		"Projects":      projects,
		"EntryMap":      entryMap,
		"BillableDays":  billableDays,
		"TotalDeclared": totalDeclared,
		"FavoriteIDs":   favIDs,
		"Certified":     certified,
		"Year":          year,
		"Month":         month,
		"PrevYear":      prevYM(year, month),
		"PrevMonth":     prevMonth(month),
		"NextYear":      nextYM(year, month),
		"NextMonth":     nextMonth(month),
	})
}

// SetProjectTime handles POST /api/project-time.
// Body: {"project_id": 1, "year": 2026, "month": 5, "days": 3.5}
func (h *ProjectsHandler) SetProjectTime(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)

	var req struct {
		ProjectID int64   `json:"project_id"`
		Year      int     `json:"year"`
		Month     int     `json:"month"`
		Days      float64 `json:"days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.ProjectID == 0 || req.Year == 0 || req.Month < 1 || req.Month > 12 {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Invalid parameters", http.StatusBadRequest)
		return
	}
	if req.Days < 0 {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Days must be >= 0", http.StatusBadRequest)
		return
	}
	if rejectIfProjectMonthCertified(w, h, user.ID, req.Year, req.Month) {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		return
	}

	// Verify project exists, is active and end_date not in the past relative to this month
	proj, err := h.DB.GetProject(req.ProjectID)
	if err != nil || !proj.Active {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Project not found or inactive", http.StatusBadRequest)
		return
	}
	firstDay := fmt.Sprintf("%04d-%02d-01", req.Year, req.Month)
	if proj.EndDate < firstDay {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Project ended before this month", http.StatusBadRequest)
		return
	}

	// Check assignment: only assigned users (or open projects) may declare time.
	if !user.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer) {
		assigned, aErr := h.DB.IsUserAssignedToProject(user.ID, req.ProjectID)
		if aErr != nil || !assigned {
			metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
			jsonError(w, "Not assigned to this project", http.StatusForbidden)
			return
		}
	}

	if req.Days > 0 && h.exceedsBillableCap(user.ID, req.ProjectID, req.Year, req.Month, req.Days) {
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Exceeds billable days cap", http.StatusUnprocessableEntity)
		return
	}

	if err := h.DB.SetProjectTimeEntry(user.ID, req.ProjectID, req.Year, req.Month, req.Days); err != nil {
		slog.Error("project.time.set", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("set_time", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}

	slog.Info("project.time.set", "user", user.Email, "project_id", req.ProjectID, "year", req.Year, "month", req.Month, "days", req.Days)
	h.DB.LogAdminAction(user.ID, "project", req.ProjectID, "set_time", fmt.Sprintf("year=%d month=%d days=%.1f", req.Year, req.Month, req.Days)) //nolint:errcheck
	metrics.ProjectOpsTotal.WithLabelValues("set_time", "success").Inc()
	if req.Days > 0 {
		metrics.ProjectDeclaredDaysTotal.Add(req.Days)
	}
	totalDeclared, _ := h.DB.GetUserTotalDeclaredForMonth(user.ID, req.Year, req.Month)
	billable, _ := h.DB.GetUserBillableDaysForMonth(user.ID, req.Year, req.Month)
	jsonOK(w, map[string]interface{}{"status": "ok", "total_declared": totalDeclared, "billable": billable})
}

// ─── Admin: project management ────────────────────────────────────────────────

// AdminProjectsPage renders the admin project management page (GET /admin/projects).
func (h *ProjectsHandler) AdminProjectsPage(w http.ResponseWriter, r *http.Request) {
	projects, _ := h.DB.ListProjects()
	teams, _ := h.DB.ListTeams()
	allUsers, _ := h.DB.ListUsersBasic()

	query := r.URL.Query()
	filterText := query.Get("q")
	filterActive := query.Get("active") // "1", "0", or ""
	if _, hasActive := query["active"]; !hasActive {
		filterActive = "1"
	}
	filterTeam, _ := strconv.ParseInt(query.Get("team"), 10, 64)

	filtered := make([]models.Project, 0, len(projects))
	for _, p := range projects {
		if filterText != "" && !containsCI(p.Name, filterText) && !containsCI(p.Code, filterText) {
			continue
		}
		if filterActive == "1" && !p.Active {
			continue
		}
		if filterActive == "0" && p.Active {
			continue
		}
		if filterTeam > 0 && p.TeamID != filterTeam {
			continue
		}
		filtered = append(filtered, p)
	}

	h.Render(w, r, "admin_projects", map[string]interface{}{
		"Projects":     filtered,
		"Teams":        teams,
		"AllUsers":     allUsers,
		"FilterText":   filterText,
		"FilterActive": filterActive,
		"FilterTeam":   filterTeam,
		"ProjectCount": len(filtered),
		"ProjectTotal": len(projects),
	})
}

// AdminProjectsAPI returns projects + teams for admin management.
// GET /api/admin/projects
func (h *ProjectsHandler) AdminProjectsAPI(w http.ResponseWriter, r *http.Request) {
	projects, _ := h.DB.ListProjects()
	teams, _ := h.DB.ListTeams()

	query := r.URL.Query()
	filterText := query.Get("q")
	filterActive := query.Get("active")
	if _, hasActive := query["active"]; !hasActive {
		filterActive = "1"
	}
	filterTeam, _ := strconv.ParseInt(query.Get("team"), 10, 64)

	filtered := make([]models.Project, 0, len(projects))
	for _, p := range projects {
		if filterText != "" && !containsCI(p.Name, filterText) && !containsCI(p.Code, filterText) {
			continue
		}
		if filterActive == "1" && !p.Active {
			continue
		}
		if filterActive == "0" && p.Active {
			continue
		}
		if filterTeam > 0 && p.TeamID != filterTeam {
			continue
		}
		filtered = append(filtered, p)
	}

	jsonOK(w, map[string]interface{}{
		"projects":      filtered,
		"teams":         teams,
		"filter_text":   filterText,
		"filter_active": filterActive,
		"filter_team":   filterTeam,
	})
	metrics.ProjectOpsTotal.WithLabelValues("list", "success").Inc()
	slog.Info("admin.project.api.list", "count", len(filtered), "filter_active", filterActive, "filter_team", filterTeam)
}

// CreateProject handles POST /admin/projects.
func (h *ProjectsHandler) CreateProject(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r)

	var req struct {
		Name           string `json:"name"`
		Code           string `json:"code"`
		TeamID         int64  `json:"team_id"`
		Active         bool   `json:"active"`
		MiniProject    bool   `json:"mini_project"`
		StartDate      string `json:"start_date"`
		EndDate        string `json:"end_date"`
		InitialEndDate string `json:"initial_end_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("create", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.Name == "" || req.Code == "" {
		metrics.ProjectOpsTotal.WithLabelValues("create", "failure").Inc()
		jsonError(w, "Name and code are required", http.StatusBadRequest)
		return
	}
	if req.StartDate == "" || req.EndDate == "" {
		metrics.ProjectOpsTotal.WithLabelValues("create", "failure").Inc()
		jsonError(w, "Start and end dates are required", http.StatusBadRequest)
		return
	}
	if req.StartDate > req.EndDate {
		metrics.ProjectOpsTotal.WithLabelValues("create", "failure").Inc()
		jsonError(w, "Start date must be before end date", http.StatusBadRequest)
		return
	}
	if req.InitialEndDate == "" {
		req.InitialEndDate = req.EndDate
	}

	id, err := h.DB.CreateProjectWithDetails(req.Name, req.Code, req.TeamID, req.Active, req.StartDate, req.EndDate, req.MiniProject, req.InitialEndDate)
	if err != nil {
		slog.Error("admin.project.create", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("create", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	h.DB.LogAdminAction(actor.ID, "project", id, "create", req.Code+" "+req.Name) //nolint:errcheck
	metrics.ProjectOpsTotal.WithLabelValues("create", "success").Inc()
	slog.Info("admin.project.create", "actor", actor.Email, "project_id", id, "name", req.Name)
	jsonOK(w, map[string]interface{}{"id": id, "status": "ok"})
}

// UpdateProject handles PUT /admin/projects/{id}.
func (h *ProjectsHandler) UpdateProject(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r)
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("update", "failure").Inc()
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	var req struct {
		Name           string `json:"name"`
		Code           string `json:"code"`
		TeamID         int64  `json:"team_id"`
		Active         bool   `json:"active"`
		MiniProject    bool   `json:"mini_project"`
		StartDate      string `json:"start_date"`
		EndDate        string `json:"end_date"`
		InitialEndDate string `json:"initial_end_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("update", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.Name == "" || req.Code == "" {
		metrics.ProjectOpsTotal.WithLabelValues("update", "failure").Inc()
		jsonError(w, "Name and code are required", http.StatusBadRequest)
		return
	}
	if req.StartDate > req.EndDate {
		metrics.ProjectOpsTotal.WithLabelValues("update", "failure").Inc()
		jsonError(w, "Start date must be before end date", http.StatusBadRequest)
		return
	}
	if req.InitialEndDate == "" {
		req.InitialEndDate = req.EndDate
	}

	if err := h.DB.UpdateProjectWithDetails(id, req.Name, req.Code, req.TeamID, req.Active, req.StartDate, req.EndDate, req.MiniProject, req.InitialEndDate); err != nil {
		slog.Error("admin.project.update", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("update", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	h.DB.LogAdminAction(actor.ID, "project", id, "update", req.Code+" "+req.Name) //nolint:errcheck
	metrics.ProjectOpsTotal.WithLabelValues("update", "success").Inc()
	slog.Info("admin.project.update", "actor", actor.Email, "project_id", id, "name", req.Name)
	jsonOK(w, map[string]string{"status": "ok"})
}

// ─── Projects Report ──────────────────────────────────────────────────────────

// buildMonthKeysFromRange generates sorted month keys ("YYYY-MM") covering
// [dateFrom, dateTo] (both inclusive). dateFrom and dateTo may be "YYYY-MM" or
// "YYYY-MM-DD". Returns nil on invalid or reversed input. Capped at 24 months.
func buildMonthKeysFromRange(dateFrom, dateTo string) []string {
	if len(dateFrom) < 7 || len(dateTo) < 7 {
		return nil
	}
	fromKey := dateFrom[:7]
	toKey := dateTo[:7]
	if fromKey > toKey {
		return nil
	}
	fromT, err := time.Parse("2006-01", fromKey)
	if err != nil {
		return nil
	}
	toT, err := time.Parse("2006-01", toKey)
	if err != nil {
		return nil
	}
	var keys []string
	for t := fromT; !t.After(toT) && len(keys) < 24; t = t.AddDate(0, 1, 0) {
		keys = append(keys, t.Format("2006-01"))
	}
	return keys
}

func resolveAccessibleReportTeams(database *db.DB, currentUser *models.User) ([]int64, []models.Team) {
	allTeams, _ := database.ListTeams()
	if currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer, models.RoleGlobal) {
		return nil, allTeams
	}
	ledIDs, _ := database.GetLedTeamIDs(currentUser.ID)
	idMap := make(map[int64]bool, len(ledIDs))
	for _, id := range ledIDs {
		idMap[id] = true
	}
	if userDomains, err := database.GetUserDomains(currentUser.ID); err == nil && len(userDomains) > 0 {
		domMap := make(map[int64]bool, len(userDomains))
		for _, d := range userDomains {
			domMap[d.ID] = true
		}
		for _, t := range allTeams {
			if domMap[t.DomainID] {
				idMap[t.ID] = true
			}
		}
	}
	res := make([]int64, 0, len(idMap))
	for id := range idMap {
		res = append(res, id)
	}
	return res, allTeams
}

// reportTabVisibilityFromTeams determines tab visibility from preloaded accessible team IDs and team metadata.
func reportTabVisibilityFromTeams(currentUser *models.User, accessibleIDs []int64, allTeams []models.Team) (showProjects, showTasks bool) {
	if currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer, models.RoleGlobal) {
		return true, true
	}
	if len(accessibleIDs) == 0 {
		return true, true
	}
	myTeamIDs := make(map[int64]bool, len(accessibleIDs))
	for _, id := range accessibleIDs {
		myTeamIDs[id] = true
	}
	for _, t := range allTeams {
		if !myTeamIDs[t.ID] {
			continue
		}
		if t.TimesheetsManagedManually {
			showTasks = true
		} else {
			showProjects = true
		}
	}
	if !showProjects && !showTasks {
		// Defensive fallback in case team resolution yields nothing.
		return true, true
	}
	return showProjects, showTasks
}

type projectReportJSONUser struct {
	UserID          int64              `json:"user_id"`
	UserName        string             `json:"user_name"`
	DisplayName     string             `json:"display_name"`
	MonthlyDays     map[string]float64 `json:"monthly_days"`
	TotalPastDays   float64            `json:"total_past_days"`
	TotalToDateDays float64            `json:"total_todate_days"`
	TotalDays       float64            `json:"total_days"`
}

type projectReportJSONRow struct {
	ID              int64                   `json:"id"`
	Code            string                  `json:"code"`
	Name            string                  `json:"name"`
	TeamName        string                  `json:"team_name"`
	Active          bool                    `json:"active"`
	MiniProject     bool                    `json:"mini_project"`
	StartDate       string                  `json:"start_date"`
	EndDate         string                  `json:"end_date"`
	InitialEndDate  string                  `json:"initial_end_date"`
	MonthTotals     map[string]float64      `json:"month_totals"`
	TotalPastDays   float64                 `json:"total_past_days"`
	TotalToDateDays float64                 `json:"total_todate_days"`
	TotalDays       float64                 `json:"total_days"`
	UserRows        []projectReportJSONUser `json:"user_rows"`
}

func buildProjectsReportJSON(rows []models.ProjectReportRow) []projectReportJSONRow {
	out := make([]projectReportJSONRow, 0, len(rows))
	for _, r := range rows {
		users := make([]projectReportJSONUser, 0, len(r.UserRows))
		for _, u := range r.UserRows {
			md := u.MonthlyDays
			if md == nil {
				md = map[string]float64{}
			}
			users = append(users, projectReportJSONUser{
				UserID:          u.User.ID,
				UserName:        u.User.Name,
				DisplayName:     models.FormatDisplayName(u.User.Name),
				MonthlyDays:     md,
				TotalPastDays:   u.TotalPastDays,
				TotalToDateDays: u.TotalToDateDays,
				TotalDays:       u.TotalDays,
			})
		}
		mt := r.MonthTotals
		if mt == nil {
			mt = map[string]float64{}
		}
		out = append(out, projectReportJSONRow{
			ID:              r.Project.ID,
			Code:            r.Project.Code,
			Name:            r.Project.Name,
			TeamName:        r.Project.TeamName,
			Active:          r.Project.Active,
			MiniProject:     r.Project.MiniProject,
			StartDate:       r.Project.StartDate,
			EndDate:         r.Project.EndDate,
			InitialEndDate:  r.Project.InitialEndDate,
			MonthTotals:     mt,
			TotalPastDays:   r.TotalPastDays,
			TotalToDateDays: r.TotalToDateDays,
			TotalDays:       r.TotalDays,
			UserRows:        users,
		})
	}
	return out
}

// ProjectsReportPage renders the projects report page (GET /admin/projects-report).
func (h *ProjectsHandler) ProjectsReportPage(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.GetUser(r)
	now := time.Now()

	var showProjectsTab, showTasksTab bool
	var hasPreloadedScope bool
	var teamIDFilter []int64
	var preloadedTeams []models.Team

	if currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer, models.RoleGlobal) {
		showProjectsTab, showTasksTab = true, true
	} else {
		teamIDFilter, preloadedTeams = resolveAccessibleReportTeams(h.DB, currentUser)
		showProjectsTab, showTasksTab = reportTabVisibilityFromTeams(currentUser, teamIDFilter, preloadedTeams)
		hasPreloadedScope = true
	}

	view := r.URL.Query().Get("view")
	if view == "activities" && !showTasksTab {
		view = ""
	}
	if view == "" && !showProjectsTab && showTasksTab {
		view = "activities"
	}

	if view == "activities" {
		h.renderTeamActivitiesReportPage(w, r, currentUser, showProjectsTab, showTasksTab)
		return
	}

	// Apply optional UI filters
	query := r.URL.Query()
	filterDateFrom := query.Get("date_from")
	filterDateTo := query.Get("date_to")

	// Build month keys: from date range when provided, else current + 2 previous.
	var monthKeys []string
	if filterDateFrom != "" && filterDateTo != "" {
		monthKeys = buildMonthKeysFromRange(filterDateFrom, filterDateTo)
	}
	if len(monthKeys) == 0 {
		monthKeys = make([]string, 3)
		for i := 0; i < 3; i++ {
			t := now.AddDate(0, -i, 0)
			monthKeys[2-i] = fmt.Sprintf("%04d-%02d", t.Year(), int(t.Month()))
		}
		// Clear invalid range filters so the template shows empty inputs
		filterDateFrom = ""
		filterDateTo = ""
	}

	if !hasPreloadedScope {
		teamIDFilter, preloadedTeams = resolveAccessibleReportTeams(h.DB, currentUser)
	}
	allProjects, allTeams := h.buildProjectReportRowsWithScope(teamIDFilter, preloadedTeams, monthKeys)

	filterText := query.Get("q")
	filterActive := query.Get("active") // "1", "0", or ""
	if _, hasActive := query["active"]; !hasActive {
		// Default only on first load (no active parameter in URL).
		// If active is present but empty, user explicitly selected "all".
		filterActive = "1"
	}
	filterTeam, _ := strconv.ParseInt(query.Get("team"), 10, 64)
	filterMini := query.Get("mini") // "1" (mini only), "0" (non-mini only), or "" (all)

	filtered := filterReportRows(allProjects, filterText, filterActive, filterTeam, filterMini)

	h.Render(w, r, "admin_projects_report", map[string]interface{}{
		"ViewMode":        "summary",
		"Rows":            filtered,
		"ReportRowsJSON":  buildProjectsReportJSON(filtered),
		"MonthKeys":       monthKeys,
		"CurrentMonth":    monthKeys[len(monthKeys)-1],
		"Today":           now.Format("2006-01-02"),
		"Teams":           allTeams,
		"FilterText":      filterText,
		"FilterActive":    filterActive,
		"FilterTeam":      filterTeam,
		"FilterMini":      filterMini,
		"FilterDateFrom":  filterDateFrom,
		"FilterDateTo":    filterDateTo,
		"ShowProjectsTab": showProjectsTab,
		"ShowTasksTab":    showTasksTab,
	})
	metrics.ProjectOpsTotal.WithLabelValues("report", "success").Inc()
	slog.Info("project.report.view", "user", currentUser.Email, "rows", len(filtered), "filter_active", filterActive, "filter_team", filterTeam)
}

// ProjectsReportAPI returns the projects report payload as JSON.
// GET /api/projects-report
func (h *ProjectsHandler) ProjectsReportAPI(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.GetUser(r)
	now := time.Now()

	if r.URL.Query().Get("view") == "activities" {
		h.renderTeamActivitiesReportAPI(w, r, currentUser)
		return
	}

	query := r.URL.Query()
	filterDateFrom := query.Get("date_from")
	filterDateTo := query.Get("date_to")

	var monthKeys []string
	if filterDateFrom != "" && filterDateTo != "" {
		monthKeys = buildMonthKeysFromRange(filterDateFrom, filterDateTo)
	}
	if len(monthKeys) == 0 {
		monthKeys = make([]string, 3)
		for i := 0; i < 3; i++ {
			t := now.AddDate(0, -i, 0)
			monthKeys[2-i] = fmt.Sprintf("%04d-%02d", t.Year(), int(t.Month()))
		}
		filterDateFrom = ""
		filterDateTo = ""
	}

	reportRows, allTeams := h.buildProjectReportRows(currentUser, monthKeys)

	filterText := query.Get("q")
	filterActive := query.Get("active")
	if _, hasActive := query["active"]; !hasActive {
		filterActive = "1"
	}
	filterTeam, _ := strconv.ParseInt(query.Get("team"), 10, 64)
	filterMini := query.Get("mini")

	filtered := filterReportRows(reportRows, filterText, filterActive, filterTeam, filterMini)

	jsonOK(w, map[string]interface{}{
		"rows":             filtered,
		"month_keys":       monthKeys,
		"teams":            allTeams,
		"filter_text":      filterText,
		"filter_active":    filterActive,
		"filter_team":      filterTeam,
		"filter_mini":      filterMini,
		"filter_date_from": filterDateFrom,
		"filter_date_to":   filterDateTo,
		"project_scope":    len(reportRows),
	})
	metrics.ProjectOpsTotal.WithLabelValues("report", "success").Inc()
	slog.Info("project.report.api", "user", currentUser.Email, "rows", len(filtered), "filter_active", filterActive, "filter_team", filterTeam)
}

// ToggleProjectFavoriteAPI toggles the starred state of a project for the current user.
// POST /api/project-favorite/{id}
func (h *ProjectsHandler) ToggleProjectFavoriteAPI(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	isFav, err := h.DB.ToggleProjectFavorite(user.ID, id)
	if err != nil {
		slog.Error("project.favorite.toggle", "error", err)
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]bool{"favorite": isFav})
}

// listProjectsForUser returns active projects for a given month, filtered by
// user assignment unless the user holds an admin/viewer role.
func (h *ProjectsHandler) listProjectsForUser(user *models.User, year, month int) []models.Project {
	if user.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer) {
		projects, _ := h.DB.ListActiveProjectsForMonth(year, month)
		return projects
	}
	projects, _ := h.DB.ListActiveProjectsForMonthAndUser(year, month, user.ID)
	return projects
}

// ─── Admin: project member management ────────────────────────────────────────

// GetProjectMembersAPI returns the user IDs assigned to a project.
// GET /api/admin/projects/{id}/members
func (h *ProjectsHandler) GetProjectMembersAPI(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	userIDs, err := h.DB.GetProjectMembers(id)
	if err != nil {
		slog.Error("admin.project.members.get", "error", err)
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	if userIDs == nil {
		userIDs = []int64{}
	}
	jsonOK(w, map[string]interface{}{"user_ids": userIDs})
}

// SetProjectMembersAPI replaces all members of a project.
// PUT /api/admin/projects/{id}/members
// Body: {"user_ids": [1, 2, 3]}  — empty array removes all restrictions.
func (h *ProjectsHandler) SetProjectMembersAPI(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	var req struct {
		UserIDs []int64 `json:"user_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if err := h.DB.SetProjectMembers(id, req.UserIDs); err != nil {
		slog.Error("admin.project.members.set", "error", err)
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	h.DB.LogAdminAction(actor.ID, "project", id, "set_members", fmt.Sprintf("count=%d", len(req.UserIDs))) //nolint:errcheck
	slog.Info("admin.project.members.set", "actor", actor.Email, "project_id", id, "count", len(req.UserIDs))
	jsonOK(w, map[string]string{"status": "ok"})
}

// ─── helpers ──────────────────────────────────────────────────────────────────

// exceedsBillableCap returns true when adding days for projectID would exceed the
// user's billable-days cap for the given year/month.
func (h *ProjectsHandler) exceedsBillableCap(userID, projectID int64, year, month int, days float64) bool {
	billable, _ := h.DB.GetUserBillableDaysForMonth(userID, year, month)
	entries, _ := h.DB.GetUserProjectEntriesForMonth(userID, year, month)
	var current, existing float64
	for _, e := range entries {
		current += e.Days
		if e.ProjectID == projectID {
			existing = e.Days
		}
	}
	return current-existing+days > billable+0.001 // small tolerance for float
}

// buildProjectReportRows loads and assembles the report rows for the given user
// and set of month keys, restricting to the user's teams when they lack admin/viewer role.
func (h *ProjectsHandler) buildProjectReportRows(currentUser *models.User, monthKeys []string) ([]models.ProjectReportRow, []models.Team) {
	teamIDFilter, allTeams := resolveAccessibleReportTeams(h.DB, currentUser)
	return h.buildProjectReportRowsWithScope(teamIDFilter, allTeams, monthKeys)
}

func (h *ProjectsHandler) buildProjectReportRowsWithScope(teamIDFilter []int64, allTeams []models.Team, monthKeys []string) ([]models.ProjectReportRow, []models.Team) {
	allProjects, _ := h.DB.ListProjectsByTeams(teamIDFilter)
	allUsers, _ := h.DB.ListUsersBasic()
	userMap := make(map[int64]models.User, len(allUsers))
	for _, u := range allUsers {
		userMap[u.ID] = u
	}
	reportRows, _ := h.DB.BuildProjectsReport(allProjects, monthKeys, userMap)
	enrichReportTotals(reportRows, monthKeys)
	return reportRows, allTeams
}

// filterReportRows applies text/active/team/mini-project filters to a slice of report rows.
func filterReportRows(rows []models.ProjectReportRow, filterText, filterActive string, filterTeam int64, filterMini string) []models.ProjectReportRow {
	filtered := make([]models.ProjectReportRow, 0, len(rows))
	for _, row := range rows {
		if filterText != "" && !containsCI(row.Project.Name, filterText) && !containsCI(row.Project.Code, filterText) {
			continue
		}
		if filterActive == "1" && !row.Project.Active {
			continue
		}
		if filterActive == "0" && row.Project.Active {
			continue
		}
		if filterTeam > 0 && row.Project.TeamID != filterTeam {
			continue
		}
		if filterMini == "1" && !row.Project.MiniProject {
			continue
		}
		if filterMini == "0" && row.Project.MiniProject {
			continue
		}
		filtered = append(filtered, row)
	}
	return filtered
}

// enrichReportTotals computes TotalPastDays and TotalToDateDays on each row/userrow.
// monthKeys is sorted ascending; currentMonthKey is monthKeys[len-1].
func enrichReportTotals(rows []models.ProjectReportRow, monthKeys []string) {
	currentMonthKey := monthKeys[len(monthKeys)-1]
	for ri := range rows {
		row := &rows[ri]
		var rowPast, rowToDate float64
		for ui := range row.UserRows {
			ur := &row.UserRows[ui]
			var past, toDate float64
			for _, mk := range monthKeys {
				v := ur.MonthlyDays[mk]
				toDate += v
				if mk < currentMonthKey {
					past += v
				}
			}
			ur.TotalPastDays = past
			ur.TotalToDateDays = toDate
			rowPast += past
			rowToDate += toDate
		}
		row.TotalPastDays = rowPast
		row.TotalToDateDays = rowToDate
	}
}

func prevMonth(month int) int {
	m := month - 1
	if m < 1 {
		return 12
	}
	return m
}
func prevYM(year, month int) int {
	if month == 1 {
		return year - 1
	}
	return year
}
func nextMonth(month int) int {
	m := month + 1
	if m > 12 {
		return 1
	}
	return m
}
func nextYM(year, month int) int {
	if month == 12 {
		return year + 1
	}
	return year
}
func containsCI(s, sub string) bool {
	sl := len(sub)
	if sl == 0 {
		return true
	}
	lowerS := toLower(s)
	lowerSub := toLower(sub)
	return len(lowerS) >= sl && (func() bool {
		for i := 0; i <= len(lowerS)-sl; i++ {
			if lowerS[i:i+sl] == lowerSub {
				return true
			}
		}
		return false
	})()
}
func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
