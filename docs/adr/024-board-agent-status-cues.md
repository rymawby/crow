# 024 — Board agent status cues without misrepresenting process liveness

Status: accepted; recorded 2026-12-16. Extends ADR 016 and ADR 017.

## Context

Board cards showed the agent state as a flat text line ("Agent · Codex
running") that could not distinguish a submitted turn from an idle open
process, and Obsidian board card titles were prefixed with a literal `[ ]` or
`[x]` that duplicated the checkbox already visible in the raw Markdown. A
spinner was wanted, but process liveness alone cannot reliably indicate active
work versus awaiting input, so a naive "live ⇒ working" mapping would
misrepresent an idle, prompt-ready provider as busy.

## Decision

Render a card's agent state as a glyph plus a short label, derived from the
persisted session status and process state:

- **Working** (animated spinner): the active session status is `running` and
  its provider process is live. The `running` status is set on submit and
  cleared when the provider reports it is idle again (the OSC
  `\x1b]7501;state=idle` report that Codex and OpenCode emit when they return
  to their input prompt), so the spinner ends when the turn finishes rather
  than only when the process exits. It is a cue for a submitted turn, not proof
  that output is streaming.
- **Active** (static dot): a live process with a status other than `running`.
  Liveness alone is never presented as work.
- **Attention** (warning): an unsaved draft, a failed or interrupted session,
  or a `running` record whose process has gone.
- **Finished** (check): a record whose provider process exited cleanly (the
  explicit `finished` status), with no live process and no draft.
- **Idle** (hollow dot): an `idle` record with no live process and no draft —
  for example a session that was created but never ran, or one whose process is
  not currently live. This is never presented as a completed turn.

The spinner advances on the existing agent tick, which already runs while the
panel is open or any runtime is live, reusing a single frame counter so the
board animates without a new timer.

Board card titles drop the literal `[ ]` prefix; a checked task keeps a `✓`
cue and an unchecked task has no prefix, preserving the checked/unchecked
distinction without rewriting Markdown. Automation/T3 indicators are unchanged
and independent.

## Consequences

- The spinner is an activity cue for a submitted turn, not a claim of streaming
  output. The `running` status clears when the provider reports idle; a
  provider that never emits the OSC idle report still shows "working" until its
  process exits, which is stated as a limitation rather than hidden.
- "Finished" is a distinct persisted status set only on a clean process exit, so
  a never-run idle session is not mislabeled as completed. Existing workspaces
  whose records carry the old `idle` status for an exited session show "idle"
  rather than "finished" until that session runs and exits again.
- The removed `[ ]` shifts card-column geometry by the four removed cells; the
  board-layout test and any `[ ]`-asserting PTY rendering expectations were
  recalibrated, while source-file assertions are untouched.
- Red/green behavior tests are recorded in the
  [feature spec](../specs/2026-12-16-board-agent-cues.md).
