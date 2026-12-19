package client

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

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
