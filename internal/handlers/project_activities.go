package handlers

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matoy/mypresence/internal/jira"
	"github.com/matoy/mypresence/internal/metrics"
	"github.com/matoy/mypresence/internal/middleware"
	"github.com/matoy/mypresence/internal/models"
)

// activityTolerance absorbs floating-point rounding when comparing declared
// percentages against a day's billable weight.
const activityTolerance = 0.001

// dayThreshold returns the percentage a day's activities must reach to be
// considered complete: 100% for a full billable day, 50% for a half day.
func dayThreshold(weight float64) float64 { return weight * 100.0 }

// isDateComplete reports whether the sum of a day's activity percentages
// reaches its billable weight threshold.
func isDateComplete(sumPct, weight float64) bool {
	return weight > 0 && sumPct >= dayThreshold(weight)-activityTolerance
}

// resolveManualTeam returns the team that governs "Timesheets managed
// manually" mode for the given user, or nil if none of their teams has it
// enabled. If several of the user's teams have it enabled, the first one by
// name is used and a warning is logged.
func (h *ProjectsHandler) resolveManualTeam(userID int64) *models.Team {
	teams, err := h.DB.GetUserTeams(userID)
	if err != nil || len(teams) == 0 {
		return nil
	}
	var manual []models.Team
	for _, t := range teams {
		if t.TimesheetsManagedManually {
			manual = append(manual, t)
		}
	}
	if len(manual) == 0 {
		return nil
	}
	sort.Slice(manual, func(i, j int) bool { return manual[i].Name < manual[j].Name })
	if len(manual) > 1 {
		slog.Warn("user belongs to several manual-timesheet teams; using the first by name",
			"user_id", userID, "chosen_team", manual[0].Name, "team_count", len(manual))
	}
	chosen := manual[0]
	return &chosen
}

// renderManualProjectsPage renders /projects in "Timesheets managed manually"
// mode: a vertical list of days for the month in reverse chronological order,
// where billable days allow declaring activities whose percentages sum to the day's billable weight.
func (h *ProjectsHandler) renderManualProjectsPage(w http.ResponseWriter, r *http.Request, user *models.User, team *models.Team, year, month int) {
	weights, err := h.DB.GetUserBillableDatesForMonth(user.ID, year, month)
	if err != nil {
		weights = map[string]float64{}
	}
	activities, _ := h.DB.ListUserActivitiesForMonth(user.ID, year, month)

	activitiesByDate := make(map[string][]models.ProjectActivity)
	for _, a := range activities {
		activitiesByDate[a.Date] = append(activitiesByDate[a.Date], a)
	}

	daysInMonth := getDaysInMonth(year, month)
	dates := make([]string, 0, len(daysInMonth))
	var billable, declared float64
	for i := len(daysInMonth) - 1; i >= 0; i-- {
		d := daysInMonth[i].Date
		dates = append(dates, d)
		weight, ok := weights[d]
		if !ok {
			weights[d] = 0
		}
		if weight <= 0 {
			continue
		}
		billable += weight
		var sum float64
		for _, a := range activitiesByDate[d] {
			sum += a.Percentage
		}
		if isDateComplete(sum, weight) {
			declared += weight
		}
	}

	jiraEnabled := h.Config != nil && h.Config.JiraEnabled && team.JiraSpaceKey != ""
	requireComment := team.RequireActivityComment

	certified, _ := h.DB.IsProjectMonthCertified(user.ID, year, month)

	h.Render(w, r, "projects", map[string]interface{}{
		"ManualMode":       true,
		"ManualDates":      dates,
		"ManualWeights":    weights,
		"ManualActivities": activitiesByDate,
		"JiraEnabled":      jiraEnabled,
		"RequireComment":   requireComment,
		"BillableDays":     billable,
		"TotalDeclared":    declared,
		"Certified":        certified,
		"Year":             year,
		"Month":            month,
		"PrevYear":         prevYM(year, month),
		"PrevMonth":        prevMonth(month),
		"NextYear":         nextYM(year, month),
		"NextMonth":        nextMonth(month),
	})
}

// ListProjectActivitiesAPI returns the current user's activity declarations
// for a month. GET /api/project-activities?year=2026&month=5
func (h *ProjectsHandler) ListProjectActivitiesAPI(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	month, _ := strconv.Atoi(r.URL.Query().Get("month"))
	if year == 0 || month < 1 || month > 12 {
		jsonError(w, "Invalid month", http.StatusBadRequest)
		return
	}
	activities, err := h.DB.ListUserActivitiesForMonth(user.ID, year, month)
	if err != nil {
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	if activities == nil {
		activities = []models.ProjectActivity{}
	}
	jsonOK(w, map[string]interface{}{"activities": activities})
}

// validateActivityRequest checks that an activity declaration is well-formed
// and does not exceed the day's billable allocation.
func (h *ProjectsHandler) validateActivityRequest(userID int64, date, activityType, jiraKey, comment string, percentage float64, excludeID int64) error {
	if date == "" {
		return fmt.Errorf("date is required")
	}
	switch activityType {
	case models.ActivityTypeJira, models.ActivityTypeServiceNow, models.ActivityTypeOther:
	default:
		return fmt.Errorf("invalid activity type")
	}
	if activityType == models.ActivityTypeJira && strings.TrimSpace(jiraKey) == "" {
		return fmt.Errorf("a Jira ticket is required")
	}
	if activityType != models.ActivityTypeJira {
		if team := h.resolveManualTeam(userID); team != nil && team.RequireActivityComment {
			if strings.TrimSpace(comment) == "" {
				return fmt.Errorf("comment is required")
			}
		}
	}
	if percentage <= 0 || percentage > 100 {
		return fmt.Errorf("percentage must be between 0 and 100")
	}
	weight, err := h.DB.GetUserBillableWeightForDate(userID, date)
	if err != nil {
		return fmt.Errorf("server error")
	}
	if weight <= 0 {
		return fmt.Errorf("this date is not a billable day")
	}
	existing, err := h.DB.GetUserActivitiesTotalForDate(userID, date, excludeID)
	if err != nil {
		return fmt.Errorf("server error")
	}
	if existing+percentage > dayThreshold(weight)+activityTolerance {
		return fmt.Errorf("exceeds this day's allocation (max %.0f%%)", dayThreshold(weight))
	}
	return nil
}

type activityRequestBody struct {
	Date          string  `json:"date"`
	ActivityType  string  `json:"activity_type"`
	JiraKey       string  `json:"jira_key"`
	JiraTitle     string  `json:"jira_title"`
	JiraDomainCC  string  `json:"jira_domain_cc"`
	JiraIssueType string  `json:"jira_issue_type"`
	JiraEpicKey   string  `json:"jira_epic_key"`
	JiraEpicTitle string  `json:"jira_epic_title"`
	Comment       string  `json:"comment"`
	Percentage    float64 `json:"percentage"`
}

// CreateProjectActivity handles POST /api/project-activities.
func (h *ProjectsHandler) CreateProjectActivity(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)

	var req activityRequestBody
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_create", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if err := h.validateActivityRequest(user.ID, req.Date, req.ActivityType, req.JiraKey, req.Comment, req.Percentage, 0); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_create", "failure").Inc()
		jsonError(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if year, month, err := yearMonthFromDate(req.Date); err == nil && rejectIfProjectMonthCertified(w, h, user.ID, year, month) {
		metrics.ProjectOpsTotal.WithLabelValues("activity_create", "failure").Inc()
	}

	jiraKey := req.JiraKey
	jiraTitle := req.JiraTitle
	jiraDomainCC := req.JiraDomainCC
	jiraIssueType := req.JiraIssueType
	jiraEpicKey := req.JiraEpicKey
	jiraEpicTitle := req.JiraEpicTitle
	if req.ActivityType != models.ActivityTypeJira {
		jiraKey = ""
		jiraTitle = ""
		jiraDomainCC = ""
		jiraIssueType = ""
		jiraEpicKey = ""
		jiraEpicTitle = ""
	}
	id, err := h.DB.CreateProjectActivityWithFullMetadata(user.ID, req.Date, req.ActivityType, jiraKey, jiraTitle, jiraDomainCC, jiraIssueType, jiraEpicKey, jiraEpicTitle, req.Comment, req.Percentage)
	if err != nil {
		slog.Error("project.activity.create", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("activity_create", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	metrics.ProjectOpsTotal.WithLabelValues("activity_create", "success").Inc()
	metrics.ProjectActivityDeclarationsTotal.WithLabelValues(req.ActivityType, "create").Inc()
	slog.Info("project.activity.create", "user", user.Email, "date", req.Date, "type", req.ActivityType, "percentage", req.Percentage)
	jsonOK(w, map[string]interface{}{"id": id, "status": "ok"})
}

// UpdateProjectActivity handles PUT /api/project-activities/{id}.
func (h *ProjectsHandler) UpdateProjectActivity(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	existing, err := h.DB.GetProjectActivity(id)
	if err != nil {
		jsonError(w, "Activity not found", http.StatusNotFound)
		return
	}
	if existing.UserID != user.ID {
		metrics.ProjectOpsTotal.WithLabelValues("activity_update", "failure").Inc()
		jsonError(w, "Access denied", http.StatusForbidden)
		return
	}

	var req activityRequestBody
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_update", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if err := h.validateActivityRequest(user.ID, existing.Date, req.ActivityType, req.JiraKey, req.Comment, req.Percentage, id); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_update", "failure").Inc()
		jsonError(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if year, month, err := yearMonthFromDate(existing.Date); err == nil && rejectIfProjectMonthCertified(w, h, user.ID, year, month) {
		metrics.ProjectOpsTotal.WithLabelValues("activity_update", "failure").Inc()
		return
	}

	jiraKey := req.JiraKey
	jiraTitle := req.JiraTitle
	jiraDomainCC := req.JiraDomainCC
	jiraIssueType := req.JiraIssueType
	jiraEpicKey := req.JiraEpicKey
	jiraEpicTitle := req.JiraEpicTitle
	if req.ActivityType != models.ActivityTypeJira {
		jiraKey = ""
		jiraTitle = ""
		jiraDomainCC = ""
		jiraIssueType = ""
		jiraEpicKey = ""
		jiraEpicTitle = ""
	}
	if err := h.DB.UpdateProjectActivityWithFullMetadata(id, req.ActivityType, jiraKey, jiraTitle, jiraDomainCC, jiraIssueType, jiraEpicKey, jiraEpicTitle, req.Comment, req.Percentage); err != nil {
		slog.Error("project.activity.update", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("activity_update", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	metrics.ProjectOpsTotal.WithLabelValues("activity_update", "success").Inc()
	metrics.ProjectActivityDeclarationsTotal.WithLabelValues(req.ActivityType, "update").Inc()
	slog.Info("project.activity.update", "user", user.Email, "activity_id", id)
	jsonOK(w, map[string]string{"status": "ok"})
}

type dayActivitiesRequestBody struct {
	Date       string                `json:"date"`
	Activities []activityRequestBody `json:"activities"`
}

// SetDayActivities handles POST /api/project-activities/day.
func (h *ProjectsHandler) SetDayActivities(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)

	var req dayActivitiesRequestBody
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if req.Date == "" {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, "date is required", http.StatusUnprocessableEntity)
		return
	}
	if year, month, err := yearMonthFromDate(req.Date); err == nil && rejectIfProjectMonthCertified(w, h, user.ID, year, month) {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		return
	}

	weight, err := h.DB.GetUserBillableWeightForDate(user.ID, req.Date)
	if err != nil {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	if weight <= 0 && len(req.Activities) > 0 {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, "this date is not a billable day", http.StatusUnprocessableEntity)
		return
	}

	team := h.resolveManualTeam(user.ID)

	var totalPct float64
	var toCreate []models.ProjectActivity
	for _, a := range req.Activities {
		switch a.ActivityType {
		case models.ActivityTypeJira, models.ActivityTypeServiceNow, models.ActivityTypeOther:
		default:
			metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
			jsonError(w, "invalid activity type", http.StatusUnprocessableEntity)
			return
		}
		if a.ActivityType == models.ActivityTypeJira && strings.TrimSpace(a.JiraKey) == "" {
			metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
			jsonError(w, "a Jira ticket is required", http.StatusUnprocessableEntity)
			return
		}
		if a.ActivityType != models.ActivityTypeJira && team != nil && team.RequireActivityComment && strings.TrimSpace(a.Comment) == "" {
			metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
			jsonError(w, "comment is required", http.StatusUnprocessableEntity)
			return
		}
		if a.Percentage <= 0 || a.Percentage > 100 {
			metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
			jsonError(w, "percentage must be between 0 and 100", http.StatusUnprocessableEntity)
			return
		}
		totalPct += a.Percentage
		jiraKey := a.JiraKey
		jiraTitle := a.JiraTitle
		jiraDomainCC := a.JiraDomainCC
		jiraIssueType := a.JiraIssueType
		jiraEpicKey := a.JiraEpicKey
		jiraEpicTitle := a.JiraEpicTitle
		if a.ActivityType != models.ActivityTypeJira {
			jiraKey = ""
			jiraTitle = ""
			jiraDomainCC = ""
			jiraIssueType = ""
			jiraEpicKey = ""
			jiraEpicTitle = ""
		}
		toCreate = append(toCreate, models.ProjectActivity{
			UserID:        user.ID,
			Date:          req.Date,
			ActivityType:  a.ActivityType,
			JiraKey:       jiraKey,
			JiraTitle:     jiraTitle,
			JiraDomainCC:  jiraDomainCC,
			JiraIssueType: jiraIssueType,
			JiraEpicKey:   jiraEpicKey,
			JiraEpicTitle: jiraEpicTitle,
			Comment:       a.Comment,
			Percentage:    a.Percentage,
		})
	}

	if weight > 0 && totalPct > dayThreshold(weight)+activityTolerance {
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, fmt.Sprintf("exceeds this day's allocation (max %.0f%%)", dayThreshold(weight)), http.StatusUnprocessableEntity)
		return
	}

	created, err := h.DB.SetUserDayActivities(user.ID, req.Date, toCreate)
	if err != nil {
		slog.Error("project.activity.day_save", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	if created == nil {
		created = []models.ProjectActivity{}
	}

	metrics.ProjectOpsTotal.WithLabelValues("activity_day_save", "success").Inc()
	for _, a := range created {
		metrics.ProjectActivityDeclarationsTotal.WithLabelValues(a.ActivityType, "create").Inc()
	}
	slog.Info("project.activity.day_save", "user", user.Email, "date", req.Date, "count", len(created))
	jsonOK(w, map[string]interface{}{"status": "ok", "activities": created})
}

// DeleteProjectActivity handles DELETE /api/project-activities/{id}.
func (h *ProjectsHandler) DeleteProjectActivity(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		jsonError(w, "Invalid ID", http.StatusBadRequest)
		return
	}
	existing, err := h.DB.GetProjectActivity(id)
	if err != nil {
		jsonError(w, "Activity not found", http.StatusNotFound)
		return
	}
	if existing.UserID != user.ID {
		metrics.ProjectOpsTotal.WithLabelValues("activity_delete", "failure").Inc()
		jsonError(w, "Access denied", http.StatusForbidden)
		return
	}
	if year, month, err := yearMonthFromDate(existing.Date); err == nil && rejectIfProjectMonthCertified(w, h, user.ID, year, month) {
		metrics.ProjectOpsTotal.WithLabelValues("activity_delete", "failure").Inc()
		return
	}
	if err := h.DB.DeleteProjectActivity(id); err != nil {
		slog.Error("project.activity.delete", "error", err)
		metrics.ProjectOpsTotal.WithLabelValues("activity_delete", "failure").Inc()
		jsonError(w, "Server error", http.StatusInternalServerError)
		return
	}
	metrics.ProjectOpsTotal.WithLabelValues("activity_delete", "success").Inc()
	metrics.ProjectActivityDeclarationsTotal.WithLabelValues(existing.ActivityType, "delete").Inc()
	slog.Info("project.activity.delete", "user", user.Email, "activity_id", id)
	jsonOK(w, map[string]string{"status": "ok"})
}

// ListJiraTicketsAPI returns Jira tickets (all Epics and other tickets updated in the
// last 30 days) for the current user's manual-timesheet team. GET /api/project-activities/jira-tickets
func (h *ProjectsHandler) ListJiraTicketsAPI(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)

	empty := map[string]interface{}{"tickets": []models.JiraTicket{}}
	if h.Config == nil || !h.Config.JiraEnabled {
		jsonOK(w, empty)
		return
	}
	team := h.resolveManualTeam(user.ID)
	if team == nil || team.JiraSpaceKey == "" {
		jsonOK(w, empty)
		return
	}

	client := jira.NewClient(h.Config.JiraBaseURL, h.Config.JiraEmail, h.Config.JiraCloudID, h.Config.JiraToken)
	tickets, err := client.SearchRecentTickets(team.JiraSpaceKey)
	if err != nil {
		slog.Error("jira.search_tickets", "error", err, "team", team.Name)
		jsonError(w, "Failed to fetch Jira tickets", http.StatusBadGateway)
		return
	}
	if tickets == nil {
		tickets = []models.JiraTicket{}
	}
	jsonOK(w, map[string]interface{}{"tickets": tickets})
}

func (h *ProjectsHandler) activitiesForMembersRange(members []models.TeamMember, startDate, endDate string) ([]models.ProjectActivity, error) {
	if len(members) == 0 {
		return nil, nil
	}
	userIDs := make([]int64, len(members))
	nameByID := make(map[int64]string, len(members))
	for i, m := range members {
		userIDs[i] = m.ID
		nameByID[m.ID] = m.Name
	}
	byUser, err := h.DB.GetActivitiesForUsersRange(userIDs, startDate, endDate)
	if err != nil {
		return nil, err
	}
	var activities []models.ProjectActivity
	for _, list := range byUser {
		for _, a := range list {
			a.UserName = nameByID[a.UserID]
			activities = append(activities, a)
		}
	}
	sort.Slice(activities, func(i, j int) bool {
		if activities[i].UserName != activities[j].UserName {
			return activities[i].UserName < activities[j].UserName
		}
		if activities[i].Date != activities[j].Date {
			return activities[i].Date < activities[j].Date
		}
		return activities[i].ID < activities[j].ID
	})
	return activities, nil
}

func (h *ProjectsHandler) activitiesForMembersMonth(members []models.TeamMember, year, month int) ([]models.ProjectActivity, error) {
	startDate := fmt.Sprintf("%04d-%02d-01", year, month)
	lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
	return h.activitiesForMembersRange(members, startDate, lastDay.Format("2006-01-02"))
}

// teamActivitiesForRange loads and enriches all project activities for the
// members of a team within [startDate, endDate], sorted by user name then date.
func (h *ProjectsHandler) teamActivitiesForRange(teamID int64, startDate, endDate string) ([]models.ProjectActivity, error) {
	members, err := h.DB.GetAllTeamMembers(teamID)
	if err != nil {
		return nil, err
	}
	return h.activitiesForMembersRange(members, startDate, endDate)
}

// teamActivitiesForMonth loads and enriches all project activities for the
// members of a team for a given month, sorted by user name then date.
func (h *ProjectsHandler) teamActivitiesForMonth(teamID int64, year, month int) ([]models.ProjectActivity, error) {
	members, err := h.DB.GetAllTeamMembers(teamID)
	if err != nil {
		return nil, err
	}
	return h.activitiesForMembersMonth(members, year, month)
}

// manualTeamsForUser returns the teams with manual timesheets enabled that are
// visible to the given user: all such teams for projects_manager/projects_viewer,
// only their own team(s) for a team_leader.
func manualTeamsForUser(allTeams []models.Team, myTeamIDs map[int64]bool) []models.Team {
	var result []models.Team
	for _, t := range allTeams {
		if !t.TimesheetsManagedManually {
			continue
		}
		if myTeamIDs != nil && !myTeamIDs[t.ID] {
			continue
		}
		result = append(result, t)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// accessibleManualTeams returns the manual-timesheet teams visible to currentUser.
func (h *ProjectsHandler) accessibleManualTeams(currentUser *models.User) []models.Team {
	allTeams, err := h.DB.ListTeams()
	if err != nil {
		return nil
	}
	if currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer, models.RoleGlobal) {
		return manualTeamsForUser(allTeams, nil)
	}
	ids, _ := h.DB.GetLedTeamIDs(currentUser.ID)
	myTeamIDs := make(map[int64]bool, len(ids))
	for _, id := range ids {
		myTeamIDs[id] = true
	}
	// Domain managers additionally see the manual teams within domains they manage.
	myDomains, _ := h.DB.GetUserDomains(currentUser.ID)
	if len(myDomains) > 0 {
		domainIDs := map[int64]bool{}
		for _, dm := range myDomains {
			domainIDs[dm.ID] = true
		}
		for _, t := range allTeams {
			if domainIDs[t.DomainID] {
				myTeamIDs[t.ID] = true
			}
		}
	}
	return manualTeamsForUser(allTeams, myTeamIDs)
}

// domainTeamsByID returns the teams of the domain group matching domainID.
func domainTeamsByID(groups []domainGroupView, domainID int64) []models.Team {
	for _, g := range groups {
		if g.Domain.ID == domainID {
			return g.Teams
		}
	}
	return nil
}

// teamsActivitiesForRange loads and merges the project activities of every team
// in the given slice within [startDate, endDate], sorted by user name then date.
func (h *ProjectsHandler) teamsActivitiesForRange(teams []models.Team, startDate, endDate string) []models.ProjectActivity {
	if len(teams) == 0 {
		return nil
	}
	teamIDs := make([]int64, len(teams))
	for i, t := range teams {
		teamIDs[i] = t.ID
	}
	members, err := h.DB.GetAllTeamMembersByTeams(teamIDs)
	if err != nil {
		return nil
	}
	all, err := h.activitiesForMembersRange(members, startDate, endDate)
	if err != nil {
		return nil
	}
	return all
}

// activitiesReportParams bundles the resolved query parameters and access
// scope for the team-activities report view.
type activitiesReportParams struct {
	Teams              []models.Team
	TeamID             int64
	DomainID           int64
	AllTeamsMode       bool
	IsRestrictedLeader bool
	DomainGroups       []domainGroupView
	ExtraLedTeams      []models.Team
	Year, Month        int
	StartDate, EndDate string
	IsRange            bool
	PeriodStartDay     int
	PeriodStartMonth   int
	PeriodStartYear    int
	PeriodEndDay       int
	PeriodEndMonth     int
	PeriodEndYear      int
	PrevDateFrom       string
	PrevDateTo         string
	NextDateFrom       string
	NextDateTo         string
	PrevYear           int
	PrevMonth          int
	NextYear           int
	NextMonth          int
}

// resolveActivitiesReportParams parses year/month/date_from/date_to/team/domain
// query params for the team-activities report view, restricting access to what
// the user can see.
func (h *ProjectsHandler) resolveActivitiesReportParams(r *http.Request, currentUser *models.User) activitiesReportParams {
	now := time.Now()
	query := r.URL.Query()
	year, _ := strconv.Atoi(query.Get("year"))
	month, _ := strconv.Atoi(query.Get("month"))
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}

	teams := h.accessibleManualTeams(currentUser)
	myDomains, teamsByDomain := domainsAccessForUser(h.DB, currentUser, teams)
	var domainGroups []domainGroupView
	for _, dm := range myDomains {
		domainGroups = append(domainGroups, domainGroupView{Domain: dm, Teams: teamsByDomain[dm.ID]})
	}

	var extraLedTeams []models.Team
	if len(myDomains) > 0 && len(teams) > 0 {
		inDomain := make(map[int64]bool)
		for _, ts := range teamsByDomain {
			for _, t := range ts {
				inDomain[t.ID] = true
			}
		}
		for _, t := range teams {
			if !inDomain[t.ID] {
				extraLedTeams = append(extraLedTeams, t)
			}
		}
	}

	isRestrictedLeader := !currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer, models.RoleGlobal)

	// projects_manager/projects_viewer users who don't manage a domain default
	// to their own first manual team rather than an arbitrary one.
	var preferredTeamID int64
	if len(myDomains) == 0 && currentUser.HasAnyRole(models.RoleProjectsManager, models.RoleProjectsViewer) {
		if myOwnTeams, err := h.DB.GetUserTeams(currentUser.ID); err == nil {
			teamSet := make(map[int64]bool, len(teams))
			for _, t := range teams {
				teamSet[t.ID] = true
			}
			for _, t := range myOwnTeams {
				if teamSet[t.ID] {
					preferredTeamID = t.ID
					break
				}
			}
		}
	}

	domainID, _ := strconv.ParseInt(query.Get("domain"), 10, 64)
	validDomain := false
	for _, dm := range myDomains {
		if dm.ID == domainID {
			validDomain = true
			break
		}
	}
	if !validDomain {
		domainID = 0
	}
	rawTeam := strings.TrimSpace(query.Get("team"))
	// When neither team nor domain was explicitly requested, a domain
	// manager defaults to the aggregated view of their first managed domain
	// rather than an arbitrary team, which may show no data at all.
	if domainID == 0 && rawTeam == "" && query.Get("domain") == "" && len(myDomains) > 0 {
		domainID = myDomains[0].ID
	}

	var teamID int64
	var allTeamsMode bool
	if domainID == 0 {
		if (rawTeam == "all" || (rawTeam == "" && isRestrictedLeader && preferredTeamID == 0)) && len(teams) > 1 {
			allTeamsMode = true
		} else {
			if rawTeam != "all" {
				teamID, _ = strconv.ParseInt(rawTeam, 10, 64)
			}
			allowed := teamID == 0
			for _, t := range teams {
				if t.ID == teamID {
					allowed = true
					break
				}
			}
			if !allowed {
				teamID = 0
			}
			if teamID == 0 && preferredTeamID > 0 {
				teamID = preferredTeamID
			}
			if teamID == 0 && len(teams) > 0 {
				teamID = teams[0].ID
			}
		}
	}

	startDate, endDate, _, isRange := parseActivityDateRange(query.Get("date_from"), query.Get("date_to"))
	var periodStartDay, periodStartMonth, periodStartYear int
	var periodEndDay, periodEndMonth, periodEndYear int
	var prevDateFrom, prevDateTo, nextDateFrom, nextDateTo string
	if isRange {
		startT, _ := time.Parse("2006-01-02", startDate)
		endT, _ := time.Parse("2006-01-02", endDate)
		periodStartDay, periodStartMonth, periodStartYear = startT.Day(), int(startT.Month()), startT.Year()
		periodEndDay, periodEndMonth, periodEndYear = endT.Day(), int(endT.Month()), endT.Year()
		year = periodStartYear
		month = periodStartMonth
		spanDays := int(endT.Sub(startT).Hours()/24) + 1
		prevDateFrom = startT.AddDate(0, 0, -spanDays).Format("2006-01-02")
		prevDateTo = endT.AddDate(0, 0, -spanDays).Format("2006-01-02")
		nextDateFrom = startT.AddDate(0, 0, spanDays).Format("2006-01-02")
		nextDateTo = endT.AddDate(0, 0, spanDays).Format("2006-01-02")
	} else {
		startDate = fmt.Sprintf("%04d-%02d-01", year, month)
		lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
		endDate = lastDay.Format("2006-01-02")
		periodStartDay, periodStartMonth, periodStartYear = 1, month, year
		periodEndDay, periodEndMonth, periodEndYear = lastDay.Day(), month, year
	}

	return activitiesReportParams{
		Teams: teams, TeamID: teamID, DomainID: domainID,
		AllTeamsMode: allTeamsMode, IsRestrictedLeader: isRestrictedLeader,
		DomainGroups: domainGroups, ExtraLedTeams: extraLedTeams,
		Year: year, Month: month, StartDate: startDate, EndDate: endDate, IsRange: isRange,
		PeriodStartDay: periodStartDay, PeriodStartMonth: periodStartMonth, PeriodStartYear: periodStartYear,
		PeriodEndDay: periodEndDay, PeriodEndMonth: periodEndMonth, PeriodEndYear: periodEndYear,
		PrevDateFrom: prevDateFrom, PrevDateTo: prevDateTo, NextDateFrom: nextDateFrom, NextDateTo: nextDateTo,
		PrevYear: prevYM(year, month), PrevMonth: prevMonth(month),
		NextYear: nextYM(year, month), NextMonth: nextMonth(month),
	}
}

const jiraDomainCCMissTTL = 10 * time.Minute

func (h *ProjectsHandler) isMetadataFieldMissed(cacheKey string, now time.Time) bool {
	if ts, ok := h.jiraDomainCCMiss.Load(cacheKey); ok {
		if missedAt, okTime := ts.(time.Time); okTime && now.Sub(missedAt) < jiraDomainCCMissTTL {
			return true
		}
	}
	return false
}

func (h *ProjectsHandler) enrichAndBackfillJiraMetadata(activities []models.ProjectActivity) {
	if h.Config == nil || !h.Config.JiraEnabled || len(activities) == 0 {
		return
	}
	now := time.Now()
	type needFlags struct {
		dcc       bool
		issueType bool
		epic      bool
	}
	needByKey := make(map[string]needFlags)
	var missingKeys []string
	for _, a := range activities {
		if a.ActivityType != models.ActivityTypeJira {
			continue
		}
		k := strings.TrimSpace(a.JiraKey)
		if k == "" {
			continue
		}
		wantDCC := strings.TrimSpace(a.JiraDomainCC) == "" && !h.isMetadataFieldMissed(k+"|dcc", now)
		wantType := strings.TrimSpace(a.JiraIssueType) == "" && !h.isMetadataFieldMissed(k+"|type", now)
		wantEpic := strings.TrimSpace(a.JiraEpicKey) == "" && !h.isMetadataFieldMissed(k+"|epic", now)
		if !wantDCC && !wantType && !wantEpic {
			continue
		}
		cur, exists := needByKey[k]
		if !exists {
			missingKeys = append(missingKeys, k)
		}
		cur.dcc = cur.dcc || wantDCC
		cur.issueType = cur.issueType || wantType
		cur.epic = cur.epic || wantEpic
		needByKey[k] = cur
	}
	if len(missingKeys) == 0 {
		return
	}

	client := jira.NewClient(h.Config.JiraBaseURL, h.Config.JiraEmail, h.Config.JiraCloudID, h.Config.JiraToken)
	fetched, err := client.FetchTicketsByKeys(missingKeys)
	if err != nil {
		slog.Warn("jira.backfill_metadata", "error", err, "keys_count", len(missingKeys))
		return
	}

	toPersist := make(map[string]models.JiraTicket)
	for _, k := range missingKeys {
		flags := needByKey[k]
		tk, ok := fetched[k]
		var rec models.JiraTicket
		hasAny := false
		if flags.dcc {
			if ok && strings.TrimSpace(tk.DomainCC) != "" {
				rec.DomainCC = tk.DomainCC
				hasAny = true
			} else {
				h.jiraDomainCCMiss.Store(k+"|dcc", now)
			}
		}
		if flags.issueType {
			if ok && strings.TrimSpace(tk.IssueType) != "" {
				rec.IssueType = tk.IssueType
				hasAny = true
			} else {
				h.jiraDomainCCMiss.Store(k+"|type", now)
			}
		}
		if flags.epic {
			if ok && strings.TrimSpace(tk.EpicKey) != "" {
				rec.EpicKey = tk.EpicKey
				rec.EpicTitle = tk.EpicTitle
				hasAny = true
			} else {
				h.jiraDomainCCMiss.Store(k+"|epic", now)
			}
		}
		if hasAny {
			rec.Key = k
			toPersist[k] = rec
		}
	}

	for i := range activities {
		if activities[i].ActivityType != models.ActivityTypeJira {
			continue
		}
		tk, ok := fetched[strings.TrimSpace(activities[i].JiraKey)]
		if !ok {
			continue
		}
		if strings.TrimSpace(activities[i].JiraDomainCC) == "" && strings.TrimSpace(tk.DomainCC) != "" {
			activities[i].JiraDomainCC = tk.DomainCC
		}
		if strings.TrimSpace(activities[i].JiraIssueType) == "" && strings.TrimSpace(tk.IssueType) != "" {
			activities[i].JiraIssueType = tk.IssueType
		}
		if strings.TrimSpace(activities[i].JiraEpicKey) == "" && strings.TrimSpace(tk.EpicKey) != "" {
			activities[i].JiraEpicKey = tk.EpicKey
			activities[i].JiraEpicTitle = tk.EpicTitle
		} else if strings.TrimSpace(activities[i].JiraEpicTitle) == "" && strings.TrimSpace(tk.EpicTitle) != "" && strings.TrimSpace(activities[i].JiraEpicKey) == strings.TrimSpace(tk.EpicKey) {
			activities[i].JiraEpicTitle = tk.EpicTitle
		}
		if activities[i].JiraTitle == "" && tk.Title != "" {
			activities[i].JiraTitle = tk.Title
		}
	}

	if len(toPersist) > 0 && h.DB != nil {
		if err := h.DB.BackfillJiraMetadata(toPersist); err != nil {
			slog.Warn("jira.backfill_metadata.db", "error", err)
		}
	}
}

func (h *ProjectsHandler) fetchActivitiesForReport(p activitiesReportParams) []models.ProjectActivity {
	var activities []models.ProjectActivity
	if p.DomainID > 0 {
		activities = h.teamsActivitiesForRange(domainTeamsByID(p.DomainGroups, p.DomainID), p.StartDate, p.EndDate)
	} else if p.AllTeamsMode {
		activities = h.teamsActivitiesForRange(p.Teams, p.StartDate, p.EndDate)
	} else if p.TeamID > 0 {
		activities, _ = h.teamActivitiesForRange(p.TeamID, p.StartDate, p.EndDate)
	}
	if activities == nil {
		activities = []models.ProjectActivity{}
	}
	h.enrichAndBackfillJiraMetadata(activities)
	return activities
}

// renderTeamActivitiesReportPage renders the team-activities view of the
// projects report page (GET /admin/projects-report?view=activities).
func (h *ProjectsHandler) renderTeamActivitiesReportPage(w http.ResponseWriter, r *http.Request, currentUser *models.User, showProjectsTab, showTasksTab bool) {
	p := h.resolveActivitiesReportParams(r, currentUser)
	activities := h.fetchActivitiesForReport(p)

	jiraBaseURL := ""
	if h.Config != nil {
		jiraBaseURL = h.Config.JiraBaseURL
	}

	h.Render(w, r, "admin_projects_report", map[string]interface{}{
		"ViewMode":           "activities",
		"ManualTeams":        p.Teams,
		"SelectedTeamID":     p.TeamID,
		"SelectedDomainID":   p.DomainID,
		"AllTeamsMode":       p.AllTeamsMode,
		"IsRestrictedLeader": p.IsRestrictedLeader,
		"DomainGroups":       p.DomainGroups,
		"ExtraLedTeams":      p.ExtraLedTeams,
		"IsDomainManager":    len(p.DomainGroups) > 0,
		"Activities":         activities,
		"ActivityYear":       p.Year,
		"ActivityMonth":      p.Month,
		"IsRange":            p.IsRange,
		"FilterDateFrom":     p.StartDate,
		"FilterDateTo":       p.EndDate,
		"PeriodStartDay":     p.PeriodStartDay,
		"PeriodStartMonth":   p.PeriodStartMonth,
		"PeriodStartYear":    p.PeriodStartYear,
		"PeriodEndDay":       p.PeriodEndDay,
		"PeriodEndMonth":     p.PeriodEndMonth,
		"PeriodEndYear":      p.PeriodEndYear,
		"PrevDateFrom":       p.PrevDateFrom,
		"PrevDateTo":         p.PrevDateTo,
		"NextDateFrom":       p.NextDateFrom,
		"NextDateTo":         p.NextDateTo,
		"PrevYear":           p.PrevYear,
		"PrevMonth":          p.PrevMonth,
		"NextYear":           p.NextYear,
		"NextMonth":          p.NextMonth,
		"JiraBaseURL":        jiraBaseURL,
		"ShowProjectsTab":    showProjectsTab,
		"ShowTasksTab":       showTasksTab,
	})
	metrics.ProjectOpsTotal.WithLabelValues("team_activities_report", "success").Inc()
	slog.Info("project.team_activities_report.view", "user", currentUser.Email, "team_id", p.TeamID, "domain_id", p.DomainID, "all_teams", p.AllTeamsMode, "rows", len(activities))
}

// renderTeamActivitiesReportAPI returns the team-activities report payload as JSON
// (GET /api/projects-report?view=activities).
func (h *ProjectsHandler) renderTeamActivitiesReportAPI(w http.ResponseWriter, r *http.Request, currentUser *models.User) {
	p := h.resolveActivitiesReportParams(r, currentUser)
	activities := h.fetchActivitiesForReport(p)

	jsonOK(w, map[string]interface{}{
		"teams":           p.Teams,
		"selected_team":   p.TeamID,
		"selected_domain": p.DomainID,
		"all_teams":       p.AllTeamsMode,
		"activities":      activities,
		"year":            p.Year,
		"month":           p.Month,
		"start_date":      p.StartDate,
		"end_date":        p.EndDate,
		"is_range":        p.IsRange,
	})
	metrics.ProjectOpsTotal.WithLabelValues("team_activities_report", "success").Inc()
	slog.Info("project.team_activities_report.api", "user", currentUser.Email, "team_id", p.TeamID, "domain_id", p.DomainID, "all_teams", p.AllTeamsMode, "rows", len(activities))
}
