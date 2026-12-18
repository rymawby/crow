# Feature: Reopen an exited agent session

Status: implemented, with native Codex verification

Date: 2026-12-08

Related: [Leader Key agent sessions](2026-12-02-leader-key-agent-sessions.md)

## Problem and outcome

After exiting Codex inside the terminal, closing the panel and reopening it can leave a terminal showing only the session ID and cursor. The user needs a usable composer or an actionable failure.

## Scope and constraints

Use the existing session, card and join models. Keep Markdown source writes behind explicit Save and the existing revision and lock checks. This contract supersedes the related session spec where behavior differs.

## Behavior and acceptance criteria

- Reproduce the reported Codex exit → Close → reopen sequence in a disposable workspace. Record the process lifecycle and identify the failing transition before choosing a fix.
- Closing a panel while the provider is alive detaches the UI and preserves the live process, current composer and run. Reopening displays that same conversation without a duplicate process.
- If the process exited, reopening starts a fresh terminal process for the saved conversation using its recorded provider and provider conversation ID. Successful resume reaches an interactive composer. A process that exited before a conversation ID existed starts cleanly under the existing Crow entry when no remote conversation was established.
- On spawn, resume or readiness failure, show an actionable reason and Retry or New session. New session is explicit when a recorded conversation could not be resumed. Keep history, unsaved draft and pending joins. A session ID line alone is insufficient evidence of readiness.
- Reset process-local readiness and input bookkeeping on restart, and ignore late callbacks from the terminated process. Handle rapid close/reopen with at most one live process for that conversation. Preserve sandboxing, original file protection and draft save guards.

## Design and decisions

The native Prism design handoff was retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)); preserve the existing terminal-appropriate Prism styling in the Go implementation for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Write a red exit/reopen regression with controlled process events. Cover exit while open and hidden, unclean exit, launch failure and rapid reopen. Verify exact resume and actual typing in real Codex with disposable notes. Exercise live detach/reattach as a separate regression.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Implementation (2026-12-08, branch `t3/agent-session-reopen` off merged main `1eca22f`):

- Red: `swift test --filter 'AgentSessionTests|AgentSessionReopenCoreTests|AgentRuntimeTests'` failed to compile with `cannot find type 'AgentProcessDriver' in scope`, after the new reopen, lifecycle and insertion tests were added first. The failure was the missing contract, not a pre-existing test failure.
- Green: the same targeted filter passed 51 tests, 0 failures. Full `swift test` passed 236 tests, 0 failures. `swift build` and `scripts/build-app.sh` completed.
- `AgentProcessLifecycle` is generation-checked: a late exit from a terminated process cannot mark a newer process ready, running, exited or failed. `stop()` also invalidates late callbacks.
- `AgentSessionReopener` reuses a live process and replaces an exited or failed one. Reopen resumes the recorded provider conversation when a non-empty conversation ID exists and starts cleanly when it does not.
- `AgentSessionManager.openSession`, `resume` and `retry` replace exited runtimes and stop any other runtime for the same target, so a rapid close/reopen keeps one process. `closePanel` still detaches without terminating a live process.
- Runtime tests with a fake process driver cover: close/reopen reuses the same runtime and one start; exit then reopen starts one replacement with `resume <conversation>`; a conversation that never started remotely starts without `resume`; a late callback leaves the replacement starting; stale runtimes are stopped.
- Spawn, readiness and delivery failures set an actionable state. The panel shows the reason with Retry (same conversation) and New session (new history record), while the draft and pending joins are preserved.
- Readiness requires a live process and the provider enabling the terminal’s bracketed-paste mode. A timeout offers Retry or New session. Real Codex verification exercised the composer after resume.

Native scenarios still to run in the integrated QA pass:

1. Start Crow with disposable `CROW_WORKSPACE_PATH` and `CROW_AGENT_STAGING_PATH`; open a disposable note; start Codex; send a message; exit Codex in the terminal; close the panel; reopen. Expect one resumed process and an interactive composer for the saved conversation.
2. Close the panel while Codex is alive, reopen immediately, and repeat rapidly. Expect the same conversation and one process (check `ps` for the staging directory).
3. Force a launch failure and a clean exit. Expect the reason plus Retry and New session; Retry resumes the same conversation, New session keeps history, draft and pending joins.
4. Confirm the original note stays read-only, no unsaved draft is written to disk, and Escape/panel sizing are unchanged (owned by the parallel layout worker).

### Integrated verification

With a disposable workspace, Codex exited inside the panel and showed Session ended. Close returned to the board. Reopening resumed the prior conversation, showed its earlier reply and accepted further typing. A focused regression covers resolving the recorded rollout from the canonical staging directory. OpenCode and Claude recovery were not repeated in the native app.

### 2026-12-14 terminal amendment

The terminal runtime now persists the unsaved agent draft, Undo, pending review,
kept conflicts, edit mode and captured revision in a Crow-owned sidecar, so
reopening after an app relaunch restores the work product without starting or
resuming a provider. The recovery panel and explicit Save/discard paths are
recorded in [the draft recovery handoff](../handoffs/2026-12-14-terminal-agent-draft-recovery-evidence.md)
and [ADR 017](../adr/017-durable-agent-draft-recovery.md). Process readiness,
terminal input and a live PTY remain process-local.

The terminal also lists earlier sessions per card or task and resumes the
selected record's own provider and conversation identity. A provider switch is
an explicit chooser action that appends a new history record and keeps the unsaved
draft, Undo, review and joins; it does not rewrite the earlier record. An
unavailable provider is reported with its specific reason and the record stays
available. See the
[provider selection handoff](../handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md)
and [ADR 019](../adr/019-provider-selection-and-session-history.md).
