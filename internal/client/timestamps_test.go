package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestNormalizeTimeBound(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "empty stays empty", raw: "  ", want: ""},
		{name: "unix with fraction passes through", raw: "1700000000.000100", want: "1700000000.000100"},
		{name: "unix seconds pass through", raw: "1700000000", want: "1700000000"},
		{name: "rfc3339 with offset", raw: "2026-12-01T09:00:00+09:00", want: "1796083200.000000"},
		{name: "rfc3339 in utc", raw: "2026-12-01T00:00:00Z", want: "1796083200.000000"},
		{name: "fraction kept to microseconds", raw: "2026-12-01T00:00:00.1234567Z", want: "1796083200.123456"},
		{name: "date alone has no zone", raw: "2026-12-01", wantErr: true},
		{name: "time without offset", raw: "2026-12-01T09:00:00", wantErr: true},
		{name: "not a time", raw: "yesterday", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := normalizeTimeBound("oldest", tc.raw)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "oldest") {
					t.Fatalf("normalizeTimeBound(%q) error = %v, want an error naming the field", tc.raw, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("normalizeTimeBound(%q) = %q, %v, want %q", tc.raw, got, err, tc.want)
			}
		})
	}
}

func TestTimeFromTS(t *testing.T) {
	t.Parallel()

	want := time.Unix(1700000000, 0).In(time.Local).Format(time.RFC3339)
	if got := timeFromTS("1700000000.000100"); got != want {
		t.Errorf("timeFromTS() = %q, want %q", got, want)
	}
	for _, ts := range []string{"", ".5", "abc"} {
		if got := timeFromTS(ts); got != "" {
			t.Errorf("timeFromTS(%q) = %q, want empty", ts, got)
		}
	}
}

func TestParseMessageLink(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    MessageLink
		wantErr bool
	}{
		{
			name: "top-level message",
			raw:  "https://example.slack.com/archives/C0123456789/p1700000000000100",
			want: MessageLink{ChannelID: "C0123456789", TS: "1700000000.000100"},
		},
		{
			name: "thread reply",
			raw:  "https://example.slack.com/archives/C0123456789/p1700000005000200?thread_ts=1700000000.000100&cid=C0123456789",
			want: MessageLink{ChannelID: "C0123456789", TS: "1700000005.000200", ThreadTS: "1700000000.000100"},
		},
		{
			name: "enterprise host and trailing slash",
			raw:  " https://example.enterprise.slack.com/archives/C0123456789/p1700000000000100/ ",
			want: MessageLink{ChannelID: "C0123456789", TS: "1700000000.000100"},
		},
		{name: "not slack", raw: "https://example.com/archives/C0123456789/p1700000000000100", wantErr: true},
		{name: "lookalike host", raw: "https://evilslack.com/archives/C0123456789/p1700000000000100", wantErr: true},
		{name: "channel link only", raw: "https://example.slack.com/archives/C0123456789", wantErr: true},
		{name: "no p prefix", raw: "https://example.slack.com/archives/C0123456789/1700000000000100", wantErr: true},
		{name: "too short", raw: "https://example.slack.com/archives/C0123456789/p123456", wantErr: true},
		{name: "not a url", raw: "C0123456789", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseMessageLink(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseMessageLink(%q) = %+v, want an error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseMessageLink(%q) error = %v", tc.raw, err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("ParseMessageLink(%q) mismatch (-want +got):\n%s", tc.raw, diff)
			}
		})
	}
}

// TestConversationRequestsConvertRFC3339Bounds pins that both history and replies send
// Slack a Unix timestamp when given an RFC 3339 time, and refuse an unzoned one before
// any request is made.
func TestConversationRequestsConvertRFC3339Bounds(t *testing.T) {
	t.Parallel()

	var oldest, latest string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		oldest, latest = r.Form.Get("oldest"), r.Form.Get("latest")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"messages":[],"has_more":false}`))
	}))
	defer server.Close()

	c := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test", DefaultChannelID: "C123", APIBaseURL: server.URL})
	ctx := context.Background()

	if _, err := c.GetConversationHistory(ctx, ConversationHistoryOptions{
		Oldest: "2026-12-01T09:00:00+09:00",
		Latest: "1796169600.000000",
	}); err != nil {
		t.Fatalf("GetConversationHistory() error = %v", err)
	}
	if oldest != "1796083200.000000" || latest != "1796169600.000000" {
		t.Errorf("history oldest, latest = %q, %q", oldest, latest)
	}

	if _, err := c.GetConversationReplies(ctx, ConversationRepliesOptions{
		TS:     "1796083200.000100",
		Latest: "2026-12-02T00:00:00Z",
	}); err != nil {
		t.Fatalf("GetConversationReplies() error = %v", err)
	}
	if latest != "1796169600.000000" {
		t.Errorf("replies latest = %q", latest)
	}

	if _, err := c.GetConversationHistory(ctx, ConversationHistoryOptions{Latest: "2026-12-02"}); err == nil {
		t.Error("GetConversationHistory() with an unzoned date: error = nil, want an error")
	}
}
