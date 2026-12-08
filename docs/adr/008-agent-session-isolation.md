# 008 — In-Crow agent sessions, staging and edit merge

Status: accepted and implemented, 3 December 2026. Claude remains unavailable because its CLI was
not installed for verification.

## Decision

Agent sessions are a first-class Crow surface. A session belongs to one aggregate workspace
membership ID, not a path. Each session has an ordered join stack, provider/conversation identity,
history and an edit mode. History, joins and T3 restore entries persist in the workspace JSON;
removing a card removes them, while archiving retains them.

The provider runs in a PTY inside Crow. Crow owns a staging directory per conversation containing
`draft.md`, read-only copies of joined files under `references/`, and an `AGENTS.md`. A generated
outer `sandbox-exec` profile:

- denies reads of the original selected note;
- denies writes to the original note and every joined/reference source;
- denies writes globally except the staging workspace and provider state/cache/temp paths.

The provider never receives a writable path to the original note. A staging directory by itself is
not treated as isolation; the outer profile is the boundary.

Codex is launched with its inner Seatbelt sandbox disabled
(`--dangerously-bypass-approvals-and-sandbox`) because nested Seatbelt application fails inside the
outer profile on current macOS. That is safe only because the outer profile is always installed.
OpenCode is launched with `--standalone`; without it the background OpenCode service runs outside
the profile, which a disposable probe demonstrated by reading the original note. Claude is not
offered until its adapter passes the same fixture checks.

The prompt composer is prefilled with a bracketed paste and is never submitted by Crow. Crow detects
the user's Return in the terminal, writes the current Crow draft to staging, starts one run for that
card and consumes only the join batch that was inserted. Results are read from the staging draft.
Joined prompt text expands the exact `{title}` token at composition time from the same displayed
target title as the panel; the stored join snapshot and the Markdown template remain verbatim.

Each spawn has a process generation and a process-local phase (`starting`, `ready`, `running`,
`exited`, `failed`). Closing the panel only detaches the UI. Reopening reuses a live process and
replaces an exited or failed one with exactly one fresh spawn, resuming the recorded provider
conversation when an ID exists. Late callbacks from a replaced process are ignored by generation and
manager identity.
Crow computes line hunks against the sent baseline and merges them into the current Crow draft:
clear hunks apply in Direct apply mode and grouped as one undo; overlapping or ambiguous hunks are
kept and shown as conflicts. Review mode shows the merged proposal and waits for Apply. Only `⌘S`
calls the existing revision-checked, lock-checked `FileRepository.save` path.

Provider availability and reasons come from `AgentProviderCatalog`. A provider that cannot meet the
shared contract is shown unavailable rather than silently replaced.

## Consequences

- The selected note is never written by a provider, and reference files remain read-only even if the
  provider edits a staged copy.
- Codex's inner sandbox is intentionally disabled; future Codex releases that support nested
  Seatbelt inside an outer profile should remove that exception and re-run the fixture checks.
- The terminal is real, so provider output/errors (including plugin-hook warnings) are visible and
  are not misreported as Crow failures.
- Reopening a conversation uses the recorded provider conversation ID; `New session` preserves the
  old entry. A failed resume keeps the entry and offers Retry/New session in the panel.
- The merge is line-hunk based. A very large response falls back to whole-document replacement only
  when the current draft is unchanged; otherwise it is surfaced as a conflict.

An opened Obsidian Kanban card resolves to the focused card. A card that is a wiki link to a note
targets that note; a plain card gets a task-scoped session whose draft is only the card's Markdown,
and explicit Save replaces only that card block in the board. Joined context uses the same focused
target. Provider verification
is recorded in [the agent-session feature spec](../specs/2026-12-02-leader-key-agent-sessions.md):
Codex 0.172.0 and OpenCode 2.4.2 passed; Claude was unavailable because its CLI was not installed.
