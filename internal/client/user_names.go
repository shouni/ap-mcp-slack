package client

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	slackapi "github.com/slack-go/slack"
)

// maxUserNameLookups bounds the users.info calls one tool call makes for names it has
// not seen before, so a page of messages from a large channel cannot turn into
// hundreds of requests. Names already cached do not count against it.
const maxUserNameLookups = 50

// mentionPattern matches a user mention in message text: <@U0123456> or the older
// <@U0123456|name> form.
var mentionPattern = regexp.MustCompile(`<@([UW][A-Z0-9]+)(?:\|[^>]*)?>`)

// userNameCache remembers the names users.info returned for the life of the process.
// The server is spawned per MCP session, so a name changed mid-session is the only
// thing it can get wrong, and the cost of that is a stale label next to a correct ID.
type userNameCache struct {
	mu sync.Mutex
	// names holds "" for an ID Slack has no user for, so it is not asked again.
	names map[string]string
}

func newUserNameCache() *userNameCache {
	return &userNameCache{names: map[string]string{}}
}

func (c *userNameCache) get(id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name, ok := c.names[id]
	return name, ok
}

func (c *userNameCache) put(id, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names[id] = name
}

// UserNames returns the name of each user in ids that could be looked up, keyed by ID,
// and a note on why some could not.
//
// Names are an aid to reading the messages, not the messages themselves, so failing to
// look them up is never an error: the IDs are still in the messages. What stopped the
// lookups (a missing users:read scope, a rate limit, the per-call cap) is reported in
// the note instead, so a caller can tell "this ID has no name" from "we did not ask".
func (w *webAPITransport) UserNames(ctx context.Context, ids []string) (map[string]string, string) {
	if len(ids) == 0 || w.token == "" {
		return nil, ""
	}

	names := map[string]string{}
	lookups := 0
	for _, id := range ids {
		if name, ok := w.userNames.get(id); ok {
			if name != "" {
				names[id] = name
			}
			continue
		}
		if lookups == maxUserNameLookups {
			return nilIfEmpty(names), fmt.Sprintf("Names were looked up for %d new users in this call; the rest are shown as IDs only. Call again to look up more.", maxUserNameLookups)
		}
		lookups++

		user, err := w.slackAPIClient.GetUserInfoContext(ctx, id)
		if err != nil {
			if IsUserNotFound(err) {
				w.userNames.put(id, "")
				continue
			}
			return nilIfEmpty(names), fmt.Sprintf("User names could not be looked up (%v); the remaining users are shown as IDs only.", err)
		}
		name := userDisplayName(*user)
		w.userNames.put(id, name)
		if name != "" {
			names[id] = name
		}
	}
	return nilIfEmpty(names), ""
}

func nilIfEmpty(names map[string]string) map[string]string {
	if len(names) == 0 {
		return nil
	}
	return names
}

// userDisplayName is the name Slack itself shows for a user: the display name the
// person chose, else their full name, else the account handle.
func userDisplayName(user slackapi.User) string {
	for _, name := range []string{user.Profile.DisplayName, user.RealName, user.Profile.RealName, user.Name} {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	return ""
}

// MessageUserIDs lists, once each and sorted, every user the messages name: their
// authors, a thread's repliers and parent author, and users mentioned in the text.
func MessageUserIDs(messages []SlackMessageSummary) []string {
	var ids []string
	for _, message := range messages {
		ids = append(ids, message.User, message.ParentUser)
		ids = append(ids, message.ReplyUsers...)
		ids = append(ids, mentionedUserIDs(message.Text)...)
	}
	return uniqueIDs(ids)
}

// SearchMatchUserIDs is MessageUserIDs for search matches.
func SearchMatchUserIDs(matches []SlackSearchMatch) []string {
	var ids []string
	for _, match := range matches {
		ids = append(ids, match.User)
		ids = append(ids, mentionedUserIDs(match.Text)...)
	}
	return uniqueIDs(ids)
}

func mentionedUserIDs(text string) []string {
	var ids []string
	for _, match := range mentionPattern.FindAllStringSubmatch(text, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

func uniqueIDs(ids []string) []string {
	ids = slices.DeleteFunc(ids, func(id string) bool { return strings.TrimSpace(id) == "" })
	slices.Sort(ids)
	return slices.Compact(ids)
}
