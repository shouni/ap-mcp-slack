package client

import (
	"strings"

	slackapi "github.com/slack-go/slack"
)

// messageContent is how a history message and a search match report their content: the
// text, or a plain-text rendering of the blocks and attachments when there is none, and
// the raw blocks and attachments only when the caller asked for them.
func messageContent(text string, blocks slackapi.Blocks, attachments []slackapi.Attachment, includeRaw bool) (string, any, any) {
	if strings.TrimSpace(text) == "" {
		text = fallbackText(blocks, attachments)
	}
	var rawBlocks, rawAttachments any
	if includeRaw {
		if len(blocks.BlockSet) > 0 {
			rawBlocks = blocks.BlockSet
		}
		if len(attachments) > 0 {
			rawAttachments = attachments
		}
	}
	return text, rawBlocks, rawAttachments
}

// fallbackText produces a best-effort plain-text rendering of a message's
// blocks/attachments, for the (mostly bot/app) messages that leave the
// top-level Text field empty and put their content in Block Kit or
// attachments instead. This lets summarizeMessages omit the much larger raw
// blocks/attachments payload by default without losing the message content.
//
// It takes the blocks and attachments rather than a slackapi.Message because
// search.messages returns its matches as a different type carrying the same two
// fields, and a block-only message must not read as empty there either.
func fallbackText(blocks slackapi.Blocks, attachments []slackapi.Attachment) string {
	var parts []string
	if text := blocksPlainText(blocks); text != "" {
		parts = append(parts, text)
	}
	if text := attachmentsPlainText(attachments); text != "" {
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n")
}

func blocksPlainText(blocks slackapi.Blocks) string {
	var lines []string
	for _, block := range blocks.BlockSet {
		switch b := block.(type) {
		case *slackapi.SectionBlock:
			if b.Text != nil && b.Text.Text != "" {
				lines = append(lines, b.Text.Text)
			}
			for _, field := range b.Fields {
				if field != nil && field.Text != "" {
					lines = append(lines, field.Text)
				}
			}
		case *slackapi.HeaderBlock:
			if b.Text != nil && b.Text.Text != "" {
				lines = append(lines, b.Text.Text)
			}
		case *slackapi.ContextBlock:
			for _, element := range b.ContextElements.Elements {
				if text, ok := element.(*slackapi.TextBlockObject); ok && text.Text != "" {
					lines = append(lines, text.Text)
				}
			}
		case *slackapi.ImageBlock:
			if b.Title != nil && b.Title.Text != "" {
				lines = append(lines, b.Title.Text)
			} else if b.AltText != "" {
				lines = append(lines, b.AltText)
			}
		case *slackapi.RichTextBlock:
			if text := richTextElementsPlainText(b.Elements); text != "" {
				lines = append(lines, text)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// richTextElementsPlainText walks the rich_text block element tree (sections,
// lists, quotes, preformatted code) and concatenates their text content.
// Non-text elements (users, channels, emoji, links without display text) are
// skipped rather than rendered, since this is a best-effort fallback, not a
// full rich_text renderer.
func richTextElementsPlainText(elements []slackapi.RichTextElement) string {
	var lines []string
	for _, element := range elements {
		switch e := element.(type) {
		case *slackapi.RichTextSection:
			if text := richTextSectionElementsPlainText(e.Elements); text != "" {
				lines = append(lines, text)
			}
		case *slackapi.RichTextQuote:
			if text := richTextSectionElementsPlainText(e.Elements); text != "" {
				lines = append(lines, text)
			}
		case *slackapi.RichTextPreformatted:
			if text := richTextSectionElementsPlainText(e.Elements); text != "" {
				lines = append(lines, text)
			}
		case *slackapi.RichTextList:
			if text := richTextElementsPlainText(e.Elements); text != "" {
				lines = append(lines, text)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func richTextSectionElementsPlainText(elements []slackapi.RichTextSectionElement) string {
	var b strings.Builder
	for _, element := range elements {
		switch e := element.(type) {
		case *slackapi.RichTextSectionTextElement:
			b.WriteString(e.Text)
		case *slackapi.RichTextSectionLinkElement:
			if e.Text != "" {
				b.WriteString(e.Text)
			} else {
				b.WriteString(e.URL)
			}
		}
	}
	return b.String()
}

// attachmentsPlainText renders the human-readable parts of legacy message
// attachments (pretext/text/fields/footer), skipping layout-only fields like
// color, image URLs, and action definitions.
func attachmentsPlainText(attachments []slackapi.Attachment) string {
	var lines []string
	for _, attachment := range attachments {
		if attachment.Pretext != "" {
			lines = append(lines, attachment.Pretext)
		}
		if attachment.Title != "" {
			lines = append(lines, attachment.Title)
		}
		if attachment.Text != "" {
			lines = append(lines, attachment.Text)
		} else if attachment.Fallback != "" {
			lines = append(lines, attachment.Fallback)
		}
		for _, field := range attachment.Fields {
			if field.Title != "" || field.Value != "" {
				lines = append(lines, strings.TrimSpace(field.Title+": "+field.Value))
			}
		}
		if attachment.Footer != "" {
			lines = append(lines, attachment.Footer)
		}
	}
	return strings.Join(lines, "\n")
}
