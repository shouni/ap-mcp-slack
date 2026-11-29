package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestListUsers(t *testing.T) {
	t.Parallel()

	type request struct {
		Cursor string
		Limit  string
		Token  string
	}
	var requests []request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.list" {
			t.Fatalf("path = %s, want /users.list", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		requests = append(requests, request{
			Cursor: r.Form.Get("cursor"),
			Limit:  r.Form.Get("limit"),
			Token:  r.Form.Get("token"),
		})

		w.Header().Set("Content-Type", "application/json")
		switch r.Form.Get("cursor") {
		case "":
			_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U002","name":"zeta","real_name":"Zeta Z"},{"id":"U001","name":"alpha","real_name":"Alpha A"}],"response_metadata":{"next_cursor":"cursor-2"}}`))
		case "cursor-2":
			_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U003","name":"beta","real_name":"Beta B"}],"response_metadata":{"next_cursor":""}}`))
		default:
			t.Fatalf("unexpected cursor %q", r.Form.Get("cursor"))
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: 3})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if !resp.OK || resp.Count != 3 || resp.NextCursor != "" {
		t.Fatalf("response = %+v", resp)
	}
	wantIDs := []string{"U002", "U001", "U003"}
	for i, want := range wantIDs {
		if resp.Users[i].ID != want {
			t.Fatalf("users = %+v, want id %q at %d", resp.Users, want, i)
		}
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %+v, want 2 requests", requests)
	}
	if requests[0].Token != "xoxp-test" {
		t.Fatalf("first request = %+v", requests[0])
	}
	if requests[1].Cursor != "cursor-2" {
		t.Fatalf("second request = %+v", requests[1])
	}
}

// TestListUsersLimitDoesNotSkipPastUnreturnedUsers pins that a small limit cannot lose
// users. Slack's cursor resumes after the whole page, so truncating a page mid-way and
// still handing back that cursor would make the skipped members unreachable: paging
// with the returned next_cursor would jump straight over them. The page request is
// therefore narrowed to the outstanding shortfall, and whatever a page does return is
// kept even if it overshoots limit.
func TestListUsersLimitDoesNotSkipPastUnreturnedUsers(t *testing.T) {
	t.Parallel()

	var gotLimits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotLimits = append(gotLimits, r.Form.Get("limit"))

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[
			{"id":"U001","name":"alpha"},
			{"id":"U002","name":"beta"}
		],"response_metadata":{"next_cursor":"cursor-2"}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: 2})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if len(gotLimits) != 1 || gotLimits[0] != "2" {
		t.Fatalf("requested limits = %v, want a single page asking for 2", gotLimits)
	}
	// Both members of the page Slack actually returned must come back, since
	// next_cursor resumes past all of them.
	if resp.Count != 2 || resp.Users[0].ID != "U001" || resp.Users[1].ID != "U002" {
		t.Fatalf("users = %+v, want both members of the fetched page", resp.Users)
	}
	if resp.NextCursor != "cursor-2" {
		t.Fatalf("next_cursor = %q, want cursor-2", resp.NextCursor)
	}
}

// TestListUsersKeepsOverfullPage covers Slack returning more than was asked for, which
// its pagination guide permits: the surplus is kept rather than dropped, because the
// cursor moves past it either way.
func TestListUsersKeepsOverfullPage(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[
			{"id":"U001","name":"alpha"},
			{"id":"U002","name":"beta"},
			{"id":"U003","name":"gamma"}
		],"response_metadata":{"next_cursor":"cursor-2"}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: 1})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if resp.Count != 3 {
		t.Fatalf("count = %d, want all 3 members Slack returned: %+v", resp.Count, resp.Users)
	}
	if resp.NextCursor != "cursor-2" {
		t.Fatalf("next_cursor = %q, want cursor-2", resp.NextCursor)
	}
}

// TestListUsersStopsAtPageBudget covers a filter that matches nothing: limit is never
// reached, so without a page bound one tool call would walk the entire workspace. The
// per-request timeout does not help — it bounds each request, not how many are made.
// Stopping is not an error: the resume cursor comes back as usual, so a caller who wants
// to keep going just calls again with it.
func TestListUsersStopsAtPageBudget(t *testing.T) {
	t.Parallel()

	var pages int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pages++
		w.Header().Set("Content-Type", "application/json")
		// Always another page, never a member the query can match.
		_, _ = fmt.Fprintf(w,
			`{"ok":true,"members":[{"id":"U%d","name":"member-%d"}],"response_metadata":{"next_cursor":"cursor-%d"}}`,
			pages, pages, pages+1)
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Query: "no-such-person"})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if pages != maxListPages {
		t.Fatalf("requests = %d, want the walk bounded at %d pages", pages, maxListPages)
	}
	if resp.Count != 0 {
		t.Fatalf("count = %d, want 0 matches: %+v", resp.Count, resp.Users)
	}
	if resp.NextCursor == "" {
		t.Fatal("next_cursor = \"\", want a resume cursor so the caller can continue")
	}
}

func TestListUsersExcludesDeletedByDefault(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.list" {
			t.Fatalf("path = %s, want /users.list", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U001","name":"alpha","deleted":false},{"id":"U999","name":"ghost","deleted":true},{"id":"U002","name":"beta","deleted":false}],"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})

	resp, err := client.ListUsers(context.Background(), ListUsersOptions{})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if resp.Count != 2 {
		t.Fatalf("count = %d, want 2 (deleted excluded): %+v", resp.Count, resp.Users)
	}

	resp, err = client.ListUsers(context.Background(), ListUsersOptions{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if resp.Count != 3 {
		t.Fatalf("count = %d, want 3 (deleted included): %+v", resp.Count, resp.Users)
	}
}

func TestListUsersQueryFilter(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U001","name":"alice","real_name":"Alice A","profile":{"display_name":"Ali","email":"alice@example.com"}},{"id":"U002","name":"bob","real_name":"Bob B","profile":{"display_name":"Bobby","email":"bob@example.com"}}],"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Query: "ALI"})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if resp.Count != 1 || resp.Users[0].ID != "U001" {
		t.Fatalf("users = %+v, want only U001 (alice)", resp.Users)
	}
}

func TestListUsersValidatesInputs(t *testing.T) {
	t.Parallel()

	client := NewSlackClientWithConfig(SlackClientConfig{})
	if _, err := client.ListUsers(context.Background(), ListUsersOptions{}); err == nil {
		t.Fatal("ListUsers() error = nil, want token error")
	}

	client = NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test"})
	if _, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: -1}); err == nil {
		t.Fatal("ListUsers() error = nil, want limit error")
	}
	if _, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: maxUserListLimit + 1}); err == nil {
		t.Fatal("ListUsers() error = nil, want limit error")
	}
}

func TestLookupUserByEmail(t *testing.T) {
	t.Parallel()

	var gotEmail string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.lookupByEmail" {
			t.Fatalf("path = %s, want /users.lookupByEmail", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		gotEmail = r.Form.Get("email")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U001","name":"alice","real_name":"Alice A","profile":{"display_name":"Ali","email":"alice@example.com"}}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	user, err := client.LookupUserByEmail(context.Background(), " alice@example.com ")
	if err != nil {
		t.Fatalf("LookupUserByEmail() error = %v", err)
	}
	if user.ID != "U001" || user.Email != "alice@example.com" || user.DisplayName != "Ali" {
		t.Fatalf("user = %+v", user)
	}
	if gotEmail != "alice@example.com" {
		t.Fatalf("email sent = %q, want trimmed email", gotEmail)
	}
}

func TestLookupUserByEmailNotFound(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"users_not_found"}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	if _, err := client.LookupUserByEmail(context.Background(), "nobody@example.com"); err == nil {
		t.Fatal("LookupUserByEmail() error = nil, want users_not_found error")
	}
}

func TestLookupUserByEmailRequiresTokenAndEmail(t *testing.T) {
	t.Parallel()

	client := NewSlackClientWithConfig(SlackClientConfig{})
	if _, err := client.LookupUserByEmail(context.Background(), "alice@example.com"); err == nil {
		t.Fatal("LookupUserByEmail() error = nil, want token error")
	}

	client = NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test"})
	if _, err := client.LookupUserByEmail(context.Background(), "  "); err == nil {
		t.Fatal("LookupUserByEmail() error = nil, want email error")
	}
}

func TestResolveUserByEmail(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.lookupByEmail" {
			t.Fatalf("path = %s, want /users.lookupByEmail", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U001","name":"alice","real_name":"Alice A","profile":{"display_name":"Ali","email":"alice@example.com"}}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "", "alice@example.com", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusFound || resp.User == nil || resp.User.ID != "U001" || resp.Mention != "<@U001>" {
		t.Fatalf("response = %+v", resp)
	}
}

func TestResolveUserByEmailNotFound(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"users_not_found"}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "", "nobody@example.com", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusNotFound || resp.User != nil {
		t.Fatalf("response = %+v", resp)
	}
}

func newResolveByNameTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.list" {
			t.Fatalf("path = %s, want /users.list", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[
			{"id":"U001","name":"alice","real_name":"Alice Smith","profile":{"display_name":"Alice"}},
			{"id":"U002","name":"alice.wong","real_name":"Alice Wong","profile":{"display_name":"AWong"}},
			{"id":"U003","name":"bob","real_name":"Bob Lee","profile":{"display_name":"Bobby"}}
		],"response_metadata":{"next_cursor":""}}`))
	}))
}

func TestResolveUserByNameExactMatch(t *testing.T) {
	t.Parallel()

	server := newResolveByNameTestServer(t)
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "alice", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusFound || resp.User == nil || resp.User.ID != "U001" || resp.Mention != "<@U001>" {
		t.Fatalf("response = %+v", resp)
	}
}

func TestResolveUserByNamePartialMatchIsAmbiguous(t *testing.T) {
	t.Parallel()

	server := newResolveByNameTestServer(t)
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "ali", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusAmbiguous || len(resp.Candidates) != 2 {
		t.Fatalf("response = %+v", resp)
	}
}

func TestResolveUserByNameNotFound(t *testing.T) {
	t.Parallel()

	server := newResolveByNameTestServer(t)
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "zzz-nobody", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusNotFound || resp.User != nil || resp.Candidates != nil {
		t.Fatalf("response = %+v", resp)
	}
}

// TestResolveUserByNameReportsTruncatedSearch covers a workspace larger than
// resolveUserSearchCap: the scan stops early, so a "not_found" only means "not among
// those searched". Without search_truncated a caller would read that as "this person is
// not in the workspace" and act on it.
func TestResolveUserByNameReportsTruncatedSearch(t *testing.T) {
	t.Parallel()

	var page int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		limit, err := strconv.Atoi(r.Form.Get("limit"))
		if err != nil {
			t.Fatalf("limit = %q: %v", r.Form.Get("limit"), err)
		}
		page++

		members := make([]string, 0, limit)
		for i := range limit {
			members = append(members, fmt.Sprintf(`{"id":"U%d-%d","name":"member-%d-%d"}`, page, i, page, i))
		}
		w.Header().Set("Content-Type", "application/json")
		// Never runs out of pages, so the cap is what stops the scan.
		_, _ = fmt.Fprintf(w, `{"ok":true,"members":[%s],"response_metadata":{"next_cursor":"cursor-%d"}}`,
			strings.Join(members, ","), page+1)
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "zzz-nobody", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusNotFound {
		t.Fatalf("status = %q, want not_found", resp.Status)
	}
	if !resp.SearchTruncated {
		t.Fatal("SearchTruncated = false, want true when the cap stopped the scan")
	}
}

// TestResolveUserByNameExactMatchIsNotTruncated pins that an exact hit is reported as
// trustworthy even from a capped scan: no unscanned member could have matched better.
func TestResolveUserByNameExactMatchIsNotTruncated(t *testing.T) {
	t.Parallel()

	server := newResolveByNameTestServer(t)
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "alice", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.SearchTruncated {
		t.Fatalf("SearchTruncated = true, want false for a fully scanned workspace: %+v", resp)
	}
}

func TestResolveUserRequiresTokenAndNameOrEmail(t *testing.T) {
	t.Parallel()

	client := NewSlackClientWithConfig(SlackClientConfig{})
	if _, err := client.ResolveUser(context.Background(), "alice", "", ""); err == nil {
		t.Fatal("ResolveUser() error = nil, want token error")
	}

	client = NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test"})
	if _, err := client.ResolveUser(context.Background(), " ", " ", ""); err == nil {
		t.Fatal("ResolveUser() error = nil, want name/email error")
	}
}

func TestResolveMentions(t *testing.T) {
	t.Parallel()

	var gotUsers []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users.info" {
			t.Fatalf("path = %s, want /users.info", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		user := r.Form.Get("user")
		gotUsers = append(gotUsers, user)
		w.Header().Set("Content-Type", "application/json")
		switch user {
		case "U001":
			_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U001","name":"alice","real_name":"Alice A","profile":{"display_name":"Ali"}}}`))
		case "U002":
			_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U002","name":"bob","real_name":"Bob B","profile":{"display_name":"Bobby"}}}`))
		default:
			t.Fatalf("unexpected user %q", user)
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	mentions, err := client.ResolveMentions(context.Background(), []string{"U001", " ", "U002"})
	if err != nil {
		t.Fatalf("ResolveMentions() error = %v", err)
	}
	if len(mentions) != 2 {
		t.Fatalf("mentions = %+v, want 2 (blank entry skipped)", mentions)
	}
	if mentions[0].ID != "U001" || mentions[0].DisplayName != "Ali" || mentions[0].Mention != "<@U001>" {
		t.Fatalf("mentions[0] = %+v", mentions[0])
	}
	if mentions[1].ID != "U002" || mentions[1].DisplayName != "Bobby" || mentions[1].Mention != "<@U002>" {
		t.Fatalf("mentions[1] = %+v", mentions[1])
	}
	if len(gotUsers) != 2 {
		t.Fatalf("requests = %+v, want 2 users.info calls", gotUsers)
	}
}

func TestResolveMentionsRequiresToken(t *testing.T) {
	t.Parallel()

	client := NewSlackClientWithConfig(SlackClientConfig{})
	if _, err := client.ResolveMentions(context.Background(), []string{"U001"}); err == nil {
		t.Fatal("ResolveMentions() error = nil, want token error")
	}
}

// TestListUsersReturnsPartialOnRateLimit mirrors the channel-listing contract on the
// users walk: a mid-walk 429 hands back the members already fetched with the refused
// page's cursor and Slack's retry-after, instead of discarding them as an error.
func TestListUsersReturnsPartialOnRateLimit(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		switch r.Form.Get("cursor") {
		case "":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U001","name":"alpha"}],"response_metadata":{"next_cursor":"cursor-2"}}`))
		case "cursor-2":
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			t.Fatalf("unexpected cursor %q", r.Form.Get("cursor"))
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{})
	if err != nil {
		t.Fatalf("ListUsers() error = %v, want the fetched pages back", err)
	}
	if resp.Count != 1 || resp.Users[0].ID != "U001" {
		t.Fatalf("response = %+v, want the one user fetched before the rate limit", resp)
	}
	if resp.NextCursor != "cursor-2" || resp.RetryAfterSeconds != 12 {
		t.Fatalf("next_cursor = %q retry_after_seconds = %d, want cursor-2 and 12", resp.NextCursor, resp.RetryAfterSeconds)
	}
}

// TestResolveUserByNameReportsTruncationOnRateLimit pins that a rate-limited name
// scan degrades exactly like a capped one: the part that was searched is used, and
// search_truncated marks the answer as covering only that part. Reporting the 429 as
// an error instead would make resolution flaky under load for no safety gain, and
// omitting the flag would pass off a partial scan as a definitive not_found.
func TestResolveUserByNameReportsTruncationOnRateLimit(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		switch r.Form.Get("cursor") {
		case "":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U001","name":"alpha"}],"response_metadata":{"next_cursor":"cursor-2"}}`))
		case "cursor-2":
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			t.Fatalf("unexpected cursor %q", r.Form.Get("cursor"))
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.ResolveUser(context.Background(), "bob", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v, want a truncated not_found", err)
	}
	if resp.Status != ResolveUserStatusNotFound {
		t.Fatalf("status = %q, want %q", resp.Status, ResolveUserStatusNotFound)
	}
	if !resp.SearchTruncated {
		t.Fatal("search_truncated = false, want true: the rate limit stopped the scan early")
	}
}

// TestListUsersQueryAsksForWholePages: with a query few members of a page are kept, and
// narrowing each request to the shortfall kept a limit-1 call at 1 member a request, 20
// members in all. A query therefore asks for whole pages.
func TestListUsersQueryAsksForWholePages(t *testing.T) {
	t.Parallel()

	var gotLimits []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotLimits = append(gotLimits, r.Form.Get("limit"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[{"id":"U001","name":"alpha"},{"id":"U002","name":"beta"}],"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test", APIBaseURL: server.URL})
	resp, err := client.ListUsers(context.Background(), ListUsersOptions{Limit: 1, Query: "beta"})
	if err != nil {
		t.Fatalf("ListUsers() error = %v", err)
	}
	if len(gotLimits) != 1 || gotLimits[0] != strconv.Itoa(userListPageSize) {
		t.Fatalf("requested limits = %v, want one whole page of %d", gotLimits, userListPageSize)
	}
	if resp.Count != 1 || resp.Users[0].ID != "U002" {
		t.Fatalf("users = %+v, want the one match", resp.Users)
	}
}

// TestResolveUserCapsTheCandidates: a short name can match thousands of members by
// substring; the answer lists maxResolveCandidates and says how many it left out.
func TestResolveUserCapsTheCandidates(t *testing.T) {
	t.Parallel()

	var members []string
	for i := range maxResolveCandidates + 5 {
		members = append(members, fmt.Sprintf(`{"id":"U%03d","name":"sam%d"}`, i, i))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"members":[` + strings.Join(members, ",") + `],"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test", APIBaseURL: server.URL})
	resp, err := client.ResolveUser(context.Background(), "sam", "", "")
	if err != nil {
		t.Fatalf("ResolveUser() error = %v", err)
	}
	if resp.Status != ResolveUserStatusAmbiguous || len(resp.Candidates) != maxResolveCandidates || resp.CandidatesOmitted != 5 {
		t.Fatalf("status = %q, %d candidates, %d omitted; want ambiguous, %d and 5", resp.Status, len(resp.Candidates), resp.CandidatesOmitted, maxResolveCandidates)
	}
}
