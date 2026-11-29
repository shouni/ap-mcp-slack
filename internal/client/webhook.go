package client

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/shouni/go-http-kit/httpkit"
)

// webhookUserAgent is how this server identifies itself to Slack's webhook endpoint.
const webhookUserAgent = "ap-mcp-slack"

// webhookTransport posts messages through Slack Incoming Webhooks.
//
// Response bodies are capped by go-http-kit itself (httpkit.MaxResponseBodySize, a
// fixed 25MB), so a malicious or misbehaving webhook endpoint can't force unbounded
// memory growth; a real Slack incoming webhook only ever returns a few bytes.
type webhookTransport struct {
	webhookURL    string
	sourceLabel   string
	httpKitClient *httpkit.Client
}

func newWebhookTransport(cfg SlackClientConfig) webhookTransport {
	// Webhook posts are non-idempotent (they create a new Slack message), so retries
	// are disabled to avoid duplicate posts on transient errors. SSRF/DNS-rebinding
	// validation always stays on here; tests that need a loopback httptest server
	// build a webhookTransport literal directly rather than going through this
	// production constructor, so there's no config flag that could flip it off.
	//
	// The identity options are what stop go-http-kit's helpers from introducing
	// themselves as a browser. Its defaults exist for scraping sites that block
	// non-browser agents: by default every request goes through
	// addCommonHeaders, which sets a Chrome User-Agent plus the sec-ch-ua client
	// hints. Slack's webhook endpoint is an API and asks for none of that, so we
	// name the program instead and drop the hints.
	return webhookTransport{
		webhookURL:  strings.TrimSpace(cfg.WebhookURL),
		sourceLabel: strings.TrimSpace(cfg.SourceLabel),
		httpKitClient: httpkit.New(
			httpkit.WithTimeout(requestTimeout),
			httpkit.WithNoRetry(),
			httpkit.WithUserAgent(webhookUserAgent),
			httpkit.WithoutBrowserHeaders(),
		),
	}
}

// redactedWebhookURL stands in for the webhook URL wherever an error would print it.
const redactedWebhookURL = "[webhook URL redacted]"

// urlSecrets returns the strings an error must not carry: the webhook URL and its
// path. An Incoming Webhook URL is itself the credential (the secret is the last path
// segment, /services/T.../B.../<secret>), and it has no query for a redactor to strip.
func (w *webhookTransport) urlSecrets() []string {
	secrets := []string{w.webhookURL}
	if u, err := url.Parse(w.webhookURL); err == nil && len(u.Path) > 1 {
		secrets = append(secrets, u.Path)
	}
	return secrets
}

// scrubbedError is err with every secret replaced in its text. A transport failure
// (timeout, DNS, a blocked address) comes back from the HTTP client as "HTTP request
// failed (URL: <the webhook URL>)", and a tool error goes to the MCP client and so into
// the model's context and the transcript. Unwrap is kept so errors.Is still sees a
// context cancellation underneath.
type scrubbedError struct {
	err     error
	secrets []string
}

func (e scrubbedError) Error() string {
	msg := e.err.Error()
	for _, s := range e.secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, redactedWebhookURL)
		}
	}
	return msg
}

func (e scrubbedError) Unwrap() error { return e.err }

// Message is the JSON payload sent to Slack Incoming Webhooks.
type Message struct {
	Text        string           `json:"text,omitempty"`
	Blocks      []map[string]any `json:"blocks,omitempty"`
	Attachments []map[string]any `json:"attachments,omitempty"`
	ThreadTS    string           `json:"thread_ts,omitempty"`
	IconEmoji   string           `json:"icon_emoji,omitempty"`
	UnfurlLinks *bool            `json:"unfurl_links,omitempty"`
	UnfurlMedia *bool            `json:"unfurl_media,omitempty"`
}

// PostMessageResponse contains the relevant Slack webhook response details.
type PostMessageResponse struct {
	StatusCode int    `json:"status_code"`
	Body       string `json:"body"`
}

// WebhookConfigured reports whether an Incoming Webhook URL was configured. Tool
// registration uses it to leave the webhook tools out entirely when they could only
// ever fail, so a caller can't pick one and discover that at send time.
func (w *webhookTransport) WebhookConfigured() bool {
	return w.webhookURL != ""
}

// PreviewMessage builds the webhook payload without sending it.
//
// This checks the webhook URL even though it sends nothing: a preview whose payload
// can never actually be delivered is worse than useless, because the confirm-gated
// post flow asks a human to approve that preview first. Failing here surfaces the
// misconfiguration before anyone signs off on it, not after.
func (w *webhookTransport) PreviewMessage(msg Message) (Message, error) {
	if w.webhookURL == "" {
		return Message{}, fmt.Errorf("slack: webhook URL is required")
	}
	if strings.TrimSpace(msg.Text) == "" {
		return Message{}, fmt.Errorf("slack: text is required")
	}
	msg.Blocks = appendSourceLabelBlock(msg.Blocks, msg.Text, w.sourceLabel)
	return msg, nil
}

// PostMessage posts a message to Slack. It resolves the payload through PreviewMessage
// so what is delivered matches what a preview of the same input would have shown.
func (w *webhookTransport) PostMessage(ctx context.Context, msg Message) (*PostMessageResponse, error) {
	msg, err := w.PreviewMessage(msg)
	if err != nil {
		return nil, err
	}

	res, err := w.httpKitClient.PostJSON(ctx, w.webhookURL, msg)
	if err != nil {
		return nil, fmt.Errorf("slack: post webhook: %w", scrubbedError{err: err, secrets: w.urlSecrets()})
	}

	return &PostMessageResponse{
		StatusCode: res.Status,
		Body:       strings.TrimSpace(string(res.Body)),
	}, nil
}
