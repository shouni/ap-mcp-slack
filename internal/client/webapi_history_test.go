package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
	slackapi "github.com/slack-go/slack"
)

func TestGetConversationHistory(t *testing.T) {
	t.Parallel()

	var got map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.history" {
			t.Fatalf("path = %s, want /conversations.history", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		got = map[string]string{
			"token":                r.Form.Get("token"),
			"channel":              r.Form.Get("channel"),
			"limit":                r.Form.Get("limit"),
			"cursor":               r.Form.Get("cursor"),
			"oldest":               r.Form.Get("oldest"),
			"latest":               r.Form.Get("latest"),
			"inclusive":            r.Form.Get("inclusive"),
			"include_all_metadata": r.Form.Get("include_all_metadata"),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"parent","ts":"1700000000.000100","thread_ts":"1700000000.000100","reply_count":2,"reply_users":["U002"]},{"type":"message","subtype":"bot_message","bot_id":"B001","username":"mk","text":"bot","ts":"1700000001.000100"}],"has_more":true,"response_metadata":{"next_cursor":"cursor-2"}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:            "xoxp-test",
		DefaultChannelID: "C123",
		APIBaseURL:       server.URL,
	})
	resp, err := client.GetConversationHistory(context.Background(), ConversationHistoryOptions{
		Limit:              2,
		Cursor:             "cursor-1",
		Oldest:             "1699999999.000100",
		Latest:             "1700000100.000100",
		Inclusive:          true,
		IncludeAllMetadata: true,
	})
	if err != nil {
		t.Fatalf("GetConversationHistory() error = %v", err)
	}
	if !resp.OK || resp.Count != 2 || !resp.HasMore || resp.NextCursor != "cursor-2" {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Messages[0].TS != "1700000000.000100" || resp.Messages[0].ReplyCount != 2 || len(resp.Messages[0].ReplyUsers) != 1 {
		t.Fatalf("first message = %+v", resp.Messages[0])
	}
	if got["token"] != "xoxp-test" || got["channel"] != "C123" || got["limit"] != "2" || got["cursor"] != "cursor-1" || got["inclusive"] != "1" || got["include_all_metadata"] != "1" {
		t.Fatalf("payload = %+v", got)
	}
}

func TestGetConversationReplies(t *testing.T) {
	t.Parallel()

	var got map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.replies" {
			t.Fatalf("path = %s, want /conversations.replies", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		got = map[string]string{
			"token":   r.Form.Get("token"),
			"channel": r.Form.Get("channel"),
			"ts":      r.Form.Get("ts"),
			"limit":   r.Form.Get("limit"),
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"parent","ts":"1700000000.000100","thread_ts":"1700000000.000100"},{"type":"message","user":"U002","text":"reply","ts":"1700000001.000100","thread_ts":"1700000000.000100","parent_user_id":"U001"}],"has_more":false,"response_metadata":{"next_cursor":""}}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	resp, err := client.GetConversationReplies(context.Background(), ConversationRepliesOptions{
		ChannelID: "C123",
		TS:        "1700000000.000100",
		Limit:     2,
	})
	if err != nil {
		t.Fatalf("GetConversationReplies() error = %v", err)
	}
	if !resp.OK || resp.Count != 2 || resp.HasMore {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Messages[1].ParentUser != "U001" || resp.Messages[1].ThreadTS != "1700000000.000100" {
		t.Fatalf("reply = %+v", resp.Messages[1])
	}
	if got["token"] != "xoxp-test" || got["channel"] != "C123" || got["ts"] != "1700000000.000100" || got["limit"] != "2" {
		t.Fatalf("payload = %+v", got)
	}
}

func TestGetConversationRepliesValidatesInputs(t *testing.T) {
	t.Parallel()

	client := NewSlackClientWithConfig(SlackClientConfig{})
	if _, err := client.GetConversationReplies(context.Background(), ConversationRepliesOptions{}); err == nil {
		t.Fatal("GetConversationReplies() error = nil, want token error")
	}

	client = NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test"})
	if _, err := client.GetConversationReplies(context.Background(), ConversationRepliesOptions{ChannelID: "C123"}); err == nil {
		t.Fatal("GetConversationReplies() error = nil, want ts error")
	}
	if _, err := client.GetConversationReplies(context.Background(), ConversationRepliesOptions{ChannelID: "C123", TS: "1700000000.000100", Limit: maxMessageListLimit + 1}); err == nil {
		t.Fatal("GetConversationReplies() error = nil, want limit error")
	}
}

// blockOnlyMessage is a bot/app message whose content lives entirely in
// blocks and attachments, with the top-level Text left empty (as Slack
// commonly sends for Block Kit messages).
func blockOnlyMessage() slackapi.Message {
	return slackapi.Message{
		Type:     "message",
		SubType:  "bot_message",
		BotID:    "B001",
		Username: "reporter",
		Blocks: slackapi.Blocks{
			BlockSet: []slackapi.Block{
				slackapi.NewHeaderBlock(slackapi.NewTextBlockObject(slackapi.PlainTextType, "Weekly Report", false, false)),
				slackapi.NewSectionBlock(slackapi.NewTextBlockObject(slackapi.MarkdownType, "Everything is green.", false, false), nil, nil),
			},
		},
		Attachments: []slackapi.Attachment{
			{Text: "Fallback attachment text", Footer: "generated by reporter"},
		},
		Timestamp: "1700000002.000100",
	}
}

func TestGetMessageFindsTopLevelMessage(t *testing.T) {
	t.Parallel()

	const ts = "1700000000.000100"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/conversations.history" {
			t.Fatalf("path = %s, want conversations.history only", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"target","ts":"` + ts + `"}],"has_more":false}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, _, err := client.GetMessage(context.Background(), "C123", ts)
	if err != nil {
		t.Fatalf("GetMessage() error = %v", err)
	}
	if message == nil || message.TS != ts || message.Text != "target" {
		t.Fatalf("message = %+v, want the message at ts", message)
	}
}

// TestGetMessageFallsBackToRepliesForThreadReply is the reason GetMessage compares
// timestamps instead of trusting the first history result. conversations.history
// carries only top-level messages, so for a thread reply Slack answers with the
// nearest older parent — which, shown above a delete confirmation, would describe the
// wrong message entirely.
func TestGetMessageFallsBackToRepliesForThreadReply(t *testing.T) {
	t.Parallel()

	const (
		parentTS = "1700000000.000100"
		replyTS  = "1700000009.000200"
	)
	var repliesCalled bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.history":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"unrelated parent","ts":"` + parentTS + `"}],"has_more":false}`))
		case "/conversations.replies":
			repliesCalled = true
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"unrelated parent","ts":"` + parentTS + `"},{"type":"message","user":"U002","text":"the reply","ts":"` + replyTS + `"}],"has_more":false}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, _, err := client.GetMessage(context.Background(), "C123", replyTS)
	if err != nil {
		t.Fatalf("GetMessage() error = %v", err)
	}
	if !repliesCalled {
		t.Fatal("conversations.replies was not called, want a fallback lookup")
	}
	if message == nil || message.TS != replyTS || message.Text != "the reply" {
		t.Fatalf("message = %+v, want the reply at %s, not the parent", message, replyTS)
	}
}

func TestGetMessageReportsMissingMessageAsNil(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[],"has_more":false}`))
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, truncated, err := client.GetMessage(context.Background(), "C123", "1700000000.000100")
	if err != nil {
		t.Fatalf("GetMessage() error = %v, want a nil message and no error", err)
	}
	if message != nil {
		t.Fatalf("message = %+v, want nil", message)
	}
	if truncated {
		t.Fatal("truncated = true, want false: the thread was exhausted, not given up on")
	}
}

// TestGetMessageFollowsRepliesCursorForDeepThreadReply covers a reply past the first
// page of its thread. conversations.replies starts at the thread's beginning whatever ts
// it is handed, so reading a single page would report a perfectly valid ts as missing —
// and the note above a delete confirmation would tell the caller to re-check a ts that
// is fine, for a delete that would have succeeded.
func TestGetMessageFollowsRepliesCursorForDeepThreadReply(t *testing.T) {
	t.Parallel()

	const (
		parentTS = "1700000000.000100"
		targetTS = "1700000900.000900"
	)
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.history":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"unrelated parent","ts":"` + parentTS + `"}],"has_more":false}`))
		case "/conversations.replies":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}
			cursor := r.Form.Get("cursor")
			cursors = append(cursors, cursor)
			switch cursor {
			case "":
				_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"parent","ts":"` + parentTS + `"}],"has_more":true,"response_metadata":{"next_cursor":"page-2"}}`))
			case "page-2":
				_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U002","text":"a middle reply","ts":"1700000500.000500"}],"has_more":true,"response_metadata":{"next_cursor":"page-3"}}`))
			case "page-3":
				_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U003","text":"the deep reply","ts":"` + targetTS + `"}],"has_more":false}`))
			default:
				t.Fatalf("unexpected cursor %q", cursor)
			}
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, truncated, err := client.GetMessage(context.Background(), "C123", targetTS)
	if err != nil {
		t.Fatalf("GetMessage() error = %v", err)
	}
	if truncated {
		t.Fatal("truncated = true, want false: the reply was found within the page budget")
	}
	if message == nil || message.TS != targetTS || message.Text != "the deep reply" {
		t.Fatalf("message = %+v, want the reply at %s from the third page", message, targetTS)
	}
	if len(cursors) != 3 {
		t.Fatalf("replies cursors = %v, want three pages followed", cursors)
	}
}

// TestGetMessageReportsTruncatedSearchForVeryDeepReply pins that giving up is reported
// as such rather than as "no such message": the ts may be valid and the update/delete
// may well succeed, so the caller must not be sent off to re-check it.
func TestGetMessageReportsTruncatedSearchForVeryDeepReply(t *testing.T) {
	t.Parallel()

	var pages int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.history":
			_, _ = w.Write([]byte(`{"ok":true,"messages":[],"has_more":false}`))
		case "/conversations.replies":
			pages++
			// Always another page, and never the requested ts.
			_, _ = fmt.Fprintf(w, `{"ok":true,"messages":[{"type":"message","user":"U001","text":"filler","ts":"170000%04d.000100"}],"has_more":true,"response_metadata":{"next_cursor":"page-%d"}}`, pages, pages+1)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, truncated, err := client.GetMessage(context.Background(), "C123", "1799999999.999999")
	if err != nil {
		t.Fatalf("GetMessage() error = %v", err)
	}
	if message != nil {
		t.Fatalf("message = %+v, want nil", message)
	}
	if !truncated {
		t.Fatal("truncated = false, want true when the page budget ran out")
	}
	if pages != maxMessageSearchPages {
		t.Fatalf("replies pages = %d, want the walk bounded at %d", pages, maxMessageSearchPages)
	}
}

func TestGetMessageRequiresTokenAndTS(t *testing.T) {
	t.Parallel()

	if _, _, err := NewSlackClientWithConfig(SlackClientConfig{}).GetMessage(context.Background(), "C123", "1.1"); err == nil {
		t.Fatal("GetMessage() error = nil without a token, want error")
	}
	client := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test"})
	if _, _, err := client.GetMessage(context.Background(), "C123", "  "); err == nil {
		t.Fatal("GetMessage() error = nil for blank ts, want error")
	}
	if _, _, err := client.GetMessage(context.Background(), "", "1.1"); err == nil {
		t.Fatal("GetMessage() error = nil without a channel, want error")
	}
}

// TestGetMessageReportsNonexistentTSAsNotFound pins how a ts that denotes no message
// at all comes back. conversations.replies answers thread_not_found for it — an API
// error on the wire, but a definitive "nothing is there", not a failed read. It must
// surface as a plain miss: as an error, the update/delete preview would downgrade it
// to "couldn't read it (missing scope?)" and send the caller after the wrong problem.
func TestGetMessageReportsNonexistentTSAsNotFound(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/conversations.history":
			// Slack answers a history probe at an arbitrary ts with the nearest older
			// top-level message, so a nonexistent ts still gets a non-matching message.
			_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"older message","ts":"1700000000.000100"}],"has_more":false}`))
		case "/conversations.replies":
			_, _ = w.Write([]byte(`{"ok":false,"error":"thread_not_found"}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewSlackClientWithConfig(SlackClientConfig{
		Token:      "xoxp-test",
		APIBaseURL: server.URL,
	})
	message, truncated, err := client.GetMessage(context.Background(), "C123", "1700000099.000900")
	if err != nil {
		t.Fatalf("GetMessage() error = %v, want a plain miss", err)
	}
	if message != nil {
		t.Fatalf("message = %+v, want nil", message)
	}
	if truncated {
		t.Fatal("truncated = true, want false: Slack answered definitively, nothing was given up on")
	}
}

// TestHistoryReportsReactionsFilesAndTime pins what a message summary carries beyond
// its text: reaction names and counts (without who reacted), attached files (without
// their content), and its ts as a readable time.
func TestHistoryReportsReactionsFilesAndTime(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[{"type":"message","user":"U001","text":"release notes","ts":"1700000000.000100",` +
			`"reactions":[{"name":"tada","count":25,"users":["U002","U003"]},{"name":"eyes","count":8,"users":["U004"]}],` +
			`"files":[{"id":"F001","name":"notes.pdf","title":"Notes","mimetype":"application/pdf","size":2048,"permalink":"https://example.slack.com/files/U001/F001/notes.pdf","url_private":"https://files.slack.com/secret"}]}],"has_more":false}`))
	}))
	defer server.Close()

	c := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL})
	resp, err := c.GetConversationHistory(context.Background(), ConversationHistoryOptions{})
	if err != nil {
		t.Fatalf("GetConversationHistory() error = %v", err)
	}
	got := resp.Messages[0]

	wantReactions := []MessageReaction{{Name: "tada", Count: 25}, {Name: "eyes", Count: 8}}
	if diff := cmp.Diff(wantReactions, got.Reactions); diff != "" {
		t.Errorf("reactions mismatch (-want +got):\n%s", diff)
	}
	wantFiles := []MessageFile{{ID: "F001", Name: "notes.pdf", Title: "Notes", Mimetype: "application/pdf", Size: 2048, Permalink: "https://example.slack.com/files/U001/F001/notes.pdf"}}
	if diff := cmp.Diff(wantFiles, got.Files); diff != "" {
		t.Errorf("files mismatch (-want +got):\n%s", diff)
	}
	if want := timeFromTS("1700000000.000100"); got.Time == "" || got.Time != want {
		t.Errorf("time = %q, want %q", got.Time, want)
	}
}
