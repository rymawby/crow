# 012 — Manual T3 Code starts reuse automation tracking

Status: accepted; recorded 2026-12-14.

## Context

[The manual T3 handoff spec](../specs/2026-12-14-manual-t3-handoff.md) extends the leader Apps flow from a draft-only T3 link to an explicit **Start and track** action. The existing automation slice already persists runs in workspace JSON, polls `t3 thread show`, guards in-app movement and settles tracked threads. T3 Code's URL scheme can only open an unsent draft; only the supported `t3 thread start` CLI starts a run and returns its thread/run identity.

## Decision

- Apps → T3 Code first presents two distinct modes: **Start and track** (the CLI) and **Prepare draft** (the existing `t3code://new` link). Payload and project selection follow, and only the start mode submits a run.
- Project eligibility is mode-specific. Start accepts a catalog entry with a real T3 project id or path; a Crow-local fallback id alone is not a target. Draft still requires an `owner/name` repository because that is what the link matches.
- A confirmed CLI launch records an `AutomationRun` in workspace JSON with `manual = true`, `ruleID = "manual.t3"`, the returned thread/run identity, project/provider/model and the card key. No run is recorded for a failed, timed-out or draft result. Duplicate manual starts for the same attached card are suppressed.
- Tracking identity is the card that originated the handoff, not the payload focus. A board task that links a note sends the note's text and joins but records the board task key, so its indicator, duplicate guard, movement guard and completion stay on that task instead of the note.
- The same automation polling settles the thread. A requested thread with no CLI snapshot stays active and is marked `unknown`. **Mark T3 Code complete** marks only manual runs for that card complete; the T3 thread keeps running and configured automation runs remain active.
- Board runs key by `board:<path>#<line-id>` and also store the task title and the whole-board SHA-256 revision captured at launch. The indicator and movement guard attach only while the task at that line still has that title and the board revision is unchanged. A revision mismatch detaches the run, which prevents misattribution even when another task has identical text. Detached runs stay tracked, are listed on the board with a stop-tracking control, and can be cleared from the card's leader completion row.
- A confirmed launch reports whether its tracking record was persisted. A failed workspace write keeps the run tracked in memory for the session, reports that it will not survive relaunch, and never announces durable tracking.
- Existing workspaces decode unchanged: the new run fields are optional. Draft preparation never creates a run.

## Consequences

Manual and rule executions share one lifecycle and movement guard, which keeps settlement, persistence and unknown handling consistent. The tradeoff is that any external board edit detaches a manual board run instead of following the task, because a line id plus duplicate task text is not a durable identity; a whole-board revision is the fail-safe. The detached run is never hidden: it keeps polling, appears in the board's detached notice and the leader completion row, and can be cleared there. A future stable block id on Obsidian tasks could allow precise reattachment.
