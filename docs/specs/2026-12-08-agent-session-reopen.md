# Feature: Reopen an exited agent session

Status: draft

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

Reuse the [Prism handoff](../../exports/crow-macos-design/README.md) for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Write a red exit/reopen regression with controlled process events. Cover exit while open and hidden, unclean exit, launch failure and rapid reopen. Verify exact resume and actual typing in real Codex with disposable notes. Exercise live detach/reattach as a separate regression.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Acceptance criteria are specified. Implementation and verification are pending.
