// Package jira provides a minimal Jira Cloud REST API client used to look up
// tickets for the "Timesheets managed manually" activity declaration feature.
package jira

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/matoy/mypresence/internal/models"
)

// Client is a Jira Cloud REST API v3 client supporting:
// 1. Scoped Bearer auth via Atlassian Cloud gateway (https://api.atlassian.com/ex/jira/{cloudId}/...)
// 2. Legacy Basic auth (email + personal API token) via direct instance URL.
type Client struct {
	BaseURL    string
	Email      string
	CloudID    string
	Token      string
	HTTPClient *http.Client
}

// NewClient returns a Jira client.
// In scoped mode, cloudID and token are provided (baseURL and email may be empty).
// In legacy mode, baseURL, email, and token are provided.
func NewClient(baseURL, email, cloudID, token string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		Email:      email,
		CloudID:    strings.TrimSpace(cloudID),
		Token:      token,
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
	}
}

const (
	issueTypeField = "issuetype"
	domainCCField  = "customfield_12304"
	parentField    = "parent"
)

type searchResponse struct {
	Issues []struct {
		Key    string `json:"key"`
		Fields struct {
			Summary          string          `json:"summary"`
			IssueType        json.RawMessage `json:"issuetype"`
			CustomField12304 json.RawMessage `json:"customfield_12304"`
			Parent           *struct {
				Key    string `json:"key"`
				Fields struct {
					Summary   string          `json:"summary"`
					IssueType json.RawMessage `json:"issuetype"`
				} `json:"fields"`
			} `json:"parent"`
		} `json:"fields"`
	} `json:"issues"`
	NextPageToken string `json:"nextPageToken"`
	IsLast        bool   `json:"isLast"`
}

// extractCustomFieldValue extracts a human-readable string from a Jira custom
// field payload (string, select object, cascading select, named object, or array).
func extractCustomFieldValue(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return strings.TrimSpace(str)
	}
	var obj struct {
		Value string `json:"value"`
		Name  string `json:"name"`
		Label string `json:"label"`
		Child *struct {
			Value string `json:"value"`
		} `json:"child"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if v := strings.TrimSpace(obj.Value); v != "" {
			if obj.Child != nil {
				if cv := strings.TrimSpace(obj.Child.Value); cv != "" {
					return v + " - " + cv
				}
			}
			return v
		}
		if n := strings.TrimSpace(obj.Name); n != "" {
			return n
		}
		if l := strings.TrimSpace(obj.Label); l != "" {
			return l
		}
		return ""
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err == nil {
		var vals []string
		for _, elem := range arr {
			if v := extractCustomFieldValue(elem); v != "" {
				vals = append(vals, v)
			}
		}
		return strings.Join(vals, ", ")
	}
	return ""
}

// maxSearchPages caps the number of pages fetched as a safety net against an
// unexpectedly large or misbehaving result set.
const (
	maxSearchPages = 100
	keyBatchSize   = 50
)

func isValidJiraKey(k string) bool {
	if len(k) < 2 || len(k) > 32 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func isEpicIssueType(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	return low == "epic" || strings.HasPrefix(low, "epic (") || strings.HasPrefix(low, "epic ")
}

func extractIssueType(raw json.RawMessage) (string, bool) {
	name := extractCustomFieldValue(raw)
	if isEpicIssueType(name) {
		return name, true
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed != "" && trimmed != "null" && strings.HasPrefix(trimmed, "{") {
		var meta struct {
			HierarchyLevel *int `json:"hierarchyLevel"`
		}
		if err := json.Unmarshal(raw, &meta); err == nil && meta.HierarchyLevel != nil && *meta.HierarchyLevel >= 1 {
			return name, true
		}
	}
	return name, false
}

// searchAllPages runs a paginated Jira JQL query up to maxSearchPages and returns
// every matching ticket with summary, IssueType, Domain/CC, and resolved Epic extracted.
// For sub-tasks or multi-level hierarchies where the direct parent is not yet an Epic,
// it performs a single batched lookup on unresolved intermediate parent keys.
func (c *Client) searchAllPages(jql string) ([]models.JiraTicket, error) {
	tickets, intermediateParents, err := c.searchAllPagesRaw(jql)
	if err != nil {
		return nil, err
	}
	if len(intermediateParents) == 0 {
		return tickets, nil
	}

	resolved := make(map[string]models.JiraTicket, len(tickets))
	for _, tk := range tickets {
		resolved[tk.Key] = tk
	}

	var needFetch []string
	seenFetch := make(map[string]bool)
	for _, pKey := range intermediateParents {
		if _, alreadyInBatch := resolved[pKey]; alreadyInBatch || seenFetch[pKey] || !isValidJiraKey(pKey) {
			continue
		}
		seenFetch[pKey] = true
		needFetch = append(needFetch, pKey)
	}
	if len(needFetch) > 0 {
		parentTickets, err := c.fetchTicketsRawByKeys(needFetch)
		if err != nil {
			slog.Warn("jira.parent_epic_lookup", "error", err, "keys_count", len(needFetch))
		} else {
			for k, pTk := range parentTickets {
				resolved[k] = pTk
			}
		}
	}

	for i := range tickets {
		if tickets[i].EpicKey != "" {
			continue
		}
		pKey, ok := intermediateParents[tickets[i].Key]
		if !ok {
			continue
		}
		if parentTk, hasParent := resolved[pKey]; hasParent && parentTk.EpicKey != "" {
			tickets[i].EpicKey = parentTk.EpicKey
			tickets[i].EpicTitle = parentTk.EpicTitle
		}
	}

	return tickets, nil
}

func (c *Client) searchAllPagesRaw(jql string) ([]models.JiraTicket, map[string]string, error) {
	tickets := make([]models.JiraTicket, 0)
	intermediateParents := make(map[string]string)
	pageToken := ""
	withDomainCC := 0
	for page := 0; page < maxSearchPages; page++ {
		parsed, err := c.searchPage(jql, pageToken)
		if err != nil {
			return nil, nil, err
		}
		for _, issue := range parsed.Issues {
			issueType, selfIsEpic := extractIssueType(issue.Fields.IssueType)
			domainCC := extractCustomFieldValue(issue.Fields.CustomField12304)
			if domainCC != "" {
				withDomainCC++
			}
			var epicKey, epicTitle string
			if selfIsEpic {
				epicKey = strings.TrimSpace(issue.Key)
				epicTitle = strings.TrimSpace(issue.Fields.Summary)
			} else if issue.Fields.Parent != nil {
				pKey := strings.TrimSpace(issue.Fields.Parent.Key)
				if pKey != "" {
					_, parentIsEpic := extractIssueType(issue.Fields.Parent.Fields.IssueType)
					if parentIsEpic {
						epicKey = pKey
						epicTitle = strings.TrimSpace(issue.Fields.Parent.Fields.Summary)
					} else {
						intermediateParents[issue.Key] = pKey
					}
				}
			}
			tickets = append(tickets, models.JiraTicket{
				Key:       issue.Key,
				Title:     issue.Fields.Summary,
				DomainCC:  domainCC,
				IssueType: issueType,
				EpicKey:   epicKey,
				EpicTitle: epicTitle,
			})
		}
		if parsed.IsLast || parsed.NextPageToken == "" {
			break
		}
		pageToken = parsed.NextPageToken
	}
	slog.Info("jira.search_result", "count", len(tickets), "with_domain_cc", withDomainCC)
	return tickets, intermediateParents, nil
}

func (c *Client) fetchTicketsRawByKeys(valid []string) (map[string]models.JiraTicket, error) {
	result := make(map[string]models.JiraTicket, len(valid))
	for start := 0; start < len(valid); start += keyBatchSize {
		end := start + keyBatchSize
		if end > len(valid) {
			end = len(valid)
		}
		quoted := make([]string, 0, end-start)
		for _, k := range valid[start:end] {
			quoted = append(quoted, fmt.Sprintf("%q", k))
		}
		jql := "key in (" + strings.Join(quoted, ",") + ")"
		tickets, _, err := c.searchAllPagesRaw(jql)
		if err != nil {
			return nil, err
		}
		for _, tk := range tickets {
			result[tk.Key] = tk
		}
	}
	return result, nil
}

// SearchRecentTickets returns all tickets from the given Jira project key that
// are epics (Epic or Epic (main topic)) or were updated within the last 30 days,
// ordered by most recently updated first. Results are paginated by the Jira API,
// so this fetches every page until the API reports there are no more results.
func (c *Client) SearchRecentTickets(projectKey string) ([]models.JiraTicket, error) {
	jql := fmt.Sprintf("project = %q AND (issuetype = \"Epic\" OR issuetype = \"Epic (main topic)\" OR updated >= -30d) ORDER BY updated DESC", projectKey)
	return c.searchAllPages(jql)
}

// FetchTicketsByKeys fetches summary and Domain/CC for the given Jira issue
// keys in batches using `key in (...)` JQL queries. Invalid keys are ignored.
func (c *Client) FetchTicketsByKeys(keys []string) (map[string]models.JiraTicket, error) {
	seen := make(map[string]bool, len(keys))
	valid := make([]string, 0, len(keys))
	for _, raw := range keys {
		k := strings.TrimSpace(raw)
		if k == "" || seen[k] || !isValidJiraKey(k) {
			continue
		}
		seen[k] = true
		valid = append(valid, k)
	}
	result := make(map[string]models.JiraTicket, len(valid))
	if len(valid) == 0 {
		return result, nil
	}

	for start := 0; start < len(valid); start += keyBatchSize {
		end := start + keyBatchSize
		if end > len(valid) {
			end = len(valid)
		}
		quoted := make([]string, 0, end-start)
		for _, k := range valid[start:end] {
			quoted = append(quoted, fmt.Sprintf("%q", k))
		}
		jql := "key in (" + strings.Join(quoted, ",") + ")"
		tickets, err := c.searchAllPages(jql)
		if err != nil {
			return nil, err
		}
		for _, tk := range tickets {
			result[tk.Key] = tk
		}
	}
	return result, nil
}

// searchPage performs a single page request against the Jira search API.
func (c *Client) searchPage(jql, pageToken string) (*searchResponse, error) {
	params := url.Values{
		"jql":        {jql},
		"maxResults": {"100"},
	}
	if pageToken != "" {
		params.Set("nextPageToken", pageToken)
	}
	// Pass literal comma in fields=summary,issuetype,customfield_12304,parent (not %2C) to match
	// Jira Cloud gateway query expectations.
	rawQuery := "fields=summary," + issueTypeField + "," + domainCCField + "," + parentField + "&" + params.Encode()

	var reqURL string
	if c.CloudID != "" {
		base := c.BaseURL
		if base == "" {
			base = "https://api.atlassian.com"
		}
		reqURL = base + "/ex/jira/" + url.PathEscape(c.CloudID) + "/rest/api/3/search/jql?" + rawQuery
	} else {
		// The legacy GET /rest/api/3/search endpoint was removed by Atlassian
		// (see https://developer.atlassian.com/changelog/#CHANGE-2046); use its
		// replacement, /rest/api/3/search/jql, instead.
		reqURL = c.BaseURL + "/rest/api/3/search/jql?" + rawQuery
	}

	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}

	if c.CloudID != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	} else {
		auth := base64.StdEncoding.EncodeToString([]byte(c.Email + ":" + c.Token))
		req.Header.Set("Authorization", "Basic "+auth)
	}
	req.Header.Set("Accept", "application/json")

	slog.Info("jira.request", "method", req.Method, "url", reqURL)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jira request failed: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("jira API returned %d: %s", resp.StatusCode, string(body))
	}

	var parsed searchResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("jira response decode failed: %w", err)
	}
	return &parsed, nil
}
