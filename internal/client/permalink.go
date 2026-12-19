package client

import (
	"fmt"
	"net/url"
	"strings"
)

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

// threadTSFromPermalink recovers the thread a match belongs to from its permalink.
//
// Slack's search matches carry no thread_ts field, so without this a match that is a
// thread reply is indistinguishable from a top-level message, and the caller has no way
// to reach the surrounding conversation: get_slack_thread_replies needs the *parent's*
// ts, and the match only has its own. Slack does put thread_ts in the permalink query
// for replies, so it is read back from there. A permalink that does not parse, or has
// no thread_ts, simply yields "" — a top-level match is the ordinary case, not an error.
func threadTSFromPermalink(permalink string) string {
	if strings.TrimSpace(permalink) == "" {
		return ""
	}
	parsed, err := url.Parse(permalink)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Query().Get("thread_ts"))
}
