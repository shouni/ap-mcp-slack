package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/shouni/ap-mcp-slack/internal/client"
)

// GetSlackMessageInput is the input for get_slack_message.
type GetSlackMessageInput struct {
	URL           string `json:"url,omitempty" jsonschema:"The message link from Slack's Copy link, e.g. https://example.slack.com/archives/C0123456789/p1700000000000100. Give this or channel_id and ts."`
	ChannelID     string `json:"channel_id,omitempty" jsonschema:"The channel ID of the message, when url is not given. Defaults to MCP_SLACK_CHANNEL_ID."`
	TS            string `json:"ts,omitempty" jsonschema:"The ts of the message, when url is not given."`
	ResolveUsers  *bool  `json:"resolve_users,omitempty" jsonschema:"Defaults to true: the users the message and its thread name (authors, repliers, mentions) are listed with their names under users. Set false to skip those lookups."`
	IncludeThread bool   `json:"include_thread,omitempty" jsonschema:"When true and the message is in a thread (as its parent or a reply), the thread is returned too, up to 100 messages, without the message itself (it is already under message); continue with get_slack_thread_replies and its next_cursor."`
}

// GetSlackMessageOutput is the structured output for get_slack_message.
type GetSlackMessageOutput struct {
	ChannelID string                      `json:"channel_id"`
	TS        string                      `json:"ts"`
	Message   *client.SlackMessageSummary `json:"message,omitempty"`
	// Note explains an absent Message or Thread, so a miss is not read as an empty one.
	Note string `json:"note,omitempty"`
	// ThreadTS names the thread Thread was read from: the ts to pass to
	// get_slack_thread_replies to continue it.
	ThreadTS string                               `json:"thread_ts,omitempty"`
	Thread   *client.ConversationMessagesResponse `json:"thread,omitempty"`
	// Users and UsersNote cover the message and its thread together, so the thread
	// carries no map of its own.
	Users     map[string]string `json:"users,omitempty"`
	UsersNote string            `json:"users_note,omitempty"`
}

// messageNote explains what get_slack_message could not return. A miss and a
// cut-short search are kept apart for the same reason as targetNote: only the first
// means the link or ts is wrong.
const (
	messageNoteNotFound        = "No message was found at this ts in this channel. Check the link, or the channel_id and ts."
	messageNoteSearchTruncated = "The search for the message was cut short (it may be a reply in a very long thread). The ts may still be correct; read the thread with get_slack_thread_replies."
	messageNoteThreadUnread    = "The message was read but its thread could not be"
)

// target works out which message the input names, from a link or from channel_id and ts.
func (in GetSlackMessageInput) target() (client.MessageLink, error) {
	if strings.TrimSpace(in.URL) == "" {
		if strings.TrimSpace(in.TS) == "" {
			return client.MessageLink{}, errors.New("slack: url, or ts (with channel_id or the default channel), is required")
		}
		return client.MessageLink{ChannelID: in.ChannelID, TS: strings.TrimSpace(in.TS)}, nil
	}
	if strings.TrimSpace(in.ChannelID) != "" || strings.TrimSpace(in.TS) != "" {
		return client.MessageLink{}, errors.New("slack: give either url or channel_id and ts, not both")
	}
	return client.ParseMessageLink(in.URL)
}

func (t *SlackTools) getSlackMessage(ctx context.Context, _ *mcp.CallToolRequest, in GetSlackMessageInput) (*mcp.CallToolResult, GetSlackMessageOutput, error) {
	link, err := in.target()
	if err != nil {
		return nil, GetSlackMessageOutput{}, err
	}
	channelID, err := t.client.ResolveChannelID(link.ChannelID)
	if err != nil {
		return nil, GetSlackMessageOutput{}, err
	}

	out := GetSlackMessageOutput{ChannelID: channelID, TS: link.TS}
	message, searchTruncated, err := t.client.GetMessage(ctx, channelID, link.TS)
	switch {
	case err != nil:
		// Unlike an update or delete preview, reading is the whole operation here.
		return nil, GetSlackMessageOutput{}, err
	case message == nil && searchTruncated:
		out.Note = messageNoteSearchTruncated
		return nil, out, nil
	case message == nil:
		out.Note = messageNoteNotFound
		return nil, out, nil
	}
	out.Message = message
	if in.IncludeThread {
		t.addThread(ctx, &out)
	}

	if resolveUsers(in.ResolveUsers) {
		messages := []client.SlackMessageSummary{*out.Message}
		if out.Thread != nil {
			messages = append(messages, out.Thread.Messages...)
		}
		out.Users, out.UsersNote = t.client.UserNames(ctx, client.MessageUserIDs(messages))
	}
	return nil, out, nil
}

// addThread adds the thread out.Message belongs to, if any.
func (t *SlackTools) addThread(ctx context.Context, out *GetSlackMessageOutput) {
	threadTS := out.Message.ThreadTS
	if threadTS == "" && out.Message.ReplyCount > 0 {
		threadTS = out.Message.TS
	}
	if threadTS == "" {
		return
	}
	thread, err := t.client.GetConversationReplies(ctx, client.ConversationRepliesOptions{
		ChannelID: out.ChannelID,
		TS:        threadTS,
	})
	if err != nil {
		// The message itself was read; losing it over the thread would throw away an
		// answer the caller can use.
		out.Note = fmt.Sprintf("%s: %v", messageNoteThreadUnread, err)
		return
	}
	out.ThreadTS = threadTS
	out.Thread = withoutMessage(thread, out.Message.TS)
}

// withoutMessage drops the message already returned under message from its thread.
// conversations.replies always includes the parent, and a reply's thread includes the
// reply, so without this the one message came back twice, long text and all.
func withoutMessage(thread *client.ConversationMessagesResponse, ts string) *client.ConversationMessagesResponse {
	kept := thread.Messages[:0:0]
	for _, m := range thread.Messages {
		if m.TS != ts {
			kept = append(kept, m)
		}
	}
	thread.Messages = kept
	thread.Count = len(kept)
	return thread
}
