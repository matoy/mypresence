package jira

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchRecentTickets_LegacyBasicAuth_Success(t *testing.T) {
	var gotAuth, gotJQL, gotPath, gotFields, gotRawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotJQL = r.URL.Query().Get("jql")
		gotFields = r.URL.Query().Get("fields")
		gotRawQuery = r.URL.RawQuery
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{ //nolint:errcheck
			"issues": []map[string]interface{}{
				{"key": "PROJ-1", "fields": map[string]interface{}{"summary": "Fix login bug", "issuetype": map[string]string{"name": "Bug"}, "customfield_12304": map[string]string{"value": "Retail"}}},
				{"key": "PROJ-2", "fields": map[string]interface{}{"summary": "Improve performance", "issuetype": map[string]string{"name": "Improvement"}}},
			},
		})
	}))
	defer server.Close()

	c := NewClient(server.URL, "bot@example.com", "", "tok-123")
	tickets, err := c.SearchRecentTickets("PROJ")
	if err != nil {
		t.Fatalf("SearchRecentTickets: %v", err)
	}
	if len(tickets) != 2 {
		t.Fatalf("expected 2 tickets, got %d", len(tickets))
	}
	if tickets[0].Key != "PROJ-1" || tickets[0].Title != "Fix login bug" || tickets[0].DomainCC != "Retail" || tickets[0].IssueType != "Bug" {
		t.Errorf("unexpected ticket: %+v", tickets[0])
	}
	if tickets[1].DomainCC != "" || tickets[1].IssueType != "Improvement" {
		t.Errorf("unexpected PROJ-2 metadata: %+v", tickets[1])
	}
	if gotFields != "summary,issuetype,customfield_12304" {
		t.Errorf("expected fields summary,issuetype,customfield_12304, got %q", gotFields)
	}
	if !strings.Contains(gotRawQuery, "fields=summary,issuetype,customfield_12304") {
		t.Errorf("expected literal comma in fields raw query, got %q", gotRawQuery)
	}
	if gotPath != "/rest/api/3/search/jql" {
		t.Errorf("expected path /rest/api/3/search/jql, got %q", gotPath)
	}

	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("bot@example.com:tok-123"))
	if gotAuth != wantAuth {
		t.Errorf("Authorization header: want %q, got %q", wantAuth, gotAuth)
	}
	if !strings.Contains(gotJQL, "project = \"PROJ\"") || !strings.Contains(gotJQL, "issuetype = \"Epic\"") || !strings.Contains(gotJQL, "issuetype = \"Epic (main topic)\"") || !strings.Contains(gotJQL, "updated >= -30d") {
		t.Errorf("unexpected JQL: %q", gotJQL)
	}
}

func TestSearchRecentTickets_ScopedBearerAuth_Success(t *testing.T) {
	var gotAuth, gotJQL, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotJQL = r.URL.Query().Get("jql")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{ //nolint:errcheck
			"issues": []map[string]interface{}{
				{"key": "PROJ-10", "fields": map[string]string{"summary": "Scoped ticket"}},
			},
		})
	}))
	defer server.Close()

	// In scoped mode, server.URL is passed to mock the cloud gateway URL
	c := NewClient(server.URL, "", "cloud-id-12345", "tok-scoped-abc")
	tickets, err := c.SearchRecentTickets("PROJ")
	if err != nil {
		t.Fatalf("SearchRecentTickets: %v", err)
	}
	if len(tickets) != 1 || tickets[0].Key != "PROJ-10" {
		t.Fatalf("unexpected tickets: %+v", tickets)
	}
	if gotPath != "/ex/jira/cloud-id-12345/rest/api/3/search/jql" {
		t.Errorf("expected path /ex/jira/cloud-id-12345/rest/api/3/search/jql, got %q", gotPath)
	}
	wantAuth := "Bearer tok-scoped-abc"
	if gotAuth != wantAuth {
		t.Errorf("Authorization header: want %q, got %q", wantAuth, gotAuth)
	}
	if !strings.Contains(gotJQL, "project = \"PROJ\"") || !strings.Contains(gotJQL, "issuetype = \"Epic\"") {
		t.Errorf("unexpected JQL: %q", gotJQL)
	}
}

func TestSearchRecentTickets_NonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("invalid credentials")) //nolint:errcheck
	}))
	defer server.Close()

	c := NewClient(server.URL, "bot@example.com", "", "bad-token")
	if _, err := c.SearchRecentTickets("PROJ"); err == nil {
		t.Error("expected error on non-200 response")
	}
}

func TestSearchRecentTickets_MalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{not json")) //nolint:errcheck
	}))
	defer server.Close()

	c := NewClient(server.URL, "bot@example.com", "", "tok-123")
	if _, err := c.SearchRecentTickets("PROJ"); err == nil {
		t.Error("expected error on malformed JSON response")
	}
}

func TestSearchRecentTickets_EmptyResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"issues": []interface{}{}}) //nolint:errcheck
	}))
	defer server.Close()

	c := NewClient(server.URL, "bot@example.com", "", "tok-123")
	tickets, err := c.SearchRecentTickets("PROJ")
	if err != nil {
		t.Fatalf("SearchRecentTickets: %v", err)
	}
	if len(tickets) != 0 {
		t.Errorf("expected 0 tickets, got %d", len(tickets))
	}
}

func TestNewClient_TrimsTrailingSlashAndSpaces(t *testing.T) {
	c := NewClient("https://acme.atlassian.net/", "e@e.com", "  cloud-id  ", "t")
	if c.BaseURL != "https://acme.atlassian.net" {
		t.Errorf("expected trailing slash to be trimmed, got %q", c.BaseURL)
	}
	if c.CloudID != "cloud-id" {
		t.Errorf("expected cloudID whitespace to be trimmed, got %q", c.CloudID)
	}
}

func TestExtractCustomFieldValue(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"null", "null", ""},
		{"string", `"Data & AI"`, "Data & AI"},
		{"select_object", `{"value":"Digital"}`, "Digital"},
		{"cascading_select", `{"value":"IT","child":{"value":"ERP"}}`, "IT - ERP"},
		{"named_object", `{"name":"Finance"}`, "Finance"},
		{"multi_select_objects", `[{"value":"A"},{"value":"B"}]`, "A, B"},
		{"multi_select_strings", `["X","Y"]`, "X, Y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractCustomFieldValue([]byte(tc.raw)); got != tc.want {
				t.Errorf("extractCustomFieldValue(%s) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestFetchTicketsByKeys_PostmanPayloadAndBatching(t *testing.T) {
	var seenJQLs []string
	var seenRawQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenJQLs = append(seenJQLs, r.URL.Query().Get("jql"))
		seenRawQueries = append(seenRawQueries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"issues": [
				{
					"expand": "renderedFields,names,schema,operations,editmeta,changelog,versionedRepresentations",
					"id": "253145",
					"self": "https://api.atlassian.com/ex/jira/5e3ef691-2b17-4839-896e-6d003ace88f1/rest/api/3/issue/253145",
					"key": "INT-2780",
					"fields": {
						"summary": "US_SUP_I_5838 Send PO confirmation from INFOR to SAP",
						"issuetype": {
							"name": "Story",
							"id": "10001"
						},
						"customfield_12304": {
							"self": "https://api.atlassian.com/ex/jira/5e3ef691-2b17-4839-896e-6d003ace88f1/rest/api/3/customFieldOption/17550",
							"value": "SET - SUPPLY UPSTREAM",
							"id": "17550"
						}
					}
				}
			],
			"isLast": true
		}`))
	}))
	defer server.Close()

	c := NewClient(server.URL, "", "5e3ef691-2b17-4839-896e-6d003ace88f1", "tok-scoped")
	// Include duplicates and invalid JQL injection attempt + enough valid keys for 2 batches
	keys := []string{"INT-2780", "INT-2780", `BAD" OR 1=1`, ""}
	for i := 1; i <= 55; i++ {
		keys = append(keys, "PRJ-"+string(rune('A'+i%26))+string(rune('0'+i%10)))
	}
	res, err := c.FetchTicketsByKeys(keys)
	if err != nil {
		t.Fatalf("FetchTicketsByKeys: %v", err)
	}
	if len(seenJQLs) != 2 {
		t.Fatalf("expected 2 batch JQL requests (56 valid keys with batch=50), got %d", len(seenJQLs))
	}
	for _, rq := range seenRawQueries {
		if !strings.Contains(rq, "fields=summary,issuetype,customfield_12304") {
			t.Errorf("expected literal comma in fields query param, got %q", rq)
		}
	}
	for _, jql := range seenJQLs {
		if strings.Contains(jql, "BAD") {
			t.Errorf("invalid key leaked into JQL: %q", jql)
		}
	}
	tk, ok := res["INT-2780"]
	if !ok {
		t.Fatal("expected INT-2780 in FetchTicketsByKeys result")
	}
	if tk.DomainCC != "SET - SUPPLY UPSTREAM" {
		t.Errorf("expected DomainCC 'SET - SUPPLY UPSTREAM', got %q", tk.DomainCC)
	}
	if tk.IssueType != "Story" {
		t.Errorf("expected IssueType 'Story', got %q", tk.IssueType)
	}
	if tk.Title != "US_SUP_I_5838 Send PO confirmation from INFOR to SAP" {
		t.Errorf("unexpected summary: %q", tk.Title)
	}
}
