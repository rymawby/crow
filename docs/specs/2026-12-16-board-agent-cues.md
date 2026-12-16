# Feature · Board card agent status cues and checkbox-less titles

Status: implemented and verified on macOS ARM64 for the scoped board-card cues

Date: 2026-12-16

Related: [Product spec](../../SPEC.md), [terminal feature spec](2026-12-14-terminal-crow.md), [leader agent feature spec](2026-12-02-leader-key-agent-sessions.md), [ADR 016](../adr/016-portable-agent-pty-hosting.md), [ADR 017](../adr/017-durable-agent-draft-recovery.md).

## Problem and outcome

Board cards show the agent state as a flat text line ("Agent · Codex running", "Agent · needs attention") that cannot distinguish a submitted turn from an idle open process, and Obsidian board card titles are prefixed with a literal `[ ]` or `[x]` that duplicates the checkbox already visible in the raw Markdown.

This feature gives board cards an animated spinner while an agent turn is in flight, a distinct check cue when a session finished cleanly, a distinct warning cue when the user must act (unsaved draft, failed or interrupted session), and removes the redundant `[ ]` from board card titles while keeping a visible checked-state cue.

## Scope and constraints

- In scope:
  - A spinner glyph that animates on a tick while a card's agent session is marked running and its provider process is live.
  - Distinct glyphs and labels for finished and needs-attention states.
  - Removing the literal `[ ]` prefix from board card titles; checked cards keep a visible done cue. Markdown is never rewritten.
- Out of scope:
  - Deriving a real "streaming output vs. thinking vs. awaiting input" signal from provider terminal output. The spinner reflects a submitted turn whose process is still alive; see Design.
  - Workspace note cards have no checkbox, so only Obsidian board cards lose the `[ ]`.
- Existing behavior and compatibility:
  - The agent indicator remains a quiet trailing line on the card; the provider title and the joined-item line are unchanged.
  - Automation/T3 status (`workspaceCardIndicator`, `boardTaskIndicator`) is unchanged and independent of the agent cues.
- Source files and destructive-action constraints:
  - No Markdown is modified by this feature. Only the rendered card text changes.

## Behavior and acceptance criteria

- Given a board card with a submitted-but-unfinished agent turn (session status `running` and a live process), when the board renders, then the card shows an animated spinner that advances on subsequent ticks, and the label reads "working".
- Given a board card whose agent session has a live process that is awaiting input (not `running`), then the card shows a static "active" cue, not a spinner, so liveness is never presented as work.
- Given a card whose session ended cleanly, then the card shows a distinct finished cue (check) and label.
- Given a card with an unsaved draft, a failed session or an interrupted session, then the card shows a distinct attention cue (warning) and a reason.
- Given an Obsidian board with `- [ ]` and `- [x]` tasks, when the board renders, then the card titles no longer show the literal `[ ]`; the `[x]` task keeps a visible checked cue, and the source Markdown is unchanged.
- Given `NO_COLOR`, then the spinner and cues remain visible as plain glyphs.

## Design and decisions

- The signal for "working" is `record.Status == SessionRunning` (set on explicit submit) together with a live host. The `running` status is cleared when the provider reports it is idle again — the OSC `\x1b]7501;state=idle` report that Codex and OpenCode emit when a turn finishes — so the spinner ends when the turn completes, not only when the process exits. It is a cue for a submitted turn, not proof that output is streaming.
- A live process with status other than `running` renders as "active" (awaiting input), never as a spinner, because process liveness alone cannot distinguish working from waiting.
- "Finished" is a distinct persisted status set only on a clean process exit; an `idle` record with no live process (a session that never ran, or whose process is not currently live) renders as "idle" (hollow dot), never as a completed turn.
- The spinner advances on the existing agent tick (which runs while the panel is open or any agent runtime is live), reusing a single `spinnerFrame` counter so the board animates without a new timer.
- The checkbox prefix is removed from the title; checked tasks keep a `✓` cue and unchecked tasks have no prefix. This preserves the checked/unchecked distinction without duplicating the literal `[ ]`/`[x]`.
- A new ADR records the state-signal honesty decision.

## Test plan

- Red tests to write first:
  - `agentCardStatus` reports `working` for a running session with a live host, `active` for a live host with a non-running status, `finished` for a cleanly idle record with no draft, and `attention` for failed/interrupted or an unsaved draft.
  - `boardCardLines` renders an unchecked task title without `[ ]` and a checked task with a `✓` cue, and never changes the source Markdown.
  - The spinner glyph advances as `spinnerFrame` increments and is absent for the `active` state.
- Fixture data and isolation: temporary boards and workspace JSON; fake starter/process for deterministic state; no real notes.
- Integration and native UI scenarios: run the binary from a PTY and confirm a checked and an unchecked board card render without `[ ]`, and that a working agent card renders the spinner (using the existing real-PTY agent fixture).
- Regression: existing `[ ]`-asserting PTY expectations are updated only where they assert rendering, never where they assert the source file.

## Evidence and remaining work

### Green verification (observed 2026-12-16)

```text
cd tui
gofmt -l .                     # no output
go vet ./...                   # pass
go test ./... -count=1         # all 25 packages pass
go test -race ./internal/ui/ -run 'TestAgentCardState|TestBoardCardTitles|TestSpinnerGlyph|TestWorkingCard' -count=1   # pass
```

New coverage (`internal/ui/board_agent_cues_test.go`):

- `agentCardState` maps running+live to `working`, live+idle to `active`,
  `finished` (clean exit) to `finished`, a never-run idle record to `idle`,
  and failed/interrupted or an unsaved draft to `attention`; a live process
  alone is never `working`.
- `TestAgentTurnFinishClearsRunningStatus` submits a turn, feeds the provider's
  OSC `state=idle` report, and confirms the `running` status clears and the
  card becomes `active` instead of staying `working`.
- `boardCardLines` renders an unchecked task title without `[ ]`, a checked
  task with a `✓` cue, and leaves the source Markdown unchanged.
- The spinner glyph advances across the frame set and is absent for `active`.

The host-level OSC run-finish detection is covered in
`internal/agents/host_test.go` (`TestPTYHostFinishesARunOnOSCStateIdle`).

The `[ ]` removal is also exercised end-to-end in the real-PTY suite: the
board-layout wide-character test and the `leader_nav`/`retirement` PTY
expectations were recalibrated to the checkbox-less title, while all
source-file assertions are untouched.

### Limits and outstanding work

- The spinner ends when the provider emits the OSC `state=idle` report. A
  provider that never emits it still shows "working" until its process exits;
  that is a stated limitation, not a claim that streaming is ongoing (see ADR
  024).
- The spinner animates only while the agent tick runs (panel open or a live
  runtime). When no runtime is live there is no "working" state to show.
- "Finished" is a distinct persisted status set on a clean process exit.
  Existing workspaces whose records carry the old `idle` status for an exited
  session show "idle" rather than "finished" until that session runs and exits
  again.
- The checked cue is a `✓` glyph in the title; there is no dimming/strikethrough
  of completed cards in this slice.
