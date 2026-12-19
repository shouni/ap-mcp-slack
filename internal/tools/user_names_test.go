package tools

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shouni/ap-mcp-slack/internal/client"
)

// serveUsersInfo answers users.info for test servers: every ID is a user named
// "Name <ID>", except U404, which does not exist. It reports whether it answered.
func serveUsersInfo(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/users.info" {
		return false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return true
	}
	id := r.Form.Get("user")
	w.Header().Set("Content-Type", "application/json")
	if id == "U404" {
		_, _ = w.Write([]byte(`{"ok":false,"error":"user_not_found"}`))
		return true
	}
	_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"` + id + `","name":"handle","real_name":"Real","profile":{"display_name":"Name ` + id + `"}}}`))
	return true
}

// historySession serves one history page naming U001 (author), U002 (replier) and
// U003 and U404 (mentioned), and counts the users.info calls it gets.
func historySession(t *testing.T, usersInfoError string) (*client.SlackClientConfig, *atomic.Int32) {
	t.Helper()

	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users.info" {
			lookups.Add(1)
			if usersInfoError != "" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":false,"error":"` + usersInfoError + `"}`))
				return
			}
			serveUsersInfo(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[` +
			`{"type":"message","user":"U001","text":"ask <@U003> and <@U404>","ts":"1700000000.000100","reply_count":1,"reply_users":["U002"]},` +
			`{"type":"message","subtype":"bot_message","bot_id":"B001","text":"bot","ts":"1700000001.000100"}],"has_more":false}`))
	}))
	t.Cleanup(server.Close)

	return &client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL}, &lookups
}

func TestHistoryNamesUsersOnceEach(t *testing.T) {
	t.Parallel()

	cfg, lookups := historySession(t, "")
	session := newTestSession(t, *cfg)

	var out GetSlackMessagesOutput
	callTool(t, session, "get_slack_channel_history", map[string]any{}, &out)
	want := map[string]string{"U001": "Name U001", "U002": "Name U002", "U003": "Name U003"}
	if !maps.Equal(out.Users, want) || out.UsersNote != "" {
		t.Fatalf("users = %v, users_note = %q, want %v and no note (U404 does not exist)", out.Users, out.UsersNote, want)
	}
	if got := lookups.Load(); got != 4 {
		t.Errorf("users.info calls = %d, want 4 (one per distinct user, none for the bot)", got)
	}

	// A second call in the same session answers from the cache, the missing user included.
	callTool(t, session, "get_slack_channel_history", map[string]any{}, &out)
	if got := lookups.Load(); got != 4 || !maps.Equal(out.Users, want) {
		t.Errorf("after a second call: users.info calls = %d, users = %v, want 4 and the same names", got, out.Users)
	}
}

func TestHistoryWithoutResolveUsersLooksNothingUp(t *testing.T) {
	t.Parallel()

	cfg, lookups := historySession(t, "")
	var out GetSlackMessagesOutput
	callTool(t, newTestSession(t, *cfg), "get_slack_channel_history", map[string]any{"resolve_users": false}, &out)
	if out.Users != nil || out.UsersNote != "" || lookups.Load() != 0 {
		t.Fatalf("users = %v, users_note = %q, users.info calls = %d, want none", out.Users, out.UsersNote, lookups.Load())
	}
}

// TestHistoryWithoutUsersReadScopeStillAnswers pins that a token that cannot look
// users up still gets its messages, with a note saying why the names are missing.
func TestHistoryWithoutUsersReadScopeStillAnswers(t *testing.T) {
	t.Parallel()

	cfg, lookups := historySession(t, "missing_scope")
	var out GetSlackMessagesOutput
	result := callTool(t, newTestSession(t, *cfg), "get_slack_channel_history", map[string]any{}, &out)
	if result.IsError {
		t.Fatalf("get_slack_channel_history error: %+v", result.Content)
	}
	if out.Count != 2 || out.Users != nil || !strings.Contains(out.UsersNote, "missing_scope") {
		t.Fatalf("count = %d, users = %v, users_note = %q, want the messages, no names and a note", out.Count, out.Users, out.UsersNote)
	}
	if got := lookups.Load(); got != 1 {
		t.Errorf("users.info calls = %d, want 1: the first failure stops the lookups", got)
	}
}
