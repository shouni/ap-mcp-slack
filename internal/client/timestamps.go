package client

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// unixTSPattern matches the Unix timestamps Slack uses for ts, oldest and latest:
// whole seconds, optionally followed by a fraction.
var unixTSPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// normalizeTimeRange converts the oldest/latest bounds of a history or replies request
// into the Unix timestamps Slack expects.
func normalizeTimeRange(oldest, latest string) (string, string, error) {
	oldest, err := normalizeTimeBound("oldest", oldest)
	if err != nil {
		return "", "", err
	}
	latest, err = normalizeTimeBound("latest", latest)
	if err != nil {
		return "", "", err
	}
	return oldest, latest, nil
}

// normalizeTimeBound accepts a Unix timestamp as is, and converts an RFC 3339 time
// into one. Converting a date to a Unix timestamp is where a model most easily gets the
// range wrong without noticing, so it is done here rather than left to the caller. Only
// times with an explicit offset are accepted: a bare date or local time would have to
// guess the caller's zone, and a wrong guess silently shifts the range by hours.
func normalizeTimeBound(field, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || unixTSPattern.MatchString(raw) {
		return raw, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return "", fmt.Errorf("slack: %s must be a Unix timestamp (1700000000.000100) or an RFC 3339 time with an offset (2026-12-01T09:00:00+09:00), got %q", field, raw)
	}
	return fmt.Sprintf("%d.%06d", parsed.Unix(), parsed.Nanosecond()/int(time.Microsecond)), nil
}

// timeFromTS renders a Slack ts as an RFC 3339 time in the server's local zone, or ""
// when ts is not a timestamp. Sub-second digits are dropped: they make ts unique, not
// the time more useful to read.
func timeFromTS(ts string) string {
	seconds, _, _ := strings.Cut(strings.TrimSpace(ts), ".")
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil || seconds == "" {
		return ""
	}
	return time.Unix(unix, 0).In(time.Local).Format(time.RFC3339)
}

// MessageLink is what a Slack message permalink points at.
type MessageLink struct {
	ChannelID string
	TS        string
	// ThreadTS is set when the link is to a reply, naming the thread's parent.
	ThreadTS string
}

// ParseMessageLink reads the channel and ts out of a message permalink such as
// https://example.slack.com/archives/C0123456789/p1700000000000100, which is what
// "Copy link" in Slack gives. A reply's link also carries ?thread_ts=.
func ParseMessageLink(raw string) (MessageLink, error) {
	invalid := func(reason string) (MessageLink, error) {
		return MessageLink{}, fmt.Errorf("slack: %q is not a Slack message link (%s); expected https://<workspace>.slack.com/archives/<channel>/p<digits>", raw, reason)
	}

	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return invalid("unparsable URL")
	}
	host := strings.ToLower(parsed.Hostname())
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || (host != "slack.com" && !strings.HasSuffix(host, ".slack.com")) {
		return invalid("not a slack.com URL")
	}

	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) != 3 || segments[0] != "archives" || segments[1] == "" {
		return invalid("no /archives/<channel>/<message> path")
	}
	ts, ok := tsFromPermalinkSegment(segments[2])
	if !ok {
		return invalid("no message timestamp")
	}

	return MessageLink{
		ChannelID: segments[1],
		TS:        ts,
		ThreadTS:  threadTSFromPermalink(raw),
	}, nil
}

// tsFromPermalinkSegment turns a permalink's p1700000000000100 into 1700000000.000100:
// Slack drops the dot and keeps the six-digit fraction.
func tsFromPermalinkSegment(segment string) (string, bool) {
	digits, ok := strings.CutPrefix(segment, "p")
	if !ok || len(digits) <= 6 || !unixTSPattern.MatchString(digits) || strings.Contains(digits, ".") {
		return "", false
	}
	return digits[:len(digits)-6] + "." + digits[len(digits)-6:], true
}
