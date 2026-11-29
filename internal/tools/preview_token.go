package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/shouni/ap-mcp-slack/internal/client"
)

// ErrPreviewChanged is returned when a confirmed call does not match the preview its
// token came from: the input differs, or the message it targets has changed since.
var ErrPreviewChanged = errors.New("slack: this does not match the preview the token came from (the input differs, or the target message changed since); preview again")

// previewToken fingerprints what a preview showed: the tool, the payload that would be
// sent, and for update and delete the message it would overwrite or remove.
//
// confirm alone could not tell whether a preview had been seen at all: confirm=true on
// a first call wrote at once, a confirmed call could carry different input from the
// previewed one, and an update or delete acted on whatever the message said by then,
// even if someone had edited it after the preview. Every write tool therefore builds
// its preview on both calls, and a confirmed call goes ahead only when the token it
// carries is the token of the preview just built.
//
// The token is not a secret and guards against no attacker. It binds a confirmation to
// one preview, and it is stateless: nothing is stored between the two calls.
func previewToken(parts ...any) string {
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// checkPreviewToken compares the token a confirmed call carries with the token of the
// preview just built from the same input and the current state.
func checkPreviewToken(got, want string) error {
	if strings.TrimSpace(got) == "" {
		return fmt.Errorf("slack: preview_token is required with confirm=true; call without confirm first and pass back the preview_token it returns")
	}
	if strings.TrimSpace(got) != want {
		return ErrPreviewChanged
	}
	return nil
}

// targetState is what of a message goes into an update or delete token: who wrote it
// and what it says. Replies and their count are left out, so a reply arriving between
// the preview and the confirmation does not invalidate it; an edit does.
type targetState struct {
	Readable    bool   `json:"readable"`
	User        string `json:"user,omitempty"`
	BotID       string `json:"bot_id,omitempty"`
	SubType     string `json:"subtype,omitempty"`
	Text        string `json:"text,omitempty"`
	Blocks      any    `json:"blocks,omitempty"`
	Attachments any    `json:"attachments,omitempty"`
}

// messageState reduces a target message to its targetState. A message that could not
// be read (no history scope, not found) is its own state: a call previewed blind can
// be confirmed blind, but not once the message has become readable.
func messageState(m *client.SlackMessageSummary) targetState {
	if m == nil {
		return targetState{}
	}
	return targetState{Readable: true, User: m.User, BotID: m.BotID, SubType: m.SubType, Text: m.Text, Blocks: m.Blocks, Attachments: m.Attachments}
}
