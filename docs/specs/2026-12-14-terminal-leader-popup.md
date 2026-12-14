# Feature · Terminal leader popup

Status: implemented and verified

Date: 2026-12-14

Related: [Crow leader key](2026-12-01-leader-key.md), [terminal Crow](2026-12-14-terminal-crow.md), and the user's LazyVim screenshot.

## Problem and outcome

Press Space to discover Crow commands while keeping the board and card selection visible. The popup follows the compact, bottom-right arrangement in the reference, with aligned keys, labels and expandable groups.

## Scope and constraints

- Use the current terminal actions, source protections and Prism colors. Show only commands applicable to the current board or selection. Preserve the full action list under `m` and the searchable palette under `Ctrl+P`.
- Keep the popup within the viewport, with a persistent dismissal hint and visible keyboard focus on narrow or short terminals. Plain-text cues remain available under `NO_COLOR`.

## Behavior and acceptance criteria

- Space opens the popup on either board. Letter keys enter groups or run visible actions. Up/Down and Enter select rows; Backspace returns to the parent and Escape or Space closes. An unmatched printable key closes without dispatching it to the board.
- Move includes valid empty and filter-hidden columns. A unique initial selects a destination and shared initials open a shortlist. Digits select visible numbered destinations. A long list scrolls with its selection. Duplicate titles remain distinct, and moves reuse the current guarded operations.
- New and Files provide applicable capture and file commands. Edit and Remove reuse existing editor and confirmation flows. Closing preserves board position.

## Design and decisions

Use a Lip Gloss overlay above the existing board and just above the bottom shortcut bar. Use Crow action labels and bindings and the reference screenshot's key/group arrangement.

## Test plan

Observe failing Go tests for board retention, direct key sequences, cancellation and narrow-terminal geometry. Exercise the rebuilt binary with temporary Markdown through a PTY and verify both opening and dispatch.

## Evidence and remaining work

- Go tests reproduced the full-screen menu, missing key sequences, and an initial resolving prematurely when its second match was on a later page. The revised tests pass, including popup retention, parent navigation, narrow layout, and moving to the intended duplicate column.
- `go test -race ./... -count=1` and `go vet ./...` passed on macOS ARM64 and Linux ARM64. The macOS ARM64 and both Linux builds were rebuilt.
- Interactive PTY checks used disposable notes at 120×24 and 32×14. They checked bottom-right placement with the board visible, moving with `Space m b`, Backspace to the parent, Escape dismissal, editor launch and save with `Space e`, and unchanged Markdown during a workspace move.
- The later [leader navigation checkpoint](../handoffs/2026-12-14-terminal-leader-navigation-evidence.md) adds linked-board shortlists with current-board exclusion and revision revalidation, eligible T3/Obsidian/default-editor Apps rows, and `Space o` open-board switch/close/history. Go behavior tests, the race and vet suites, three cross-builds and a disposable macOS ARM64 real PTY pass; live Obsidian delivery, installed handlers and accessibility remain open.
