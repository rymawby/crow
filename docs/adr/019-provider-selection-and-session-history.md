# 019 — Explicit provider selection and provider-scoped session history

Status: accepted; recorded 2026-12-14. Extends ADR 016 (PTY host) and ADR 017
(durable drafts) without changing the isolation, staging or recovery boundaries.

## Context

The agent contract requires a default provider, an explicit switch before
sending, a specific reason when an adapter is unavailable, and history that
reopens with the provider and conversation identity that produced it. The
terminal baseline had only a cycle action: it silently substituted the first
available adapter when the configured one was unavailable, rewrote the active
session record in place on a switch, and exposed no way to reopen an earlier
conversation. Those choices lost the previous provider's conversation identity
and contradicted "never silently switch".

## Decision

- The default provider is a workspace setting (`agentDefaultProvider`) with
  `codex`, `claude` or `opencode`; empty keeps Codex. It is editable through
  `crow settings set --agent-provider`, the action menu and the palette. Changing
  the default never starts a process.
- Opening a new session selects the default only when it is available. If it is
  unavailable, Crow shows that adapter's specific reason in a provider chooser
  and starts nothing until the user explicitly selects an available provider.
  There is no automatic fallback.
- Switching provider from a session is an explicit chooser action. It is refused
  while the current turn is running. Otherwise it stops that target's process,
  keeps the unsaved draft, Undo, review and joins, and creates a new session
  record. The previous record keeps its provider and conversation identity.
- Earlier sessions are listed per target with provider, status, resumability and
  time. Selecting one makes it active and resumes exactly its recorded provider
  and conversation identity. If that provider is unavailable, the entry stays
  and Crow reports the reason instead of substituting another adapter.
- A target has at most one live process. Opening, switching or resuming stops any
  other runtime for the same card or board task after capturing a resumable
  Codex conversation identity. Unrelated targets may still run concurrently.
- Every launch still goes through the existing isolation plan. The chooser only
  probes installed executables and isolation support; it never launches a
  provider to decide availability.

## Consequences

- Provider history is append-only for explicit switches and new sessions. A
  switch never rewrites the record that owned the earlier conversation.
- The unsaved work product is per target and survives session switches; it is
  still written only by explicit Save under the existing revision and lock
  checks.
- Joins remain per target and are neither consumed nor moved by a provider or
  session switch.
- Workspace documents without the new optional provider field still load and
  keep the Codex default.
- Red/green behavior tests, the real-PTY fixture and the disposable-binary PTY
  run are recorded in
  [the provider selection handoff](../handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md).

## Explicit restart for detached sessions

The existing provider remains pinned on reattach and ordinary reset. An explicit restart from the card menu can apply the current default to a detached session. Archive the prior conversation with its original provider and keep the editor process. See the [feature spec](../specs/2026-12-20-restart-agent-default.md).
