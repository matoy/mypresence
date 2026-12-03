package handlers

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matoy/mypresence/internal/db"
	"github.com/matoy/mypresence/internal/middleware"
	"github.com/matoy/mypresence/internal/models"
)

// ActivityHandler handles the Activity Report page.
type ActivityHandler struct {
	DB              *db.DB
	Render          func(w http.ResponseWriter, r *http.Request, page string, data interface{})
	DisableProjects bool
}

// ActivityPage renders the activity report page.
func (h *ActivityHandler) ActivityPage(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.GetUser(r)
	allTeams, _ := h.DB.ListTeams()
	statuses, _ := h.DB.ListStatuses()
	sites, _ := h.DB.ListSites()

	teams, myTeamIDs := filterTeamsForUser(h.DB, currentUser, allTeams)
	myDomains, teamsByDomain := domainsAccessForUser(h.DB, currentUser, allTeams)
	myDomainIDs := map[int64]bool{}
	for _, dm := range myDomains {
		myDomainIDs[dm.ID] = true
	}
	if len(myDomains) > 0 && (currentUser == nil || !currentUser.HasAnyRole(models.RoleActivityViewer, models.RoleGlobal)) {
		domainTeamIDs := map[int64]bool{}
		for _, ts := range teamsByDomain {
			for _, t := range ts {
				domainTeamIDs[t.ID] = true
			}
		}
		if myTeamIDs == nil {
			// Pure domain manager (no team_leader role): restrict to the
			// teams within their managed domains.
			var filtered []models.Team
			for _, t := range teams {
				if domainTeamIDs[t.ID] {
					filtered = append(filtered, t)
				}
			}
			teams = filtered
		} else {
			// Also a team_leader: merge their own led teams with the teams of
			// the domain(s) they manage, so selecting a domain team they
			// don't personally lead isn't rejected and silently swapped for
			// one of their own teams.
			existingIDs := map[int64]bool{}
			for _, t := range teams {
				existingIDs[t.ID] = true
				myTeamIDs[t.ID] = true
			}
			for _, ts := range teamsByDomain {
				for _, t := range ts {
					myTeamIDs[t.ID] = true
					if !existingIDs[t.ID] {
						teams = append(teams, t)
						existingIDs[t.ID] = true
					}
				}
			}
			sort.Slice(teams, func(i, j int) bool { return teams[i].Name < teams[j].Name })
		}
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

	// Activity viewers who don't manage a domain default to their own first
	// team rather than an arbitrary one, which may show no data at all.
	var preferredTeamID int64
	if currentUser != nil && len(myDomains) == 0 && currentUser.HasRole(models.RoleActivityViewer) {
		if myOwnTeams, err := h.DB.GetUserTeams(currentUser.ID); err == nil && len(myOwnTeams) > 0 {
			preferredTeamID = myOwnTeams[0].ID
		}
	}

	year, month, viewMode, teamID, domainID, allTeamsMode := normalizeActivityParams(r, time.Now(), teams, myTeamIDs, myDomains, preferredTeamID)

	q := r.URL.Query()
	dateFromParam := q.Get("date_from")
	dateToParam := q.Get("date_to")

	startDate, endDate, monthKeys, isRange := parseActivityDateRange(dateFromParam, dateToParam)

	var filterDateFrom, filterDateTo string
	var periodStartDay, periodStartMonth, periodStartYear, periodEndDay, periodEndMonth, periodEndYear int
	var prevDateFrom, prevDateTo, nextDateFrom, nextDateTo string
	var prevTime, nextTime time.Time

	if isRange {
		filterDateFrom = startDate
		filterDateTo = endDate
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
		prevTime = startT.AddDate(0, 0, -spanDays)
		nextTime = startT.AddDate(0, 0, spanDays)
	} else {
		monthKeys = []string{fmt.Sprintf("%04d-%02d", year, month)}
		startDate = fmt.Sprintf("%04d-%02d-01", year, month)
		lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
		endDate = lastDay.Format("2006-01-02")
		filterDateFrom = startDate
		filterDateTo = endDate
		periodStartDay, periodStartMonth, periodStartYear = 1, month, year
		periodEndDay, periodEndMonth, periodEndYear = lastDay.Day(), month, year
		prevTime = time.Date(year, time.Month(month)-1, 1, 0, 0, 0, 0, time.UTC)
		nextTime = time.Date(year, time.Month(month)+1, 1, 0, 0, 0, 0, time.UTC)
	}

	var stats []models.UserStats
	var scopedTeams []models.Team
	var allTeamMembers []models.User
	var membersByTeam map[int64][]models.User
	var preloadedPresences map[int64]map[string]map[string]int64
	statsByUserID := make(map[int64]models.UserStats)

	if domainID > 0 {
		scopedTeams = teamsByDomain[domainID]
	} else if allTeamsMode {
		scopedTeams = teams
	}

	if domainID > 0 || allTeamsMode {
		if len(scopedTeams) > 0 {
			scopedTeamIDs := collectTeamIDs(scopedTeams)
			var deduped []models.User
			deduped, membersByTeam, _ = h.DB.GetTeamsMemberGroupsAt(scopedTeamIDs, startDate)
			if len(deduped) > 0 {
				userIDs := extractUserIDs(deduped)
				countsByUser, _ := h.DB.GetUsersStatusCounts(userIDs, startDate, endDate)
				allScopedStats := db.BuildUsersStats(deduped, statuses, countsByUser)
				statsByUserID = make(map[int64]models.UserStats, len(allScopedStats))
				for _, s := range allScopedStats {
					statsByUserID[s.User.ID] = s
				}
				stats = allScopedStats
			}
		}
	} else if teamID > 0 {
		allTeamMembers, _ = h.DB.GetTeamMembersAt(teamID, startDate)
		if len(allTeamMembers) > 0 {
			userIDs := extractUserIDs(allTeamMembers)
			preloadedPresences, _ = h.DB.GetPresences(userIDs, startDate, endDate)
			countsByUser := countsFromPresences(preloadedPresences)
			stats = db.BuildUsersStats(allTeamMembers, statuses, countsByUser)
		}
	}

	siteFilter := strings.TrimSpace(r.URL.Query().Get("site"))
	if siteFilter == "0" || siteFilter == "all" {
		siteFilter = ""
	}
	if siteFilter != "" {
		stats = filterStatsBySite(stats, siteFilter)
	}
	showDailyBreakdown := domainID == 0 && !allTeamsMode

	totalBillable, _, statusTotals := computeStatusTotals(stats)

	// Load holidays once for [startDate, endDate] and derive per-team / per-user calendars in memory.
	periodHolidays, _ := h.DB.GetHolidaysInRange(startDate, endDate)
	cal := newPeriodCalendar(startDate, endDate, periodHolidays)

	totalHolidays, totalWorkingDays, totalNotSet, minHol, maxHol := enrichStatsWithCalendar(stats, cal)
	if domainID > 0 || allTeamsMode {
		for _, s := range stats {
			statsByUserID[s.User.ID] = s
		}
	}

	holidayMap := make(map[string]models.Holiday)
	var singleTeamHolidayMap map[string]models.Holiday
	if teamID > 0 {
		singleTeamHolidayMap = cal.teamHolidayMap(countriesForMembers(allTeamMembers))
		for k, hol := range singleTeamHolidayMap {
			holidayMap[k] = hol
		}
	} else if domainID > 0 || allTeamsMode {
		for _, t := range scopedTeams {
			thm := cal.teamHolidayMap(countriesForMembers(membersByTeam[t.ID]))
			for k, hol := range thm {
				holidayMap[k] = hol
			}
		}
	} else {
		if len(allTeams) > 0 {
			_, allMembersByTeam, _ := h.DB.GetTeamsMemberGroupsAt(collectTeamIDs(allTeams), startDate)
			for _, t := range allTeams {
				thm := cal.teamHolidayMap(countriesForMembers(allMembersByTeam[t.ID]))
				for k, hol := range thm {
					holidayMap[k] = hol
				}
			}
		} else {
			for _, hol := range periodHolidays {
				if len(hol.CountryList()) == 0 {
					holidayMap[hol.Date] = hol
				}
			}
		}
	}
	holidays := make([]models.Holiday, 0, len(holidayMap))
	for _, hol := range holidayMap {
		holidays = append(holidays, hol)
	}
	var days []models.DayInfo
	if isRange {
		days = getDaysInRange(startDate, endDate)
	} else {
		days = getDaysInMonth(year, month)
	}
	markHolidaysOnDays(days, holidays)

	var members []models.User
	var presenceMap map[int64]map[string]map[string]int64
	if showDailyBreakdown && teamID > 0 {
		members = make([]models.User, len(stats))
		if siteFilter == "" && len(allTeamMembers) == len(stats) && preloadedPresences != nil {
			for i, s := range stats {
				members[i] = s.User
			}
			presenceMap = preloadedPresences
		} else {
			presenceMap = make(map[int64]map[string]map[string]int64, len(stats))
			for i, s := range stats {
				members[i] = s.User
				if up, ok := preloadedPresences[s.User.ID]; ok {
					presenceMap[s.User.ID] = up
				}
			}
		}
	} else {
		presenceMap = map[int64]map[string]map[string]int64{}
	}

	// Count working days in the period (Mon–Fri) and holidays on those days.
	var workingDays, holidayCount int
	if teamID > 0 {
		workingDays, holidayCount = cal.workingDaysFromHolidayMap(singleTeamHolidayMap)
	} else {
		holMap := make(map[string]models.Holiday, len(holidays))
		for _, hol := range holidays {
			if _, exists := holMap[hol.Date]; !exists || !hol.AllowImputed {
				holMap[hol.Date] = hol
			}
		}
		workingDays, holidayCount = cal.workingDaysFromHolidayMap(holMap)
	}
	workingDaysExcluded := workingDays - holidayCount
	totalOnSite := 0.0
	for _, s := range stats {
		totalOnSite += s.OnSiteDays
	}

	projectActivityByUser := make(map[int64]float64)
	totalProjectDeclared := 0.0
	showProjectActivity := !h.DisableProjects && domainID == 0 && !allTeamsMode
	if showProjectActivity {
		if teamHasManualTimesheets(allTeams, teamID) {
			projectActivityByUser, totalProjectDeclared = h.computeManualProjectActivityForRange(stats, startDate, endDate)
		} else {
			projectActivityByUser, totalProjectDeclared = h.computeProjectActivityForMonths(stats, monthKeys)
		}
	}

	// Compute per-user YTD billable lookup key slice
	statUserIDs := make([]int64, len(stats))
	for i, s := range stats {
		statUserIDs[i] = s.User.ID
	}
	userHolidayMap := make(map[int64]map[string]models.Holiday)
	if showDailyBreakdown {
		userHolidayMap = make(map[int64]map[string]models.Holiday, len(stats))
		for _, s := range stats {
			userHolidayMap[s.User.ID] = cal.infoForCountry(s.User.SiteCountryCode).dateMap
		}
	}

	// Per-day billable / on-site counts for daily breakdown footer
	dayBillable, dayOnSite := computeDayBillableOnSite(presenceMap, statuses)

	// YTD billable days per user (Jan 1 of endYear → end of current period) via single SQL aggregation
	ytdBillableByUser := make(map[int64]float64)
	totalYTDBillable := 0.0
	ytdStart := fmt.Sprintf("%04d-01-01", periodEndYear)
	if (domainID > 0 || allTeamsMode || teamID > 0) && len(statUserIDs) > 0 {
		if m, err := h.DB.GetUsersBillableDays(statUserIDs, ytdStart, endDate); err == nil {
			ytdBillableByUser = m
			for _, d := range ytdBillableByUser {
				totalYTDBillable += d
			}
		}
	}

	// Executive summary — only visible to activity_viewer (and global admins)
	showExecSummary := currentUser != nil && currentUser.HasRole(models.RoleActivityViewer)
	execStatusTotals := make(map[int64]float64)
	var execTotalBillable, execTotalOnSite, execTotalNotSet, execTotalWorkingDays, execProjectActivityPct float64
	var execTotalHolidays, execUserCount int
	if showExecSummary && len(allTeams) > 0 {
		if (domainID > 0 || allTeamsMode) && sameTeamIDSet(scopedTeams, allTeams) {
			execStatusTotals = statusTotals
			execTotalBillable = totalBillable
			execTotalOnSite = totalOnSite
			execTotalNotSet = totalNotSet
			execTotalWorkingDays = totalWorkingDays
			execTotalHolidays = totalHolidays
			execUserCount = len(stats)
		} else {
			execStatusTotals, execTotalBillable, execTotalOnSite, execTotalNotSet, execTotalWorkingDays, execTotalHolidays, execProjectActivityPct, execUserCount =
				h.computeExecSummary(allTeams, startDate, endDate, monthKeys, siteFilter, statuses, cal, showProjectActivity)
		}
	}

	// Certification status per user for the displayed period:
	// For multi-month range, a user must be certified in all months.
	certifiedUsers := make(map[int64]bool)
	projectCertifiedUsers := make(map[int64]bool)
	if len(statUserIDs) > 0 {
		for _, uid := range statUserIDs {
			certifiedUsers[uid] = true
			projectCertifiedUsers[uid] = true
		}
		for _, mk := range monthKeys {
			y, m := parseMonthKey(mk)
			cMap, _ := h.DB.GetCertifiedUserIDs(statUserIDs, y, m)
			pcMap, _ := h.DB.GetCertifiedProjectUserIDs(statUserIDs, y, m)
			for _, uid := range statUserIDs {
				if !cMap[uid] {
					certifiedUsers[uid] = false
				}
				if !pcMap[uid] {
					projectCertifiedUsers[uid] = false
				}
			}
		}
	}

	// Domain groups for the team-selector dropdown: only built for users who
	// manage at least one domain, so the dropdown can list domains with their
	// teams indented underneath.
	var domainGroups []domainGroupView
	for _, dm := range myDomains {
		domainGroups = append(domainGroups, domainGroupView{Domain: dm, Teams: teamsByDomain[dm.ID]})
	}

	// Build grouped team summaries purely in memory when a domain or all-teams scope is selected (0 SQL queries inside loop)
	var domainTeamGroups []DomainTeamGroup
	if (domainID > 0 || allTeamsMode) && len(scopedTeams) > 0 {
		sortedDomainTeams := make([]models.Team, len(scopedTeams))
		copy(sortedDomainTeams, scopedTeams)
		sort.Slice(sortedDomainTeams, func(i, j int) bool { return sortedDomainTeams[i].Name < sortedDomainTeams[j].Name })
		domainTeamGroups = make([]DomainTeamGroup, 0, len(sortedDomainTeams))

		for _, t := range sortedDomainTeams {
			tMembers := membersByTeam[t.ID]
			var tStats []models.UserStats
			if len(tMembers) > 0 {
				tStats = make([]models.UserStats, 0, len(tMembers))
				for _, m := range tMembers {
					if us, ok := statsByUserID[m.ID]; ok {
						tStats = append(tStats, us)
					}
				}
				if siteFilter != "" {
					tStats = filterStatsBySite(tStats, siteFilter)
				}
			}

			tBillable, tSetDays, tStatusTotals := computeStatusTotals(tStats)

			thm := cal.teamHolidayMap(countriesForMembers(tMembers))
			tWorkingDays, tHolidayCount := cal.workingDaysFromHolidayMap(thm)
			tWorkingDaysExcl := tWorkingDays - tHolidayCount

			tTotalWorkingDays := 0.0
			tTotalHolidays := 0
			tTotalNotSet := 0.0
			tTotalOnSite := 0.0
			tYTDBillable := 0.0
			for _, s := range tStats {
				tTotalWorkingDays += float64(s.WorkingDays)
				tTotalHolidays += s.HolidayDays
				tTotalNotSet += s.NotSetDays
				tTotalOnSite += s.OnSiteDays
				tYTDBillable += ytdBillableByUser[s.User.ID]
			}

			domainTeamGroups = append(domainTeamGroups, DomainTeamGroup{
				Team:             t,
				Stats:            tStats,
				StatusTotals:     tStatusTotals,
				TotalBillable:    tBillable,
				TotalOnSite:      tTotalOnSite,
				TotalSetDays:     tSetDays,
				TotalHolidays:    tTotalHolidays,
				TotalNotSet:      tTotalNotSet,
				TotalWorkingDays: tTotalWorkingDays,
				WorkingDaysExcl:  tWorkingDaysExcl,
				YTDBillable:      tYTDBillable,
			})
		}
	}

	execStatuses := filterActiveOrUsedStatuses(statuses, execStatusTotals)
	teamStatuses := filterActiveOrUsedStatuses(statuses, statusTotals)

	h.Render(w, r, "admin_activity", map[string]interface{}{
		"Teams":                  teams,
		"Sites":                  sites,
		"SelectedSite":           siteFilter,
		"DomainGroups":           domainGroups,
		"IsDomainManager":        len(myDomains) > 0,
		"Statuses":               statuses,
		"ExecStatuses":           execStatuses,
		"TeamStatuses":           teamStatuses,
		"Stats":                  stats,
		"ShowProjectActivity":    showProjectActivity,
		"ProjectActivityByUser":  projectActivityByUser,
		"TotalProjectDeclared":   totalProjectDeclared,
		"SelectedTeamID":         teamID,
		"SelectedDomainID":       domainID,
		"AllTeamsMode":           allTeamsMode,
		"IsRestrictedLeader":     myTeamIDs != nil,
		"ExtraLedTeams":          extraLedTeams,
		"DomainTeamGroups":       domainTeamGroups,
		"ShowDailyBreakdown":     showDailyBreakdown,
		"Year":                   year,
		"Month":                  month,
		"IsRange":                isRange,
		"FilterDateFrom":         filterDateFrom,
		"FilterDateTo":           filterDateTo,
		"PrevDateFrom":           prevDateFrom,
		"PrevDateTo":             prevDateTo,
		"NextDateFrom":           nextDateFrom,
		"NextDateTo":             nextDateTo,
		"PeriodStartDay":         periodStartDay,
		"PeriodStartMonth":       periodStartMonth,
		"PeriodStartYear":        periodStartYear,
		"PeriodEndDay":           periodEndDay,
		"PeriodEndMonth":         periodEndMonth,
		"PeriodEndYear":          periodEndYear,
		"ViewMode":               viewMode,
		"TotalBillable":          totalBillable,
		"TotalHolidays":          totalHolidays,
		"TotalNotSet":            totalNotSet,
		"TotalOnSite":            totalOnSite,
		"TotalWorkingDays":       totalWorkingDays,
		"WorkingDays":            workingDays,
		"WorkingDaysExcl":        workingDaysExcluded,
		"HolidayCount":           holidayCount,
		"MinHolidayCount":        minHol,
		"MaxHolidayCount":        maxHol,
		"HasStatsHolidayRange":   len(stats) > 0,
		"UserHolidayMap":         userHolidayMap,
		"DayBillable":            dayBillable,
		"DayOnSite":              dayOnSite,
		"StatusTotals":           statusTotals,
		"PrevYear":               prevTime.Year(),
		"PrevMonth":              int(prevTime.Month()),
		"NextYear":               nextTime.Year(),
		"NextMonth":              int(nextTime.Month()),
		"Days":                   days,
		"Users":                  members,
		"PresenceMap":            presenceMap,
		"ShowExecSummary":        showExecSummary,
		"ExecStatusTotals":       execStatusTotals,
		"ExecTotalBillable":      execTotalBillable,
		"ExecTotalHolidays":      execTotalHolidays,
		"ExecTotalOnSite":        execTotalOnSite,
		"ExecTotalNotSet":        execTotalNotSet,
		"ExecTotalWorkingDays":   execTotalWorkingDays,
		"ExecProjectActivityPct": execProjectActivityPct,
		"ExecUserCount":          execUserCount,
		"YTDBillableByUser":      ytdBillableByUser,
		"TotalYTDBillable":       totalYTDBillable,
		"Certified":              certifiedUsers,
		"ProjectCertified":       projectCertifiedUsers,
		"CanDecertify":           !isRange && currentUser != nil && (currentUser.HasAnyRole(models.RoleGlobal, models.RoleActivityViewer) || len(myTeamIDs) > 0),
	})
}

// domainGroupView pairs a domain with the teams it contains, for the
// domain-grouped team selector dropdown.
type domainGroupView struct {
	Domain models.Domain
	Teams  []models.Team
}

// DomainTeamGroup holds activity statistics for one team within a domain view.
type DomainTeamGroup struct {
	Team             models.Team
	Stats            []models.UserStats
	StatusTotals     map[int64]float64
	TotalBillable    float64
	TotalOnSite      float64
	TotalSetDays     float64
	TotalHolidays    int
	TotalNotSet      float64
	TotalWorkingDays float64
	WorkingDaysExcl  int
	YTDBillable      float64
}

// domainsAccessForUser returns the domains the given user manages, along with
// the (allTeams-filtered) teams attached to each. Returns nil, nil if the user
// manages no domain.
func domainsAccessForUser(database *db.DB, user *models.User, allTeams []models.Team) ([]models.Domain, map[int64][]models.Team) {
	if user == nil {
		return nil, nil
	}
	myDomains, _ := database.GetUserDomains(user.ID)
	if len(myDomains) == 0 {
		return nil, nil
	}
	teamsByDomain := map[int64][]models.Team{}
	for _, dm := range myDomains {
		var ts []models.Team
		for _, t := range allTeams {
			if t.DomainID == dm.ID {
				ts = append(ts, t)
			}
		}
		teamsByDomain[dm.ID] = ts
	}
	return myDomains, teamsByDomain
}

// computeDomainStats aggregates per-user stats across all teams of a domain,
// deduplicating users who might appear in more than one team.
func (h *ActivityHandler) computeDomainStats(domainTeams []models.Team, startDate, endDate string) []models.UserStats {
	if len(domainTeams) == 0 {
		return nil
	}
	teamIDs := make([]int64, len(domainTeams))
	for i, t := range domainTeams {
		teamIDs[i] = t.ID
	}
	out, err := h.DB.GetTeamsStats(teamIDs, startDate, endDate)
	if err != nil {
		return nil
	}
	return out
}

// ActivityAPI returns activity report data as JSON.
func (h *ActivityHandler) ActivityAPI(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.GetUser(r)
	teamID, _ := strconv.ParseInt(r.URL.Query().Get("team_id"), 10, 64)
	year, _ := strconv.Atoi(r.URL.Query().Get("year"))
	month, _ := strconv.Atoi(r.URL.Query().Get("month"))
	dateFromParam := r.URL.Query().Get("date_from")
	dateToParam := r.URL.Query().Get("date_to")

	startDate, endDate, _, isRange := parseActivityDateRange(dateFromParam, dateToParam)
	if !isRange {
		if teamID == 0 || year == 0 || month == 0 {
			jsonError(w, "Paramètres manquants", http.StatusBadRequest)
			return
		}
		startDate = fmt.Sprintf("%04d-%02d-01", year, month)
		lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
		endDate = lastDay.Format("2006-01-02")
	} else if teamID == 0 {
		jsonError(w, "Paramètres manquants", http.StatusBadRequest)
		return
	}

	// Team leaders and Domain managers (without global/activity_viewer role) can only
	// request stats for their led teams or teams attached to a managed domain.
	if currentUser != nil && !currentUser.HasAnyRole(models.RoleActivityViewer, models.RoleGlobal) {
		isLeader, _ := h.DB.IsLeaderOfTeam(currentUser.ID, teamID)
		if !isLeader {
			myDomains, _ := h.DB.GetUserDomains(currentUser.ID)
			myDomainIDs := map[int64]bool{}
			for _, dm := range myDomains {
				myDomainIDs[dm.ID] = true
			}
			allowed := false
			if len(myDomainIDs) > 0 {
				allTeams, _ := h.DB.ListTeams()
				for _, t := range allTeams {
					if t.ID == teamID && myDomainIDs[t.DomainID] {
						allowed = true
						break
					}
				}
			}
			if !allowed {
				jsonError(w, "Access denied", http.StatusForbidden)
				return
			}
		}
	}

	stats, err := h.DB.GetTeamStats(teamID, startDate, endDate)
	if err != nil {
		jsonError(w, "Erreur", http.StatusInternalServerError)
		return
	}

	siteFilter := strings.TrimSpace(r.URL.Query().Get("site"))
	if siteFilter == "" {
		siteFilter = strings.TrimSpace(r.URL.Query().Get("site_id"))
	}
	if siteFilter == "0" || siteFilter == "all" {
		siteFilter = ""
	}
	if siteFilter != "" {
		stats = filterStatsBySite(stats, siteFilter)
	}

	periodHolidays, _ := h.DB.GetHolidaysInRange(startDate, endDate)
	cal := newPeriodCalendar(startDate, endDate, periodHolidays)
	enrichStatsWithCalendar(stats, cal)

	jsonOK(w, stats)
}

// filterTeamsForUser returns the teams visible to the given user and, if the user
// is a restricted team leader, the set of their team IDs (nil otherwise).
func filterTeamsForUser(database *db.DB, user *models.User, allTeams []models.Team) ([]models.Team, map[int64]bool) {
	if user == nil || user.HasAnyRole(models.RoleActivityViewer, models.RoleGlobal) {
		return allTeams, nil
	}
	ids, _ := database.GetLedTeamIDs(user.ID)
	if len(ids) == 0 {
		return nil, nil
	}
	myTeamIDs := map[int64]bool{}
	for _, id := range ids {
		myTeamIDs[id] = true
	}
	var filtered []models.Team
	for _, t := range allTeams {
		if myTeamIDs[t.ID] {
			filtered = append(filtered, t)
		}
	}
	return filtered, myTeamIDs
}

// computeWorkingDays counts the working days (Mon–Fri) in the given month and
// the number of those working days that are non-imputable public holidays.
func computeWorkingDays(year, month int, holidays []models.Holiday) (workingDays, holidayCount int) {
	lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
	for d := 1; d <= lastDay.Day(); d++ {
		t := time.Date(year, time.Month(month), d, 0, 0, 0, 0, time.UTC)
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			workingDays++
		}
	}
	for _, hol := range holidays {
		t, err := time.Parse("2006-01-02", hol.Date)
		if err != nil {
			continue
		}
		if int(t.Month()) != month || t.Year() != year ||
			t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
			continue
		}
		if !hol.AllowImputed {
			holidayCount++
		}
	}
	return
}

// computeWorkingDaysFromMap counts working days and non-imputable holidays using a map.
func computeWorkingDaysFromMap(year, month int, holidayMap map[string]models.Holiday) (workingDays, holidayCount int) {
	lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
	for d := 1; d <= lastDay.Day(); d++ {
		t := time.Date(year, time.Month(month), d, 0, 0, 0, 0, time.UTC)
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			workingDays++
			dateStr := t.Format("2006-01-02")
			if hol, ok := holidayMap[dateStr]; ok && !hol.AllowImputed {
				holidayCount++
			}
		}
	}
	return
}

// parseMonthKey parses a "YYYY-MM" string into year and month ints.
func parseMonthKey(key string) (year, month int) {
	if t, err := time.Parse("2006-01", key); err == nil {
		return t.Year(), int(t.Month())
	}
	return 0, 0
}

// parseActivityDate parses a "YYYY-MM-DD" or "YYYY-MM" string. If isEnd is true and
// the input is "YYYY-MM", it returns the last day of that month.
func parseActivityDate(s string, isEnd bool) (time.Time, bool) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		if isEnd {
			lastDay := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC)
			return lastDay, true
		}
		return t, true
	}
	return time.Time{}, false
}

// parseActivityDateRange extracts startDate, endDate, and overlapping monthKeys from
// date_from and date_to parameters. Supports "YYYY-MM-DD" and "YYYY-MM". Auto-swaps
// inverted inputs and falls back to a single date if only one is provided.
func parseActivityDateRange(dateFrom, dateTo string) (startDate, endDate string, monthKeys []string, isRange bool) {
	if dateFrom == "" && dateTo == "" {
		return "", "", nil, false
	}
	if dateFrom == "" {
		dateFrom = dateTo
	}
	if dateTo == "" {
		dateTo = dateFrom
	}
	startT, okFrom := parseActivityDate(dateFrom, false)
	endT, okTo := parseActivityDate(dateTo, true)
	if !okFrom || !okTo {
		return "", "", nil, false
	}
	if startT.After(endT) {
		startT, _ = parseActivityDate(dateTo, false)
		endT, _ = parseActivityDate(dateFrom, true)
	}
	startDate = startT.Format("2006-01-02")
	endDate = endT.Format("2006-01-02")

	cur := time.Date(startT.Year(), startT.Month(), 1, 0, 0, 0, 0, time.UTC)
	endMonth := time.Date(endT.Year(), endT.Month(), 1, 0, 0, 0, 0, time.UTC)
	for !cur.After(endMonth) && len(monthKeys) < 24 {
		monthKeys = append(monthKeys, cur.Format("2006-01"))
		cur = cur.AddDate(0, 1, 0)
	}
	return startDate, endDate, monthKeys, true
}

// computeWorkingDaysFromRange counts working days (Mon–Fri) and non-imputable holidays
// within [startDate, endDate] (inclusive).
func computeWorkingDaysFromRange(startDate, endDate string, holidayMap map[string]models.Holiday) (workingDays, holidayCount int) {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return 0, 0
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return 0, 0
	}
	for t := start; !t.After(end); t = t.AddDate(0, 0, 1) {
		if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			workingDays++
			dateStr := t.Format("2006-01-02")
			if hol, ok := holidayMap[dateStr]; ok && !hol.AllowImputed {
				holidayCount++
			}
		}
	}
	return
}

// getDaysInRange returns a slice of DayInfo structs for each day between startDate
// and endDate (inclusive, format "2006-01-02").
func getDaysInRange(startDate, endDate string) []models.DayInfo {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return nil
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil
	}
	var days []models.DayInfo
	for t := start; !t.After(end); t = t.AddDate(0, 0, 1) {
		days = append(days, models.DayInfo{
			Day:       t.Day(),
			Date:      t.Format("2006-01-02"),
			DayIndex:  int(t.Weekday()),
			IsWeekend: t.Weekday() == time.Saturday || t.Weekday() == time.Sunday,
		})
	}
	return days
}

// computeDayBillableOnSite aggregates per-date billable and on-site half-day
// weights from the presence map for the activity daily breakdown footer.
func computeDayBillableOnSite(presenceMap map[int64]map[string]map[string]int64, statuses []models.Status) (dayBillable, dayOnSite map[string]float64) {
	billableIDs := make(map[int64]bool)
	onSiteIDs := make(map[int64]bool)
	for _, s := range statuses {
		if s.Billable {
			billableIDs[s.ID] = true
		}
		if s.OnSite {
			onSiteIDs[s.ID] = true
		}
	}
	dayBillable = make(map[string]float64)
	dayOnSite = make(map[string]float64)
	for _, userPresences := range presenceMap {
		for date, halves := range userPresences {
			for half, statusID := range halves {
				weight := 1.0
				if half == "AM" || half == "PM" {
					weight = 0.5
				}
				if billableIDs[statusID] {
					dayBillable[date] += weight
				}
				if onSiteIDs[statusID] {
					dayOnSite[date] += weight
				}
			}
		}
	}
	return
}

// computeExecSummary aggregates stats across all teams (deduplicating users) to
// produce a single executive summary row for activity_viewer users.
func (h *ActivityHandler) computeExecSummary(
	allTeams []models.Team,
	startDate, endDate string,
	monthKeys []string,
	siteFilter string,
	statuses []models.Status,
	cal *periodCalendar,
	includeProjectActivity bool,
) (statusTotals map[int64]float64, totalBillable, totalOnSite, totalNotSet, totalWorkingDays float64, totalHolidays int, projectActivityPct float64, userCount int) {
	statusTotals = make(map[int64]float64)
	totalProjectDeclared := 0.0

	teamIDs := collectTeamIDs(allTeams)
	members, err := h.DB.GetTeamsMembersAt(teamIDs, startDate)
	var stats []models.UserStats
	if err == nil && len(members) > 0 {
		countsByUser, cErr := h.DB.GetUsersStatusCounts(extractUserIDs(members), startDate, endDate)
		if cErr == nil {
			stats = db.BuildUsersStats(members, statuses, countsByUser)
		}
	}
	if siteFilter != "" {
		stats = filterStatsBySite(stats, siteFilter)
	}
	totalHolidays, totalWorkingDays, totalNotSet, _, _ = enrichStatsWithCalendar(stats, cal)
	seenUserIDs := make([]int64, 0, len(stats))
	for _, s := range stats {
		userCount++
		seenUserIDs = append(seenUserIDs, s.User.ID)
		totalBillable += s.BillableDays
		totalOnSite += s.OnSiteDays
		for sid, count := range s.StatusCounts {
			statusTotals[sid] += count
		}
	}

	if includeProjectActivity && !h.DisableProjects && len(seenUserIDs) > 0 && len(monthKeys) > 0 {
		if batchDeclared, err := h.DB.GetUsersTotalDeclaredForMonths(seenUserIDs, monthKeys); err == nil {
			for _, userMonths := range batchDeclared {
				for _, mk := range monthKeys {
					totalProjectDeclared += userMonths[mk]
				}
			}
		}
	}

	if totalBillable > 0 {
		projectActivityPct = (totalProjectDeclared / totalBillable) * 100.0
	}
	return
}

// countryHolidayInfo caches per-country working days, non-imputable holiday count,
// tooltip summary, and weekday holiday date lookup for a period.
type countryHolidayInfo struct {
	workingDays int
	holidayDays int
	tooltip     string
	dateMap     map[string]models.Holiday
}

// periodCalendar caches weekdays and per-country non-imputable holiday deductions
// across [startDate, endDate] so hundreds of users never repeat date formatting or SQL queries.
type periodCalendar struct {
	totalWeekdays int
	weekdaySet    map[string]bool
	holidays      []models.Holiday
	countryInfo   map[string]*countryHolidayInfo
}

func newPeriodCalendar(startDate, endDate string, holidays []models.Holiday) *periodCalendar {
	cal := &periodCalendar{
		weekdaySet:  make(map[string]bool),
		holidays:    holidays,
		countryInfo: make(map[string]*countryHolidayInfo),
	}
	start, errStart := time.Parse("2006-01-02", startDate)
	end, errEnd := time.Parse("2006-01-02", endDate)
	if errStart == nil && errEnd == nil {
		for t := start; !t.After(end); t = t.AddDate(0, 0, 1) {
			if t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
				cal.weekdaySet[t.Format("2006-01-02")] = true
			}
		}
	}
	cal.totalWeekdays = len(cal.weekdaySet)
	return cal
}

func (c *periodCalendar) infoForCountry(country string) *countryHolidayInfo {
	key := strings.ToUpper(strings.TrimSpace(country))
	if info, ok := c.countryInfo[key]; ok {
		return info
	}
	dateMap := make(map[string]models.Holiday)
	for _, h := range c.holidays {
		if !c.weekdaySet[h.Date] || !models.UserMatchesHoliday(key, h) {
			continue
		}
		if existing, ok := dateMap[h.Date]; !ok || (existing.AllowImputed && !h.AllowImputed) {
			dateMap[h.Date] = h
		}
	}
	var nonImputedDates []string
	for d, h := range dateMap {
		if !h.AllowImputed {
			nonImputedDates = append(nonImputedDates, d)
		}
	}
	sort.Strings(nonImputedDates)
	var lines []string
	for _, d := range nonImputedDates {
		if name := strings.TrimSpace(dateMap[d].Name); name != "" {
			lines = append(lines, d+" — "+name)
		} else {
			lines = append(lines, d)
		}
	}
	holDays := len(nonImputedDates)
	workingDays := c.totalWeekdays - holDays
	if workingDays < 0 {
		workingDays = 0
	}
	info := &countryHolidayInfo{
		workingDays: workingDays,
		holidayDays: holDays,
		tooltip:     strings.Join(lines, "\n"),
		dateMap:     dateMap,
	}
	c.countryInfo[key] = info
	return info
}

func (c *periodCalendar) userWorkingDays(country string) int {
	return c.infoForCountry(country).workingDays
}

// enrichStatsWithCalendar populates WorkingDays, HolidayDays, NotSetDays, and
// HolidayTooltip on each UserStats item using each user's country holidays.
func enrichStatsWithCalendar(stats []models.UserStats, cal *periodCalendar) (totalHolidays int, totalWorkingDays, totalNotSet float64, minHol, maxHol int) {
	if len(stats) == 0 {
		return 0, 0, 0, 0, 0
	}
	for i := range stats {
		info := cal.infoForCountry(stats[i].User.SiteCountryCode)
		setDays := 0.0
		for _, v := range stats[i].StatusCounts {
			setDays += v
		}
		notSet := float64(info.workingDays) - setDays
		if notSet < 0 {
			notSet = 0
		}
		stats[i].WorkingDays = info.workingDays
		stats[i].HolidayDays = info.holidayDays
		stats[i].NotSetDays = notSet
		stats[i].HolidayTooltip = info.tooltip

		totalHolidays += info.holidayDays
		totalWorkingDays += float64(info.workingDays)
		totalNotSet += notSet
		if i == 0 || info.holidayDays < minHol {
			minHol = info.holidayDays
		}
		if i == 0 || info.holidayDays > maxHol {
			maxHol = info.holidayDays
		}
	}
	return totalHolidays, totalWorkingDays, totalNotSet, minHol, maxHol
}

func (c *periodCalendar) teamHolidayMap(countries []string) map[string]models.Holiday {
	m := make(map[string]models.Holiday)
	for _, h := range c.holidays {
		if models.CountriesMatchHoliday(countries, h) {
			if _, ok := m[h.Date]; !ok || !h.AllowImputed {
				m[h.Date] = h
			}
		}
	}
	return m
}

func (c *periodCalendar) workingDaysFromHolidayMap(hm map[string]models.Holiday) (workingDays, holidayCount int) {
	for d, hol := range hm {
		if !hol.AllowImputed && c.weekdaySet[d] {
			holidayCount++
		}
	}
	return c.totalWeekdays, holidayCount
}

func collectTeamIDs(teams []models.Team) []int64 {
	ids := make([]int64, len(teams))
	for i, t := range teams {
		ids[i] = t.ID
	}
	return ids
}

func extractUserIDs(users []models.User) []int64 {
	ids := make([]int64, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	return ids
}

func countriesForMembers(members []models.User) []string {
	seen := make(map[string]bool)
	var countries []string
	for _, m := range members {
		if m.SiteID > 0 && m.SiteCountryCode != "" && !seen[m.SiteCountryCode] {
			seen[m.SiteCountryCode] = true
			countries = append(countries, m.SiteCountryCode)
		}
	}
	return countries
}

func countsFromPresences(presences map[int64]map[string]map[string]int64) map[int64]map[int64]float64 {
	counts := make(map[int64]map[int64]float64, len(presences))
	for uid, byDate := range presences {
		uCounts := make(map[int64]float64)
		for _, halves := range byDate {
			for half, statusID := range halves {
				weight := 1.0
				if half == "AM" || half == "PM" {
					weight = 0.5
				}
				uCounts[statusID] += weight
			}
		}
		counts[uid] = uCounts
	}
	return counts
}

func sameTeamIDSet(a, b []models.Team) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	inA := make(map[int64]bool, len(a))
	for _, t := range a {
		inA[t.ID] = true
	}
	for _, t := range b {
		if !inA[t.ID] {
			return false
		}
	}
	return true
}

// computeProjectActivity returns the per-user project activity percentage and
// total declared days for the given month across all projects.
func (h *ActivityHandler) computeProjectActivity(stats []models.UserStats, year, month int) (projectActivityByUser map[int64]float64, totalProjectDeclared float64) {
	return h.computeProjectActivityForMonths(stats, []string{fmt.Sprintf("%04d-%02d", year, month)})
}

// computeProjectActivityForMonths returns the per-user project activity percentage and
// total declared days summed across all specified months.
func (h *ActivityHandler) computeProjectActivityForMonths(stats []models.UserStats, monthKeys []string) (projectActivityByUser map[int64]float64, totalProjectDeclared float64) {
	projectActivityByUser = make(map[int64]float64)
	if len(stats) == 0 || len(monthKeys) == 0 {
		return
	}
	userIDs := make([]int64, 0, len(stats))
	for _, s := range stats {
		userIDs = append(userIDs, s.User.ID)
	}

	batchDeclared, _ := h.DB.GetUsersTotalDeclaredForMonths(userIDs, monthKeys)

	for _, s := range stats {
		var userDeclared float64
		hasData := false
		if userMonths := batchDeclared[s.User.ID]; userMonths != nil {
			for _, mk := range monthKeys {
				if d, ok := userMonths[mk]; ok && d > 0 {
					userDeclared += d
					hasData = true
				}
			}
		}
		if !hasData {
			continue
		}
		totalProjectDeclared += userDeclared
		if s.BillableDays > 0 {
			projectActivityByUser[s.User.ID] = (userDeclared / s.BillableDays) * 100.0
		}
	}
	return
}

// teamHasManualTimesheets reports whether the given team ID has "Timesheets
// managed manually" enabled.
func teamHasManualTimesheets(teams []models.Team, teamID int64) bool {
	for _, t := range teams {
		if t.ID == teamID {
			return t.TimesheetsManagedManually
		}
	}
	return false
}

// computeManualProjectActivity returns the per-user project activity percentage
// for a "Timesheets managed manually" team: the percentage of each user's
// billable days whose activities are fully declared (100%, or 50% for half
// days), instead of the sum of declared project-time-entry days.
func (h *ActivityHandler) computeManualProjectActivity(stats []models.UserStats, year, month int) (projectActivityByUser map[int64]float64, totalProjectDeclared float64) {
	startDate := fmt.Sprintf("%04d-%02d-01", year, month)
	lastDay := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	endDate := fmt.Sprintf("%04d-%02d-%02d", year, month, lastDay)
	return h.computeManualProjectActivityForRange(stats, startDate, endDate)
}

// computeManualProjectActivityForMonths returns the per-user manual project activity
// percentage summed across all specified months.
func (h *ActivityHandler) computeManualProjectActivityForMonths(stats []models.UserStats, monthKeys []string) (projectActivityByUser map[int64]float64, totalProjectDeclared float64) {
	if len(monthKeys) == 0 {
		return make(map[int64]float64), 0
	}
	sy, sm := parseMonthKey(monthKeys[0])
	ey, em := parseMonthKey(monthKeys[len(monthKeys)-1])
	startDate := fmt.Sprintf("%04d-%02d-01", sy, sm)
	lastDay := time.Date(ey, time.Month(em)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	endDate := fmt.Sprintf("%04d-%02d-%02d", ey, em, lastDay)
	return h.computeManualProjectActivityForRange(stats, startDate, endDate)
}

// computeManualProjectActivityForRange returns the per-user manual project activity
// percentage and total declared days for the exact date range [startDate, endDate].
func (h *ActivityHandler) computeManualProjectActivityForRange(stats []models.UserStats, startDate, endDate string) (projectActivityByUser map[int64]float64, totalProjectDeclared float64) {
	projectActivityByUser = make(map[int64]float64)
	if len(stats) == 0 {
		return
	}

	userIDs := make([]int64, 0, len(stats))
	for _, s := range stats {
		userIDs = append(userIDs, s.User.ID)
	}

	batchWeights, _ := h.DB.GetUsersBillableDatesForRange(userIDs, startDate, endDate)
	batchActivities, _ := h.DB.GetActivitiesForUsersRange(userIDs, startDate, endDate)

	for _, s := range stats {
		weights := batchWeights[s.User.ID]
		activities := batchActivities[s.User.ID]

		sumByDate := make(map[string]float64)
		for _, a := range activities {
			sumByDate[a.Date] += a.Percentage
		}
		var userDeclared float64
		for date, weight := range weights {
			if isDateComplete(sumByDate[date], weight) {
				userDeclared += weight
			}
		}
		totalProjectDeclared += userDeclared
		if s.BillableDays > 0 {
			projectActivityByUser[s.User.ID] = (userDeclared / s.BillableDays) * 100.0
		}
	}
	return
}

// normalizeActivityParams parses and normalizes the year, month, viewMode, teamID,
// domainID and allTeamsMode query parameters, applying defaults and enforcing
// team-leader / domain-manager access restrictions. preferredTeamID, when set, is
// used as the default team instead of the alphabetically first one (e.g. the user's own team).
func normalizeActivityParams(r *http.Request, now time.Time, teams []models.Team, myTeamIDs map[int64]bool, myDomains []models.Domain, preferredTeamID int64) (year, month int, viewMode string, teamID, domainID int64, allTeamsMode bool) {
	myDomainIDs := map[int64]bool{}
	for _, dm := range myDomains {
		myDomainIDs[dm.ID] = true
	}
	year, _ = strconv.Atoi(r.URL.Query().Get("year"))
	month, _ = strconv.Atoi(r.URL.Query().Get("month"))
	rawTeam := strings.TrimSpace(r.URL.Query().Get("team"))
	if rawTeam != "all" {
		teamID, _ = strconv.ParseInt(rawTeam, 10, 64)
	}
	domainID, _ = strconv.ParseInt(r.URL.Query().Get("domain"), 10, 64)
	viewMode = r.URL.Query().Get("view")
	if year == 0 {
		year = now.Year()
	}
	if month == 0 {
		month = int(now.Month())
	}
	if viewMode == "" {
		viewMode = "month"
	}
	if domainID > 0 && (len(myDomainIDs) == 0 || !myDomainIDs[domainID]) {
		domainID = 0
	}
	// When no team/domain was explicitly requested, a domain manager
	// defaults to the aggregated view of their first managed domain rather
	// than an arbitrary team, which may show no data at all.
	if domainID == 0 && rawTeam == "" && len(myDomains) > 0 {
		domainID = myDomains[0].ID
	}
	if domainID > 0 {
		// A domain selection takes precedence over any team selection.
		return year, month, viewMode, 0, domainID, false
	}
	// Consolidated "all teams" view: explicit ?team=all, or default for a
	// restricted team leader managing multiple teams with no domain.
	if (rawTeam == "all" || (rawTeam == "" && myTeamIDs != nil && preferredTeamID == 0)) && len(teams) > 1 {
		return year, month, viewMode, 0, 0, true
	}
	if teamID == 0 && preferredTeamID > 0 {
		teamID = preferredTeamID
	}
	if teamID == 0 && len(teams) > 0 {
		teamID = teams[0].ID
	}
	// Team leaders cannot request stats for teams they don't belong to.
	if myTeamIDs != nil && teamID > 0 && !myTeamIDs[teamID] {
		if len(teams) > 0 {
			teamID = teams[0].ID
		} else {
			teamID = 0
		}
	}
	return
}

// computeStatusTotals aggregates billable days, total set days and per-status
// counts from a slice of UserStats.
func computeStatusTotals(stats []models.UserStats) (totalBillable, totalSetDays float64, statusTotals map[int64]float64) {
	statusTotals = make(map[int64]float64)
	for _, s := range stats {
		totalBillable += s.BillableDays
		for sid, count := range s.StatusCounts {
			statusTotals[sid] += count
			totalSetDays += count
		}
	}
	return
}

// markHolidaysOnDays sets the IsHoliday and HolidayName fields on days that
// match a holiday in the provided list.
func markHolidaysOnDays(days []models.DayInfo, holidays []models.Holiday) {
	for i, d := range days {
		for _, hol := range holidays {
			if hol.Date == d.Date {
				days[i].IsHoliday = true
				days[i].HolidayName = hol.Name
				days[i].HolidayAllowImputed = hol.AllowImputed
				days[i].HolidayCountryCode = hol.CountryCode
				break
			}
		}
	}
}

// filterStatsBySite filters a slice of UserStats by the given site filter.
// A blank filter, "0", or "all" keeps all entries.
// "unassigned" or "-1" keeps only users with SiteID == 0.
// A positive integer string keeps only users with matching SiteID.
func filterStatsBySite(stats []models.UserStats, siteFilter string) []models.UserStats {
	if siteFilter == "" || siteFilter == "all" || siteFilter == "0" {
		return stats
	}
	var filtered []models.UserStats
	if siteFilter == "unassigned" || siteFilter == "-1" {
		for _, s := range stats {
			if s.User.SiteID == 0 {
				filtered = append(filtered, s)
			}
		}
		return filtered
	}
	targetID, err := strconv.ParseInt(siteFilter, 10, 64)
	if err != nil || targetID <= 0 {
		return stats
	}
	for _, s := range stats {
		if s.User.SiteID == targetID {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

// filterActiveOrUsedStatuses returns all statuses except those that are both disabled
// and have zero activity in the provided totals map.
func filterActiveOrUsedStatuses(statuses []models.Status, totals map[int64]float64) []models.Status {
	var filtered []models.Status
	for _, s := range statuses {
		if !s.Disabled || (totals != nil && totals[s.ID] > 0) {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

