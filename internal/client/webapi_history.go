package client

import (
	"context"
	"errors"
	"fmt"
	"strings"

	slackapi "github.com/slack-go/slack"
)

const (
	defaultMessageListLimit = 100
	maxMessageListLimit     = 1000

	// messageSearchPageSize and maxMessageSearchPages bound the thread walk GetMessage
	// performs to locate one ts, so resolving an update/delete target cannot page
	// through an arbitrarily long thread. Together they cover the first 1000 messages
	// of a thread; beyond that GetMessage reports the search as truncated instead of
	// claiming the message does not exist.
	messageSearchPageSize = 100
	maxMessageSearchPages = 10
)

// ConversationHistoryOptions configures Slack conversations.history requests.
type ConversationHistoryOptions struct {
	ChannelID          string
	Limit              int
	Cursor             string
	Oldest             string
	Latest             string
	Inclusive          bool
	IncludeAllMetadata bool
	IncludeRawBlocks   bool
}

// ConversationRepliesOptions configures Slack conversations.replies requests.
type ConversationRepliesOptions struct {
	ChannelID          string
	TS                 string
	Limit              int
	Cursor             string
	Oldest             string
	Latest             string
	Inclusive          bool
	IncludeAllMetadata bool
	IncludeRawBlocks   bool
}

// SlackMessageSummary contains the message fields returned by history/replies tools.
type SlackMessageSummary struct {
	Type     string `json:"type,omitempty"`
	SubType  string `json:"subtype,omitempty"`
	User     string `json:"user,omitempty"`
	BotID    string `json:"bot_id,omitempty"`
	Username string `json:"username,omitempty"`
	Text     string `json:"text,omitempty"`
	// Blocks and Attachments carry the raw Block Kit / attachment payload and are
	// only populated when the caller sets IncludeRawBlocks; otherwise their
	// content is folded into Text via a best-effort plain-text extraction to
	// avoid returning large, mostly-boilerplate JSON to callers that just want
	// the message content.
	Blocks      any `json:"blocks,omitempty"`
	Attachments any `json:"attachments,omitempty"`
	// Metadata carries Slack's message metadata when the message has any. In practice
	// that means the caller set IncludeAllMetadata, since Slack only returns metadata
	// when asked — but this is populated from what arrived rather than from the request
	// flag, so it stays correct if that ever stops holding.
	Metadata any    `json:"metadata,omitempty"`
	TS       string `json:"ts,omitempty"`
	// Time is TS as an RFC 3339 time in the server's local zone, so a caller need not
	// convert the Unix timestamp itself (and get the day wrong).
	Time       string   `json:"time,omitempty"`
	ThreadTS   string   `json:"thread_ts,omitempty"`
	ParentUser string   `json:"parent_user_id,omitempty"`
	ReplyCount int      `json:"reply_count,omitempty"`
	ReplyUsers []string `json:"reply_users,omitempty"`
	// Reactions carry each emoji's name and count, but not who reacted: the user list
	// grows with every reaction and is rarely what a caller asks about.
	Reactions []MessageReaction `json:"reactions,omitempty"`
	// Files lists what is attached, so a message whose content is a file does not read
	// as an empty one.
	Files []MessageFile `json:"files,omitempty"`
}

// MessageReaction is one emoji reaction on a message.
type MessageReaction struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// MessageFile describes a file attached to a message, without its content.
type MessageFile struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Title     string `json:"title,omitempty"`
	Mimetype  string `json:"mimetype,omitempty"`
	Size      int    `json:"size,omitempty"`
	Permalink string `json:"permalink,omitempty"`
}

// ConversationMessagesResponse contains the relevant conversations.history/replies response fields.
type ConversationMessagesResponse struct {
	OK         bool                  `json:"ok"`
	Messages   []SlackMessageSummary `json:"messages"`
	Count      int                   `json:"count"`
	HasMore    bool                  `json:"has_more"`
	NextCursor string                `json:"next_cursor,omitempty"`
	// Users maps the user IDs in the messages to their names, when asked for. A user
	// missing from it is one whose name could not be looked up; UsersNote says why.
	Users     map[string]string `json:"users,omitempty"`
	UsersNote string            `json:"users_note,omitempty"`
}

// GetConversationHistory fetches messages from a Slack conversation with conversations.history.
func (w *webAPITransport) GetConversationHistory(ctx context.Context, opts ConversationHistoryOptions) (*ConversationMessagesResponse, error) {
	if err := w.requireToken(); err != nil {
		return nil, err
	}
	channelID, err := w.ResolveChannelID(opts.ChannelID)
	if err != nil {
		return nil, err
	}
	limit, err := normalizeListLimit(opts.Limit, defaultMessageListLimit, maxMessageListLimit)
	if err != nil {
		return nil, err
	}
	oldest, latest, err := normalizeTimeRange(opts.Oldest, opts.Latest)
	if err != nil {
		return nil, err
	}

	resp, err := w.slackAPIClient.GetConversationHistoryContext(ctx, &slackapi.GetConversationHistoryParameters{
		ChannelID:          channelID,
		Cursor:             strings.TrimSpace(opts.Cursor),
		Inclusive:          opts.Inclusive,
		Latest:             latest,
		Limit:              limit,
		Oldest:             oldest,
		IncludeAllMetadata: opts.IncludeAllMetadata,
	})
	if err != nil {
		return nil, fmt.Errorf("slack: conversations.history failed: %w", err)
	}
	messages := summarizeMessages(resp.Messages, opts.IncludeRawBlocks)
	return &ConversationMessagesResponse{
		OK:         true,
		Messages:   messages,
		Count:      len(messages),
		HasMore:    resp.HasMore,
		NextCursor: strings.TrimSpace(resp.ResponseMetaData.NextCursor),
	}, nil
}

// GetConversationReplies fetches the thread rooted at TS with conversations.replies.
func (w *webAPITransport) GetConversationReplies(ctx context.Context, opts ConversationRepliesOptions) (*ConversationMessagesResponse, error) {
	if err := w.requireToken(); err != nil {
		return nil, err
	}
	channelID, err := w.ResolveChannelID(opts.ChannelID)
	if err != nil {
		return nil, err
	}
	ts := strings.TrimSpace(opts.TS)
	if ts == "" {
		return nil, fmt.Errorf("slack: ts is required")
	}
	limit, err := normalizeListLimit(opts.Limit, defaultMessageListLimit, maxMessageListLimit)
	if err != nil {
		return nil, err
	}
	oldest, latest, err := normalizeTimeRange(opts.Oldest, opts.Latest)
	if err != nil {
		return nil, err
	}

	apiMessages, hasMore, nextCursor, err := w.slackAPIClient.GetConversationRepliesContext(ctx, &slackapi.GetConversationRepliesParameters{
		ChannelID:          channelID,
		Timestamp:          ts,
		Cursor:             strings.TrimSpace(opts.Cursor),
		Inclusive:          opts.Inclusive,
		Latest:             latest,
		Limit:              limit,
		Oldest:             oldest,
		IncludeAllMetadata: opts.IncludeAllMetadata,
	})
	if err != nil {
		return nil, fmt.Errorf("slack: conversations.replies failed: %w", err)
	}
	messages := summarizeMessages(apiMessages, opts.IncludeRawBlocks)
	return &ConversationMessagesResponse{
		OK:         true,
		Messages:   messages,
		Count:      len(messages),
		HasMore:    hasMore,
		NextCursor: strings.TrimSpace(nextCursor),
	}, nil
}

// GetMessage fetches the single message at ts in channelID, so the update/delete
// tools can show a caller which message they are about to rewrite or destroy.
//
// conversations.history on its own is not enough. It only returns top-level channel
// messages, so for a thread reply Slack answers with the nearest *older* top-level
// message instead — precisely the wrong message to display above a delete
// confirmation. Every candidate's ts is therefore compared against the requested one,
// and only on a mismatch (or an empty page) does this fall back to
// conversations.replies.
//
// The replies fallback follows Slack's cursor rather than reading one page.
// conversations.replies returns a thread from its beginning no matter which member's ts
// was asked about, so a reply past the first page is unreachable without paging — and
// reporting it as absent would tell a caller their ts is wrong moments before a delete
// that will in fact succeed. The walk is bounded by maxMessageSearchPages; hitting that
// bound is reported through the second result rather than as "not found", so the caller
// can say "gave up looking" instead of "no such message".
//
// A message that simply isn't there is reported as (nil, false, nil) rather than an
// error, since "no such message" is a legitimate answer the caller should see rather
// than a failure — and conversations.replies' thread_not_found is exactly that
// answer wearing an error's clothes, so it is translated into the same plain miss.
// Other API errors are returned as-is and left for the caller to downgrade:
// chat.update and chat.delete need no history scope, so a token that can delete but
// not read must still be able to delete.
func (w *webAPITransport) GetMessage(ctx context.Context, channelID, ts string) (message *SlackMessageSummary, searchTruncated bool, err error) {
	if err := w.requireToken(); err != nil {
		return nil, false, err
	}
	channelID, err = w.ResolveChannelID(channelID)
	if err != nil {
		return nil, false, err
	}
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return nil, false, fmt.Errorf("slack: ts is required")
	}

	history, historyErr := w.GetConversationHistory(ctx, ConversationHistoryOptions{
		ChannelID: channelID,
		Latest:    ts,
		Inclusive: true,
		Limit:     1,
	})
	if historyErr == nil {
		if found := findMessageByTS(history.Messages, ts); found != nil {
			return found, false, nil
		}
	}

	cursor := ""
	for range maxMessageSearchPages {
		replies, err := w.GetConversationReplies(ctx, ConversationRepliesOptions{
			ChannelID: channelID,
			TS:        ts,
			Cursor:    cursor,
			Inclusive: true,
			Limit:     messageSearchPageSize,
		})
		if err != nil {
			// Slack's definitive "nothing exists at ts", not a failed read — translated
			// into the plain miss the doc comment describes.
			if isThreadNotFoundError(err) {
				return nil, false, nil
			}
			// Prefer the history error when both calls failed: history is the call that
			// covers ordinary channel messages, so its failure is the more informative one.
			if historyErr != nil {
				return nil, false, historyErr
			}
			return nil, false, err
		}
		if found := findMessageByTS(replies.Messages, ts); found != nil {
			return found, false, nil
		}
		cursor = replies.NextCursor
		if cursor == "" {
			return nil, false, nil
		}
	}
	return nil, true, nil
}

// isThreadNotFoundError reports whether err is Slack's thread_not_found error, which
// conversations.replies returns when no message — top-level or reply — exists at the
// requested ts.
func isThreadNotFoundError(err error) bool {
	slackErr, ok := errors.AsType[slackapi.SlackErrorResponse](err)
	return ok && slackErr.Err == "thread_not_found"
}

// findMessageByTS returns the message whose ts is exactly ts, or nil. It returns a
// pointer into messages, so callers must not retain it past the slice's lifetime.
func findMessageByTS(messages []SlackMessageSummary, ts string) *SlackMessageSummary {
	for i := range messages {
		if messages[i].TS == ts {
			return &messages[i]
		}
	}
	return nil
}

func summarizeMessages(messages []slackapi.Message, includeRawBlocks bool) []SlackMessageSummary {
	out := make([]SlackMessageSummary, 0, len(messages))
	for _, message := range messages {
		summary := SlackMessageSummary{
			Type:       message.Type,
			SubType:    message.SubType,
			User:       message.User,
			BotID:      message.BotID,
			Username:   message.Username,
			Text:       message.Text,
			TS:         message.Timestamp,
			Time:       timeFromTS(message.Timestamp),
			ThreadTS:   message.ThreadTimestamp,
			ParentUser: message.ParentUserId,
			ReplyCount: message.ReplyCount,
			ReplyUsers: message.ReplyUsers,
			Reactions:  summarizeReactions(message.Reactions),
			Files:      summarizeFiles(message.Files),
		}
		summary.Text, summary.Blocks, summary.Attachments = messageContent(summary.Text, message.Blocks, message.Attachments, includeRawBlocks)
		if message.Metadata.EventType != "" {
			summary.Metadata = message.Metadata
		}
		out = append(out, summary)
	}
	return out
}

func summarizeReactions(reactions []slackapi.ItemReaction) []MessageReaction {
	if len(reactions) == 0 {
		return nil
	}
	out := make([]MessageReaction, 0, len(reactions))
	for _, reaction := range reactions {
		out = append(out, MessageReaction{Name: reaction.Name, Count: reaction.Count})
	}
	return out
}

func summarizeFiles(files []slackapi.File) []MessageFile {
	if len(files) == 0 {
		return nil
	}
	out := make([]MessageFile, 0, len(files))
	for _, file := range files {
		out = append(out, MessageFile{
			ID:        file.ID,
			Name:      file.Name,
			Title:     file.Title,
			Mimetype:  file.Mimetype,
			Size:      file.Size,
			Permalink: file.Permalink,
		})
	}
	return out
}
