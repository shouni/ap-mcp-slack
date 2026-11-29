package tools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/shouni/ap-mcp-slack/internal/client"
)

// TestPostSlackMessageWithoutConfirmReturnsPreview pins the confirm gate on the
// webhook path: an unconfirmed call must send nothing and still hand back the exact
// payload a confirmed one would deliver, source-label footer included. There is no
// separate preview tool, so this response is the only preview a caller ever sees.
func TestPostSlackMessageWithoutConfirmReturnsPreview(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{
		WebhookURL:  "https://hooks.slack.com/services/T/B/X",
		SourceLabel: "ap-mcp-slack (MCP) 経由",
	})

	var out PostSlackMessageOutput
	result := callTool(t, session, "post_slack_message", map[string]any{
		"text": "*hello*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if !out.OK || out.Posted || out.Payload.Text != "*hello*" {
		t.Fatalf("out = %+v, want a preview-only, unposted response", out)
	}
	if len(out.Payload.Blocks) != 2 {
		t.Fatalf("Blocks = %+v, want section+context (source label)", out.Payload.Blocks)
	}
}

func TestPostSlackMessageMentionsArePrependedToText(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{
		WebhookURL: "https://hooks.slack.com/services/T/B/X",
	})

	var out PostSlackMessageOutput
	result := callTool(t, session, "post_slack_message", map[string]any{
		"text":     "*hello*",
		"mentions": []string{"U001", "U002"},
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if len(out.Mentions) != 2 || out.Mentions[0] != "U001" || out.Mentions[1] != "U002" {
		t.Fatalf("out.Mentions = %+v", out.Mentions)
	}
	if out.Payload.Text != "<@U001> <@U002>\n*hello*" {
		t.Fatalf("out.Payload.Text = %q, want mention prefix", out.Payload.Text)
	}
}

func TestPostSlackMessageRequiresText(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{WebhookURL: "https://hooks.slack.com/services/T/B/X"})

	result := callTool(t, session, "post_slack_message", map[string]any{}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want error for missing text")
	}
}

func TestPostSlackMessageRejectsMentionsWithBlocks(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{WebhookURL: "https://hooks.slack.com/services/T/B/X"})

	result := callTool(t, session, "post_slack_message", map[string]any{
		"text":     "hello",
		"mentions": []string{"U001"},
		"blocks": []map[string]any{
			{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": "hello"}},
		},
	}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want mentions+blocks rejection")
	}
}

func TestPostSlackMessageAsUserPreviewResolvesMentionsAndThreadParent(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		case "/users.info":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}
			switch r.Form.Get("user") {
			case "U001":
				_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U001","name":"alice","real_name":"Alice A"}}`))
			default:
				t.Fatalf("unexpected user %q", r.Form.Get("user"))
			}
		case "/conversations.replies":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U002","text":"parent message","ts":"1700000000.000100"}],"has_more":false}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out PostSlackMessageAsUserOutput
	result := callTool(t, session, "post_slack_message_as_user", map[string]any{
		"text":      "*hello*",
		"mentions":  []string{"U001"},
		"thread_ts": "1700000000.000100",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if out.Posted || out.ChannelName != "general" {
		t.Fatalf("out.Posted = %v, out.ChannelName = %q, want an unposted preview for #general", out.Posted, out.ChannelName)
	}
	if len(out.Mentions) != 1 || out.Mentions[0].ID != "U001" || out.Mentions[0].RealName != "Alice A" || out.Mentions[0].Mention != "<@U001>" {
		t.Fatalf("out.Mentions = %+v", out.Mentions)
	}
	if out.ThreadParent == nil || out.ThreadParent.Text != "parent message" || out.ThreadParent.User != "U002" {
		t.Fatalf("out.ThreadParent = %+v", out.ThreadParent)
	}
	if out.Payload.Text != "<@U001>\n*hello*" {
		t.Fatalf("out.Payload.Text = %q, want mention prefix", out.Payload.Text)
	}
}

func TestPostSlackMessageAsUserRequiresChannel(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test"})

	result := callTool(t, session, "post_slack_message_as_user", map[string]any{"text": "hello"}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want channel_id error")
	}
}

// TestPostSlackMessageAsUserWithoutConfirmDoesNotPost pins the confirm gate on the Web
// API path, including the source-label footer the preview must show: this response is
// the only preview a caller gets, so anything missing from it is something a human
// approves without seeing.
func TestPostSlackMessageAsUserWithoutConfirmDoesNotPost(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat.postMessage" {
			t.Fatal("chat.postMessage called without confirm=true")
		}
		if r.URL.Path != "/conversations.info" {
			t.Fatalf("path = %s, want /conversations.info", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
		SourceLabel:      "ap-mcp-slack (MCP) 経由",
	})

	var out PostSlackMessageAsUserOutput
	result := callTool(t, session, "post_slack_message_as_user", map[string]any{
		"text": "*hello*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if !out.OK || out.Posted || out.ChannelID != "C123" || out.ChannelName != "general" || out.TS != "" {
		t.Fatalf("out = %+v, want a preview-only, unposted response", out)
	}
	if out.Payload.Text != "*hello*" || len(out.Payload.Blocks) != 2 {
		t.Fatalf("out.Payload = %+v, want the text plus section+context (source label)", out.Payload)
	}
}

func TestPostSlackMessageAsUser(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		case "/chat.postMessage":
			_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1700000000.000100"}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out PostSlackMessageAsUserOutput
	result := callConfirmed(t, session, "post_slack_message_as_user", map[string]any{
		"text": "*hello*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if !out.OK || !out.Posted || out.ChannelID != "C123" || out.TS != "1700000000.000100" {
		t.Fatalf("out = %+v", out)
	}
}

// targetSession starts a Slack API stub that can resolve a channel and the message at
// targetTS, and returns a session against it plus a counter of the write calls
// (chat.update / chat.delete) it received, so tests can assert that an unconfirmed
// call performed no write at all.
func targetSession(t *testing.T, targetTS string) (*mcp.ClientSession, *atomic.Int32) {
	t.Helper()

	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		case "/conversations.history":
			_, _ = w.Write(fmt.Appendf(nil,
				`{"ok":true,"messages":[{"type":"message","user":"U001","text":"original body","ts":%q}],"has_more":false}`,
				targetTS))
		case "/chat.update":
			writes.Add(1)
			_, _ = w.Write(fmt.Appendf(nil, `{"ok":true,"channel":"C123","ts":%q,"text":"*updated*"}`, targetTS))
		case "/chat.delete":
			writes.Add(1)
			_, _ = w.Write(fmt.Appendf(nil, `{"ok":true,"channel":"C123","ts":%q}`, targetTS))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			_, _ = w.Write([]byte(`{"ok":false,"error":"unexpected"}`))
		}
	}))
	t.Cleanup(server.Close)

	return newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	}), &writes
}

func TestUpdateSlackMessageWithoutConfirmDoesNotUpdate(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	var out UpdateSlackMessageOutput
	result := callTool(t, session, "update_slack_message", map[string]any{
		"ts":   ts,
		"text": "*updated*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if out.Updated || writes.Load() != 0 {
		t.Fatalf("out.Updated = %v, chat.update calls = %d, want an unconfirmed no-op", out.Updated, writes.Load())
	}
	if out.Current == nil || out.Current.Text != "original body" {
		t.Fatalf("out.Current = %+v, want the pre-update body", out.Current)
	}
	if out.ChannelName != "general" || out.Text != "*updated*" {
		t.Fatalf("out = %+v, want the resolved channel and the proposed new text", out)
	}
}

func TestUpdateSlackMessage(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	var out UpdateSlackMessageOutput
	result := callConfirmed(t, session, "update_slack_message", map[string]any{
		"ts":   ts,
		"text": "*updated*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if !out.OK || !out.Updated || out.ChannelID != "C123" || out.TS != ts || out.Text != "*updated*" {
		t.Fatalf("out = %+v", out)
	}
	if writes.Load() != 1 {
		t.Fatalf("chat.update calls = %d, want 1", writes.Load())
	}
}

// TestUpdateSlackMessagePreviewShowsBlocksOnlyReplacement covers a blocks-only update:
// text is empty, so the resolved payload is the only thing that can tell a human what
// the message is about to be overwritten with. Reporting just text here would ask them
// to approve an apparently blank replacement.
func TestUpdateSlackMessagePreviewShowsBlocksOnlyReplacement(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	var out UpdateSlackMessageOutput
	result := callTool(t, session, "update_slack_message", map[string]any{
		"ts": ts,
		"blocks": []map[string]any{
			{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": "new body"}},
		},
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if out.Updated || writes.Load() != 0 {
		t.Fatalf("out.Updated = %v, chat.update calls = %d, want an unconfirmed no-op", out.Updated, writes.Load())
	}
	if out.Current == nil || out.Current.Text != "original body" {
		t.Fatalf("out.Current = %+v, want the pre-update body", out.Current)
	}
	if len(out.Payload.Blocks) != 1 {
		t.Fatalf("out.Payload.Blocks = %+v, want the replacement blocks", out.Payload.Blocks)
	}
	if got := out.Payload.Blocks[0]["type"]; got != "section" {
		t.Fatalf("out.Payload.Blocks[0] = %+v, want the section block passed in", out.Payload.Blocks[0])
	}
}

func TestUpdateSlackMessageAllowsAttachmentsOnly(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	result := callConfirmed(t, session, "update_slack_message", map[string]any{
		"ts": ts,
		"attachments": []map[string]any{
			{"fallback": "fallback text", "text": "attachment text"},
		},
	}, nil)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want attachments-only update to succeed, content = %+v", result.Content)
	}
	if writes.Load() != 1 {
		t.Fatalf("chat.update calls = %d, want 1", writes.Load())
	}
}

func TestUpdateSlackMessageRequiresTS(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123"})

	result := callTool(t, session, "update_slack_message", map[string]any{"text": "hi"}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want ts required error")
	}
}

func TestUpdateSlackMessageRequiresContent(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123"})

	result := callTool(t, session, "update_slack_message", map[string]any{"ts": "1700000000.000100"}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want text/blocks/attachments required error")
	}
}

func TestDeleteSlackMessageWithoutConfirmDoesNotDelete(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	var out DeleteSlackMessageOutput
	result := callTool(t, session, "delete_slack_message", map[string]any{"ts": ts}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if out.Deleted || writes.Load() != 0 {
		t.Fatalf("out.Deleted = %v, chat.delete calls = %d, want an unconfirmed no-op", out.Deleted, writes.Load())
	}
	if out.Target == nil || out.Target.Text != "original body" {
		t.Fatalf("out.Target = %+v, want the message that would be deleted", out.Target)
	}
	if out.ChannelName != "general" {
		t.Fatalf("out.ChannelName = %q, want general", out.ChannelName)
	}
}

func TestDeleteSlackMessage(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	session, writes := targetSession(t, ts)

	var out DeleteSlackMessageOutput
	result := callConfirmed(t, session, "delete_slack_message", map[string]any{
		"ts": ts,
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if !out.OK || !out.Deleted || out.ChannelID != "C123" || out.TS != ts {
		t.Fatalf("out = %+v", out)
	}
	if writes.Load() != 1 {
		t.Fatalf("chat.delete calls = %d, want 1", writes.Load())
	}
}

// TestDeleteSlackMessagePreviewReportsUnreadableTarget covers the token that may
// delete but not read history: the delete must stay available, with the missing old
// content called out rather than silently rendered as an empty message.
func TestDeleteSlackMessagePreviewReportsUnreadableTarget(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out DeleteSlackMessageOutput
	result := callTool(t, session, "delete_slack_message", map[string]any{"ts": "1700000000.000100"}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want a preview despite the unreadable target, content = %+v", result.Content)
	}
	if out.Target != nil || out.TargetNote == "" {
		t.Fatalf("out = %+v, want no target and an explanatory note", out)
	}
}

// TestDeleteSlackMessageWithoutChannelReadScope covers a token that may delete but can
// read neither the message nor its channel's name: chat.delete needs no read scope, so
// the delete has to stay available, with both gaps called out. Failing the whole call
// would leave the caller with a message they can delete through no tool here.
func TestDeleteSlackMessageWithoutChannelReadScope(t *testing.T) {
	t.Parallel()

	var deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/chat.delete":
			deletes.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1700000000.000100"}`))
		default:
			// conversations.info and conversations.history alike are out of scope.
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})

	var out DeleteSlackMessageOutput
	result := callTool(t, session, "delete_slack_message", map[string]any{
		"channel_id": "C123",
		"ts":         "1700000000.000100",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want a preview despite the unreadable channel, content = %+v", result.Content)
	}
	if out.Deleted || deletes.Load() != 0 {
		t.Fatalf("out.Deleted = %v, chat.delete calls = %d, want an unconfirmed no-op", out.Deleted, deletes.Load())
	}
	if out.ChannelID != "C123" || out.ChannelName != "" {
		t.Fatalf("out = %+v, want the raw channel_id and no resolved name", out)
	}
	if !strings.Contains(out.TargetNote, "channel name") {
		t.Fatalf("out.TargetNote = %q, want the unresolved-channel warning", out.TargetNote)
	}

	result = callConfirmed(t, session, "delete_slack_message", map[string]any{
		"channel_id": "C123",
		"ts":         "1700000000.000100",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want the delete to go through, content = %+v", result.Content)
	}
	if !out.Deleted || deletes.Load() != 1 {
		t.Fatalf("out.Deleted = %v, chat.delete calls = %d, want 1 delete", out.Deleted, deletes.Load())
	}
}

// TestDeleteSlackMessageWithoutChannelReadScopeUsesDefaultChannel is the same case with
// the destination coming from MCP_SLACK_CHANNEL_ID instead of an argument. Whether a
// destination exists must be decided from the config, not inferred from a failed
// conversations.info: that lookup resolves the default itself, so reading its failure as
// "no channel was given" turns every unreadable default-channel delete into a refusal.
func TestDeleteSlackMessageWithoutChannelReadScopeUsesDefaultChannel(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out DeleteSlackMessageOutput
	result := callTool(t, session, "delete_slack_message", map[string]any{
		"ts": "1700000000.000100",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want a preview using the default channel, content = %+v", result.Content)
	}
	if out.ChannelID != "C123" {
		t.Fatalf("out.ChannelID = %q, want the default channel C123", out.ChannelID)
	}
	if !strings.Contains(out.TargetNote, "channel name") {
		t.Fatalf("out.TargetNote = %q, want the unresolved-channel warning", out.TargetNote)
	}
}

// TestUpdateSlackMessageWithoutChannelReadScopeUsesDefaultChannel is the update-side
// counterpart: chat.update needs no read scope either.
func TestUpdateSlackMessageWithoutChannelReadScopeUsesDefaultChannel(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out UpdateSlackMessageOutput
	result := callTool(t, session, "update_slack_message", map[string]any{
		"ts":   "1700000000.000100",
		"text": "*updated*",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, want a preview using the default channel, content = %+v", result.Content)
	}
	if out.ChannelID != "C123" || out.Payload.ChannelID != "C123" {
		t.Fatalf("out = %+v, want the default channel C123 in both the output and the payload", out)
	}
	if !strings.Contains(out.CurrentNote, "channel name") {
		t.Fatalf("out.CurrentNote = %q, want the unresolved-channel warning", out.CurrentNote)
	}
}

// TestDeleteSlackMessageRequiresResolvableChannel pins the one case that stays an
// error: with no channel_id argument and no default channel there is no destination to
// preview or delete from.
func TestDeleteSlackMessageRequiresResolvableChannel(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test"})

	result := callTool(t, session, "delete_slack_message", map[string]any{"ts": "1700000000.000100"}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want channel_id error")
	}
}

func TestDeleteSlackMessageRequiresTS(t *testing.T) {
	t.Parallel()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123"})

	result := callTool(t, session, "delete_slack_message", map[string]any{}, nil)
	if !result.IsError {
		t.Fatal("CallTool() IsError = false, want ts required error")
	}
}

// TestDeleteSlackMessageKeepsTheRequestedChannel: the channel ID comes from the input,
// never from conversations.info. An empty ID in that response used to replace it, and
// the read and the delete then fell back to the default channel.
func TestDeleteSlackMessageKeepsTheRequestedChannel(t *testing.T) {
	t.Parallel()

	var deletedIn atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"","name":"elsewhere"}}`))
		case "/chat.delete":
			_ = r.ParseForm()
			deletedIn.Store(r.Form.Get("channel"))
			_, _ = w.Write([]byte(`{"ok":true,"channel":"C999","ts":"1700000000.000100"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})

	var out DeleteSlackMessageOutput
	result := callConfirmed(t, session, "delete_slack_message", map[string]any{
		"channel_id": "C999", "ts": "1700000000.000100",
	}, &out)
	if result.IsError {
		t.Fatalf("CallTool() IsError = true, content = %+v", result.Content)
	}
	if got, _ := deletedIn.Load().(string); got != "C999" {
		t.Fatalf("chat.delete channel = %q, want the requested C999, not the default", got)
	}
}

func TestMessageContentValidatesMentions(t *testing.T) {
	t.Parallel()

	many := make([]string, maxMentions+1)
	for i := range many {
		many[i] = "U0123456"
	}
	for name, mentions := range map[string][]string{
		"a tag-closing ID": {"U1> <!channel"},
		"a display name":   {"alice"},
		"too many":         many,
	} {
		if err := (MessageContent{Text: "hi", Mentions: mentions}).validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := (MessageContent{Text: "hi", Mentions: []string{" U0123456 ", "", "W0ABCDEF"}}).validate(); err != nil {
		t.Errorf("valid IDs with blanks: err = %v", err)
	}
}

// TestConfirmNeedsTheTokenOfThePreview pins the gate on all four write tools: a
// confirmed call writes only when it carries the token of a preview of the same input
// and the same target. Without the token confirm=true on a first call wrote at once,
// a confirmed call could differ from the previewed one, and an update or delete acted
// on whatever the message said by then.
func TestConfirmNeedsTheTokenOfThePreview(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	var body atomic.Value // the target message's text, which a test edits between calls
	body.Store("original body")
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		case "/conversations.history", "/conversations.replies":
			_, _ = fmt.Fprintf(w, `{"ok":true,"messages":[{"type":"message","user":"U001","text":%q,"ts":%q}]}`, body.Load().(string), ts)
		case "/chat.postMessage", "/chat.update", "/chat.delete":
			writes.Add(1)
			_, _ = fmt.Fprintf(w, `{"ok":true,"channel":"C123","ts":%q,"text":"x"}`, ts)
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error":"unknown_method"}`))
		}
	}))
	defer server.Close()
	webhook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { writes.Add(1) }))
	defer webhook.Close()

	session := newTestSession(t, client.SlackClientConfig{
		Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL, WebhookURL: webhook.URL,
	})

	tools := map[string]map[string]any{
		"post_slack_message_as_user": {"text": "hello"},
		"update_slack_message":       {"ts": ts, "text": "new body"},
		"delete_slack_message":       {"ts": ts},
	}
	for name, args := range tools {
		var preview struct {
			PreviewToken string `json:"preview_token"`
		}
		if result := callTool(t, session, name, args, &preview); result.IsError || preview.PreviewToken == "" {
			t.Fatalf("%s: preview IsError = %v, token = %q", name, result.IsError, preview.PreviewToken)
		}
		with := func(extra map[string]any) map[string]any {
			out := map[string]any{"confirm": true}
			for k, v := range args {
				out[k] = v
			}
			for k, v := range extra {
				out[k] = v
			}
			return out
		}
		if result := callTool(t, session, name, with(nil), nil); !result.IsError {
			t.Errorf("%s: confirm=true without a preview_token was accepted", name)
		}
		if result := callTool(t, session, name, with(map[string]any{"preview_token": "0000000000000000"}), nil); !result.IsError {
			t.Errorf("%s: a made-up preview_token was accepted", name)
		}
		if name != "delete_slack_message" {
			if result := callTool(t, session, name, with(map[string]any{"preview_token": preview.PreviewToken, "text": "something else"}), nil); !result.IsError {
				t.Errorf("%s: the token of another text was accepted", name)
			}
		}
	}
	if writes.Load() != 0 {
		t.Fatalf("%d writes were made by refused calls", writes.Load())
	}

	// A message edited after the preview: the update and the delete are refused.
	for _, name := range []string{"update_slack_message", "delete_slack_message"} {
		body.Store("original body")
		var preview struct {
			PreviewToken string `json:"preview_token"`
		}
		callTool(t, session, name, tools[name], &preview)
		body.Store("edited by someone else")
		confirmed := map[string]any{"confirm": true, "preview_token": preview.PreviewToken}
		for k, v := range tools[name] {
			confirmed[k] = v
		}
		if result := callTool(t, session, name, confirmed, nil); !result.IsError {
			t.Errorf("%s: went ahead on a message edited after the preview", name)
		}
	}
	if writes.Load() != 0 {
		t.Fatalf("%d writes were made on an edited message", writes.Load())
	}
}

// TestPostSlackMessageAsUserWithChatWriteAlone: chat.postMessage needs no read scope,
// so a token that can look nothing up still posts, with the preview saying what it
// could not show. Failing instead would ask for more scopes than Slack does.
func TestPostSlackMessageAsUserWithChatWriteAlone(t *testing.T) {
	t.Parallel()

	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/chat.postMessage":
			posts.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1700000000.000200"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing_scope"}`))
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL})
	args := map[string]any{"text": "hello", "mentions": []string{"U0123456"}, "thread_ts": "1700000000.000100"}

	var preview PostSlackMessageAsUserOutput
	if result := callTool(t, session, "post_slack_message_as_user", args, &preview); result.IsError {
		t.Fatalf("preview IsError = true, content = %+v", result.Content)
	}
	for _, want := range []string{"channel name", "mentioned users", "thread parent"} {
		if !strings.Contains(preview.Note, want) {
			t.Errorf("preview.Note = %q, want it to say the %s could not be looked up", preview.Note, want)
		}
	}
	if preview.Posted || posts.Load() != 0 {
		t.Fatal("the preview posted")
	}

	var out PostSlackMessageAsUserOutput
	if result := callConfirmed(t, session, "post_slack_message_as_user", args, &out); result.IsError {
		t.Fatalf("confirm IsError = true, content = %+v", result.Content)
	}
	if !out.Posted || posts.Load() != 1 {
		t.Fatalf("out.Posted = %v, posts = %d, want one post", out.Posted, posts.Load())
	}
}

// TestPostSlackMessageAsUserRefusesAnUnknownMention: a user that does not exist is
// wrong input, not a lookup the token may not make. The tag would be posted as plain
// text and notify nobody, so it stays an error.
func TestPostSlackMessageAsUserRefusesAnUnknownMention(t *testing.T) {
	t.Parallel()

	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.info":
			_, _ = w.Write([]byte(`{"ok":true,"channel":{"id":"C123","name":"general"}}`))
		case "/users.info":
			_, _ = w.Write([]byte(`{"ok":false,"error":"user_not_found"}`))
		default:
			posts.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer server.Close()

	session := newTestSession(t, client.SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL})
	result := callTool(t, session, "post_slack_message_as_user", map[string]any{"text": "hello", "mentions": []string{"U0NOBODY"}}, nil)
	if !result.IsError {
		t.Fatal("a mention of a user that does not exist was accepted")
	}
	if posts.Load() != 0 {
		t.Fatal("a refused call posted")
	}
}
