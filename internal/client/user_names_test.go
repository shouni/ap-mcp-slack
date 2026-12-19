package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestMessageUserIDs(t *testing.T) {
	t.Parallel()

	messages := []SlackMessageSummary{
		{User: "U002", Text: "cc <@U003> <@W004|legacy>", ReplyUsers: []string{"U001", "U002"}},
		{User: "U001", ParentUser: "U002", Text: "<@U003>"},
		{BotID: "B001", Text: "<!here> <#C001>"},
	}
	want := []string{"U001", "U002", "U003", "W004"}
	if diff := cmp.Diff(want, MessageUserIDs(messages)); diff != "" {
		t.Errorf("MessageUserIDs() mismatch (-want +got):\n%s", diff)
	}

	matches := []SlackSearchMatch{{User: "U009", Text: "<@U001>"}, {User: "U009"}}
	if diff := cmp.Diff([]string{"U001", "U009"}, SearchMatchUserIDs(matches)); diff != "" {
		t.Errorf("SearchMatchUserIDs() mismatch (-want +got):\n%s", diff)
	}
}

func TestUserNamesFallsBackAndStopsAtCap(t *testing.T) {
	t.Parallel()

	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch id := r.Form.Get("user"); id {
		case "U000":
			_, _ = w.Write([]byte(`{"ok":true,"user":{"id":"U000","name":"handle","real_name":"Real Name","profile":{"display_name":""}}}`))
		default:
			_, _ = fmt.Fprintf(w, `{"ok":true,"user":{"id":%q,"name":"handle","profile":{"display_name":"Name %s"}}}`, id, id)
		}
	}))
	defer server.Close()

	c := NewSlackClientWithConfig(SlackClientConfig{Token: "xoxp-test", APIBaseURL: server.URL})
	ids := make([]string, maxUserNameLookups+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("U%03d", i)
	}

	names, note := c.UserNames(context.Background(), ids)
	if len(names) != maxUserNameLookups || names["U000"] != "Real Name" || names["U001"] != "Name U001" {
		t.Fatalf("names = %d entries (U000 %q, U001 %q), want %d with real name as the fallback", len(names), names["U000"], names["U001"], maxUserNameLookups)
	}
	if !strings.Contains(note, "IDs only") || int(lookups.Load()) != maxUserNameLookups {
		t.Fatalf("note = %q, users.info calls = %d, want a cap note after %d calls", note, lookups.Load(), maxUserNameLookups)
	}

	// The cap counts new lookups only: the next call finishes from the cache.
	names, note = c.UserNames(context.Background(), ids)
	if len(names) != len(ids) || note != "" || int(lookups.Load()) != maxUserNameLookups+1 {
		t.Errorf("second call: names = %d, note = %q, users.info calls = %d, want all %d names after one more call", len(names), note, lookups.Load(), len(ids))
	}
}
