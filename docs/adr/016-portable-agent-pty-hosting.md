# 016 — Portable interactive agent PTY hosting

Status: accepted; recorded 2026-12-14. Superseded in part by
[ADR 017](017-durable-agent-draft-recovery.md) for durable unsaved draft
recovery; the PTY, staging and process-registry decisions remain current.
Supersedes the ADR 013 statement that terminal actions never start agent work.

## Context

The Swift app already hosts provider terminals through a generated staging
workspace, a PTY, a line-hunk merge and explicit Save. The terminal cutover
needs the same user journey without AppKit, `sandbox-exec` or a second writable
workspace. Provider CLIs are interactive terminals; a pipe or one-shot command
cannot support an editable unsent composer, submit observation or exact resume.

## Decision

Run providers in a real PTY owned by `tui/internal/agents`. The host starts only
an explicit user action, detects readiness from the provider enabling bracketed
paste, writes input without submitting, and consumes joined-prompt identities
only after the caller observed Return and the PTY accepted it. Closing the UI
panel detaches; the runtime registry keeps the live process for the same card
or task. An exited process is replaced once and resumed with the recorded
conversation identity; a failed start exposes retry and an explicit new session.

Use one staging directory per session under the terminal workspace's
`agent-sessions/` folder. It contains `draft.md`, `AGENTS.md` and owner-read-only
`references/` copies. The provider's cwd is that directory and the original
note or board path is not passed as the editing target. Read `draft.md` changes
and merge them by line hunks; Direct apply updates the unsaved Crow draft with
Undo and Review holds the proposal. `ctrl+s` remains the only write, using the
original revision and lock checks.

Render the host through a concurrency-safe virtual terminal and strip its ANSI
when composing the Bubble Tea frame. Persist joins, session history, active
conversation and edit mode in the single revision-checked workspace document so
one save keeps agent and automation state atomic. Keep the process registry
process-local; do not persist a PTY, draft body, undo stack or readiness.

## Consequences

- Provider selection, command construction and resume arguments stay in the
  portable `agents` package. Provider-specific conversation discovery is an
  injected finder; Codex rollout scanning is implemented and tested with
  synthetic records.
- The portable host refuses to start a provider unless it can install an
  enforced boundary: a generated Seatbelt profile on macOS or a Bubblewrap
  read-only root with a writable staging bind on Linux. Original notes/boards
  and joined references stay write-protected, and capability data no longer
  claims live provider verification. Platform failures close the launch rather
  than falling back. The implementation and fixture evidence are in
  [the isolation handoff](../handoffs/2026-12-14-terminal-agent-isolation-evidence.md).
- An unsaved agent draft survives detach and a failed resume while the process
  is in memory. **Superseded by [ADR 017](017-durable-agent-draft-recovery.md):**
  the draft, Undo, review and conflict state now persist in a Crow-owned
  sidecar and are recovered without starting a provider, while the process
  registry and readiness stay process-local.
- Terminal input is process-local and provider readiness is a paste-mode signal,
  not proof that the composer is empty. Resuming prefill is therefore attempted
  only before the user types in this process and insertion is offered otherwise.
- No automation, capture, Linkage or T3 file is started by this host. Those
  tracks retain their own explicit boundaries.
