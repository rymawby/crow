# Feature: Add a card from Inbox

Status: implemented; interactive terminal verification pending

Date: 2026-12-16

Related: [Inbox](2026-12-04-inbox.md), [terminal Inbox](2026-12-15-terminal-inbox-default-and-board-layout.md).

## Problem and outcome

Create a title-only Inbox card directly from the Inbox screen without an external capture command.

## Scope and constraints

Use the existing capture service and its durable commit and automation rules. Do not create or modify a Markdown file. Preserve the existing `a` shortcut for adding a workspace file.

## Behavior and acceptance criteria

- Press `n` in either Inbox tab to enter a title; Escape cancels without a card.
- Empty titles stay in the prompt with an error. A successful submission opens Active Inbox with the new card selected and persists across reload.
- Capture failures remain visible and do not claim success.

## Design and decisions

Use a normal title prompt and existing capture ingress, with Crow as origin. Existing capture service handles concurrent workspace writes and events.

## Test plan

Test keyboard creation, empty input, cancellation and persisted state using isolated workspaces. Exercise the terminal path with a disposable workspace if available.

## Evidence and remaining work

The keyboard behavior test failed before implementation because `n` did not open a prompt, then passed after implementation. `go test ./internal/ui ./internal/ingress -count=1` and `go build -o /tmp/crow-inbox-verification ./cmd/crow` passed. The test uses a temporary workspace and checks empty title, cancellation, active-tab selection and persisted title. A separate real-terminal interactive check has not been run.
