# 017 — Durable unsaved agent drafts without relaunch side effects

Status: accepted; recorded 2026-12-14. Supersedes the ADR 016 consequences clause
that kept the draft body and Undo stack process-only. ADR 016 still governs the
PTY host, staging boundary and process registry.

## Context

The terminal cutover must preserve SPEC.md's dirty-draft handling for agent
edits. ADR 016 deliberately kept the process registry process-local and did not
persist a draft body, Undo stack or readiness, so a relaunch before Save
returned to the disk revision and lost the unsaved Crow draft. Joins, session
history and edit mode already live in the revision-checked workspace document.
Persisting a live PTY is neither possible nor desirable, and a relaunch must not
start or resume a provider as a side effect.

## Decision

Persist the unsaved agent work product, not the process. One durable
`agents.DraftRecord` per card or board task is stored in `AgentState`, and its
content lives in a Crow-owned sidecar under `agent-drafts/` beside the terminal
workspace JSON. The sidecar contains the target baseline, agent merge base,
target revision, current draft, Undo text, edit mode, pending review proposal
and kept merge conflicts. The provider staging directory stays separate and
writable; recovery reads only the Crow-owned sidecar.

On launch, Crow loads the records and exposes them through the card's unsaved
indicator, the palette recovery row and the contextual action menu. It does not
start a provider, resume a conversation or write the original Markdown.
Opening a recovery row shows the draft in the agent panel with Save, Undo,
Review apply/reject and conflict details; `r` is the explicit provider restart.
A normal explicit session open may seed the provider from the recovered draft.

Save keeps the existing lock and captured-revision checks. A disk change since
the baseline blocks the save and keeps both versions; pending merge conflicts
remain visible. A successful save or an explicit discard removes the record and
its sidecar only after the workspace change is persisted. Unknown sidecar
versions and paths outside the Crow-owned draft folder are refused, and a
sidecar may never be the original target.

## Consequences

- The process registry remains process-local. Readiness, terminal input and a
  live PTY are never restored from disk; only the work product is.
- Sidecars are outside provider-writable staging so a provider cannot rewrite
  Crow's recovery state.
- A failed workspace save leaves the sidecar in place rather than losing the
  unsaved text. A stale or missing sidecar stays visible and can be discarded.
- The workspace schema remains backward compatible because the record is an
  optional field in the embedded agent state.
- Red/green behavior tests, PTY evidence and remaining limits are recorded in
  [the draft recovery handoff](../handoffs/2026-12-14-terminal-agent-draft-recovery-evidence.md).
