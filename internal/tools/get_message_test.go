package tools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/shouni/ap-mcp-slack/internal/client"
)

// threadServer serves a channel holding one thread: parent 1700000000.000100 with
// two replies. conversations.history only ever sees the parent, as Slack's does.
func threadServer(t *testing.T, repliesStatus string) *mcp.ClientSession {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveUsersInfo(w, r) {
			return
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if got := r.Form.Get("channel"); got != "C0123456789" {
			t.Errorf("%s channel = %q, want C0123456789", r.URL.Path, got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.history":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"parent","ts":"1700000000.000100","thread_ts":"1700000000.000100","reply_count":2,"reactions":[{"name":"tada","count":3,"users":["U002"]}]}],"has_more":true}`))
		case "/conversations.replies":
			if repliesStatus != "" {
				_, _ = w.Write([]byte(`{"ok":false,"error":"` + repliesStatus + `"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"messages":[` +
				`{"type":"message","user":"U001","text":"parent","ts":"1700000000.000100","thread_ts":"1700000000.000100","reply_count":2},` +
				`{"type":"message","user":"U002","text":"first reply","ts":"1700000005.000200","thread_ts":"1700000000.000100"},` +
				`{"type":"message","user":"U003","text":"second reply","ts":"1700000009.000300","thread_ts":"1700000000.000100"}],"has_more":false}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)

	return newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", APIBaseURL: server.URL})
}

func TestGetSlackMessageFromLink(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		args          map[string]any
		wantText      string
		wantThreadLen int
	}{
		{
			name:     "top-level message",
			args:     map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000000000100"},
			wantText: "parent",
		},
		{
			name:     "thread reply",
			args:     map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000005000200?thread_ts=1700000000.000100&cid=C0123456789"},
			wantText: "first reply",
		},
		{
			name:          "reply with its thread",
			args:          map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000009000300?thread_ts=1700000000.000100", "include_thread": true},
			wantText:      "second reply",
			wantThreadLen: 2,
		},
		{
			name:          "parent with its thread by channel and ts",
			args:          map[string]any{"channel_id": "C0123456789", "ts": "1700000000.000100", "include_thread": true},
			wantText:      "parent",
			wantThreadLen: 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var out GetSlackMessageOutput
			result := callTool(t, threadServer(t, ""), "get_slack_message", tc.args, &out)
			if result.IsError {
				t.Fatalf("get_slack_message error: %+v", result.Content)
			}
			if out.Message == nil || out.Message.Text != tc.wantText || out.Note != "" {
				t.Fatalf("output = %+v, want message %q and no note", out, tc.wantText)
			}
			if out.ChannelID != "C0123456789" {
				t.Errorf("channel_id = %q", out.ChannelID)
			}
			if out.Users[out.Message.User] == "" {
				t.Errorf("users = %v, want the author %s named", out.Users, out.Message.User)
			}
			if tc.wantThreadLen == 0 {
				if out.Thread != nil {
					t.Errorf("thread = %+v, want none without include_thread", out.Thread)
				}
				return
			}
			if out.Thread == nil || len(out.Thread.Messages) != tc.wantThreadLen || out.ThreadTS != "1700000000.000100" {
				t.Fatalf("thread_ts = %q, thread = %+v, want %d messages of 1700000000.000100", out.ThreadTS, out.Thread, tc.wantThreadLen)
			}
			for _, m := range out.Thread.Messages {
				if m.TS == out.Message.TS {
					t.Errorf("thread repeats the message %s already under message", m.TS)
				}
			}
		})
	}
}

func TestGetSlackMessageReturnsReactions(t *testing.T) {
	t.Parallel()

	var out GetSlackMessageOutput
	callTool(t, threadServer(t, ""), "get_slack_message", map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000000000100"}, &out)
	if out.Message == nil || len(out.Message.Reactions) != 1 || out.Message.Reactions[0] != (client.MessageReaction{Name: "tada", Count: 3}) {
		t.Fatalf("message = %+v, want one tada reaction with count 3", out.Message)
	}
}

// TestGetSlackMessageMissIsNotAnError pins that "no message at this ts" is an answer
// with a note, not a failed call, matching how update/delete previews report it.
func TestGetSlackMessageMissIsNotAnError(t *testing.T) {
	t.Parallel()

	var out GetSlackMessageOutput
	result := callTool(t, threadServer(t, "thread_not_found"), "get_slack_message",
		map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000099000000"}, &out)
	if result.IsError {
		t.Fatalf("get_slack_message error: %+v", result.Content)
	}
	if out.Message != nil || out.Note != messageNoteNotFound {
		t.Fatalf("output = %+v, want no message and the not-found note", out)
	}
}

// TestGetSlackMessageKeepsMessageWhenThreadFails pins that a thread that cannot be
// read does not cost the caller the message that was.
func TestGetSlackMessageKeepsMessageWhenThreadFails(t *testing.T) {
	t.Parallel()

	var out GetSlackMessageOutput
	result := callTool(t, threadServer(t, "ratelimited"), "get_slack_message",
		map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000000000100", "include_thread": true}, &out)
	if result.IsError {
		t.Fatalf("get_slack_message error: %+v", result.Content)
	}
	if out.Message == nil || out.Thread != nil || !strings.HasPrefix(out.Note, messageNoteThreadUnread) {
		t.Fatalf("output = %+v, want the message, no thread and a thread note", out)
	}
}

func TestGetSlackMessageRejectsBadInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args map[string]any
	}{
		{name: "nothing given", args: map[string]any{}},
		{name: "url and ts", args: map[string]any{"url": "https://example.slack.com/archives/C0123456789/p1700000000000100", "ts": "1700000000.000100"}},
		{name: "not a message link", args: map[string]any{"url": "https://example.com/archives/C0123456789/p1700000000000100"}},
		{name: "ts without any channel", args: map[string]any{"ts": "1700000000.000100"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", APIBaseURL: "http://127.0.0.1:0"})
			if result := callTool(t, session, "get_slack_message", tc.args, nil); !result.IsError {
				t.Fatalf("get_slack_message(%v) succeeded, want an error", tc.args)
			}
		})
	}
}
