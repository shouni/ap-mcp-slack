# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

AP MCP Slack is a stdio-transport MCP (Model Context Protocol) server that exposes Slack messaging as MCP tools: Incoming Webhook posting, and Web API message post/update/delete, channel/history/thread reads, workspace-wide search, and user lookups. It is spawned by an MCP client (e.g. Codex) as a subprocess and communicates over stdin/stdout — there is no HTTP server or Cloud Run deployment involved.

Key dependencies (see `go.mod` / README.md):
- [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk) — official Go SDK for MCP
- [slack-go/slack](https://github.com/slack-go/slack) — Slack Web API client (chat.postMessage / chat.update / chat.delete, conversations.list / users.conversations / conversations.info / conversations.history / conversations.replies, search.messages, users.list / users.info / users.lookupByEmail, auth.test)
- [shouni/go-http-kit](https://github.com/shouni/go-http-kit) — HTTP client helpers (retry, SSRF/DNS-rebinding protection) used for the Incoming Webhook path

## Module

- Module path: `github.com/shouni/ap-mcp-slack`
- Go version: see `go.mod`

## Architecture

`main.go` → `internal/app` (DI container) → `internal/server` (stdio MCP server). `internal/client` composes two independent transports behind `SlackClient`: `webhookTransport` (Incoming Webhook, via go-http-kit, SSRF-protected, defined in `webhook.go`) and `webAPITransport` (token-authenticated Web API, via slack-go/slack, defined in `webapi.go` and split across `webapi_messages.go` for post/update/delete, `webapi_channels.go` for channel listing/paging/sorting, `webapi_history.go` for conversation history/replies/text extraction, `webapi_search.go` for workspace-wide message search, `users.go` for user lookup, and `auth.go` for auth.test; `slack.go` holds `SlackClient`/`SlackClientConfig` plus the shared paginator and source-label helper). `internal/tools` defines the MCP tools (message post/update/delete, channel listing/info/history, workspace-wide message search, user listing/lookup/resolution, auth info) and delegates to `SlackClient`.

Four invariants hold across these layers:

- **Registration is gated per transport.** `tools.Register` only advertises the webhook tools when a webhook URL is configured, and the Web API tools when a token is. A model picks from the advertised list, so a tool it has no credentials for must not be visible. `config.Load` fails when neither is set, since that would leave the server advertising nothing.
- **Every mutating tool is confirm-gated, and previewing is that gate rather than its own tool.** `post_slack_message`, `post_slack_message_as_user`, `update_slack_message`, and `delete_slack_message` all build and return a preview unconditionally, and only touch Slack when `confirm=true`. Update/delete previews resolve both the target message and the resolved replacement payload, so the caller sees what is about to be overwritten and what with. Do not add a `preview_*` tool: it would be a second route to the same payload, and which route a model picks would then decide whether the gate applies.
- **A confirmed call carries the token of its preview** (`tools/preview_token.go`). Each write handler builds its preview on both calls, fingerprints it with `previewToken` (the payload, plus `messageState` of the target for update and delete), returns the token on a preview and checks it with `checkPreviewToken` before the write. `confirm` alone let a first call write unseen, let a confirmed call differ from the previewed one, and let an update or delete act on a message edited in between (`TestConfirmNeedsTheTokenOfThePreview`). A new write tool must do the same; tests reach a confirmed call through `callConfirmed`.
- **A preview is byte-for-byte what gets sent.** The `Preview*` methods on the client are the only place the source-label footer is applied, and every send path (`PostMessage`, `PostWebAPIMessage`, `UpdateWebAPIMessage`) routes through the matching `Preview*` first. `buildContentOptions` doubles as the payload validator so a preview rejects exactly what a send would. A second footer implementation on a send path would drift from the one a human approved — `TestSentBlocksMatchPreviewedBlocks` pins this.
- **Paginated listings never drop what they fetched, and are always bounded.** `collectPages` in `slack.go` backs every listing (channels, joined channels, users); its comment gives the reasoning. The rules: a page's items are all kept even past `limit` (Slack's cursor resumes after the whole page); `maxListPages` caps the requests of one call; a rate limit partway through returns the fetched pages with the cursor and `retry_after_seconds` rather than an error (on the first page it stays an error). Route any new listing through it rather than hand-rolling a loop, and ask for whole pages when the filter keeps little (`ListUsers` with a query). `SearchMessages` is outside this: `search.messages` pages by number and is relevance-ranked, so later pages are the caller's decision (`next_page`).

Failing to *read* something is generally not a failure of the operation, and "we gave up looking" is never reported as "it isn't there". `chat.update`/`chat.delete` need neither a history scope nor `channels:read`, so `resolveTarget` degrades an unreadable message body or channel name into a note instead of an error, and `buildWebAPIPreview` does the same for a post's channel name, mentions and thread parent (`chat.postMessage` needs `chat:write` alone; only a mention of a user that does not exist stays an error, since it is wrong input); `GetMessage` distinguishes a truncated thread walk from a genuine miss (`targetNoteSearchTruncated` vs `targetNoteNotFound`) so a caller is not sent to re-check a `ts` that is fine; `ResolveUser` reports `search_truncated` rather than passing off a capped scan as a definitive `not_found`. Preserve both distinctions when adding lookups: only an operation with no determinable target is an error.

Tool descriptions in `tools/slack.go` say what a tool does and how to choose between neighbours, and never name the environment variable behind the token — a tool is only advertised once its credentials exist, so that detail is something the model cannot act on, paid for in context on every request. Credentials and OAuth scopes belong in `docs/tools.md`. The same constraint applies to `tools.ServerInstructions`, which states the cross-tool contract (confirm gate, default channel, pagination) once per session instead of once per description. Every tool also declares MCP annotations via the three constructors in `tools/slack.go` — read-only, additive write, destructive write; a new tool must be given the class its handler actually implements, because clients gate confirmation UI on these hints, and `ReadOnlyHint` on a tool that writes would let a client skip confirmation for a call that changes Slack (`TestRegisterAdvertisesToolAnnotations` pins the assignments).

## Conventions

- Comments, doc comments, error/log/panic messages and test assertion messages are English (moved 2026-11-10; do not mix Japanese back in). Error strings follow Go style: lowercase, no trailing punctuation (ST1005).
- MCP tool titles, tool descriptions, parameter descriptions (`jsonschema` tags), `tools.ServerInstructions` and the preview notes (`targetNote*`) are English too: they are the server's public interface.
- Japanese stays only as data: the default source label `ap-mcp-slack (MCP) 経由` posted to Slack (`config.defaultSlackSourceLabel`) and the test fixtures that use it. Test function and subtest names (`t.Run` names and table `name` fields) are English too.
- `README.md` is English and `README.ja.md` is its Japanese version; update the two together. `docs/tools.md` is English.
