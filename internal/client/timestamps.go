package client

import (
	"fmt"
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
