# Feature: Terminal Shift card movement and deletion

Status: implemented and verified with Go behavior/PTY tests, race/vet suites and cross-builds

Date: 2026-12-15

Related: [product spec §15](../../SPEC.md), [terminal Crow](2026-12-14-terminal-crow.md), [board models](../adr/003-board-models.md), and [safe Markdown writes](../adr/002-safe-markdown-writes.md).

## Problem and outcome

Command chords clash with terminal and OS key handling on macOS, so card movement should use `Shift`+arrows (with `Shift+H/J/K/L` as the existing letter alternative), and standalone-board card deletion should use `Shift+Backspace`. Plain arrows navigate, and Command/Meta chords are left to the terminal instead of moving cards or changing focus. Deletion keeps the same lock and revision checks as the existing Remove card action.

## Scope and constraints

- In scope: terminal card movement/deletion shortcuts and helper text, standalone-board deletion via `Shift+Backspace`, terminal documentation, and Go behavior/PTY tests.
- Out of scope: native SwiftUI changes, workspace JSON schema changes, undo history, Inbox capture removal semantics, and deleting linked Markdown notes.
- Compatibility: plain arrows/H/J/K/L keep navigating focus. `Shift`+arrows move cards; `Shift+H/J/K/L` remain the letter alternative. Command/Super/Meta cards chords do not move the card or change focus. `Shift+Backspace` (and `Shift+Delete` forward delete) removes only the focused standalone-board task; unmodified Backspace and Command/Ctrl/Meta Backspace chords are non-destructive.
- Safety: deletion uses the coordinated, revision-checked board write and lock checks; a stale external change, locked board, or missing selection refuses deletion without rewriting the board. Linked notes and unrelated board columns/cards are preserved.

## Behavior and acceptance criteria

- On a standalone board, `Shift+Left/Right` moves the selected task to the adjacent column at the top and follows the selection; `Shift+Up/Down` exchanges it with its neighbor in the same column. `Shift+h/j/k/l` (uppercase) performs the same moves. Plain arrows and h/j/k/l only change focus. Command/Super and Meta arrow/letter chords are ignored without changing focus or rewriting files.
- The board and legacy workspace footers/help advertise `Shift+←↑↓→` for card movement, and help documents `Shift+Backspace` for board-card deletion.
- On a standalone board, `Shift+Backspace` immediately removes the focused task from the board, preserves linked notes and all other cards/columns, leaves the workspace records consistent, and reports the removal.
- Locked boards and boards changed externally reject deletion with the existing visible error and leave the board bytes untouched. With no selected card, `Shift+Backspace` performs no write.
- `Shift+Backspace` while a modal/prompt/editor is open is handled by that mode, not by board deletion.
- Help, `--help`, README, terminal spec, and tests document the Shift shortcuts and the non-destructive Command/Meta behavior.

## Design and decisions

Use the existing `moveSelected`/`moveBoard` and `removeSelectedBoardCard` paths so movement and deletion retain board parsing, lock checks, revision checks, linked-note preservation, automation/agent cleanup, and status rendering. Normalize lock-key modifiers before routing Shift chords, and return early for Super/Meta so terminal/OS shortcuts do not fall through to focus navigation.

## Test plan

- Red behavior tests first in `tui/internal/ui/card_keys_test.go`: Shift arrows and letters move standalone-board cards; plain arrows only change focus; Command/Super/Meta chords neither move cards nor change focus; Shift+Backspace/Delete remove a focused card immediately while preserving linked notes; non-Shift Backspace chords do not delete; stale external changes, locks, and missing selection refuse deletion.
- PTY integration: drive the real binary on a disposable board with xterm Shift+arrow and CSI-u Shift+letter/Shift+Backspace sequences; verify board bytes, footer text and linked-note preservation.
- Regression: full Go suite, `go vet`, race checks, cross-builds, and rebuild of `build/crow-terminal`.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

New `card_keys_test.go` expectations failed against the previous Command-key implementation: Command chords moved a card instead of being left to the terminal, non-Shift Backspace chords deleted a card, and Shift+Backspace on locked, externally changed, and empty-selection boards received no removal or lock/stale report.

### Green behavior evidence

- `cd tui && gofmt -l .` (no output), `go vet ./...` pass.
- `cd tui && go test ./... -count=1` all packages pass, including `card_keys_test.go` coverage for Shift arrows/letters, Command/Super/Meta no-op behavior, Shift+Backspace/Delete deletion, non-Shift Backspace safety, linked-note/settings preservation, locked board refusal, external-change refusal, and empty selection.
- `cd tui && go test -race ./internal/ui ./cmd/crow -count=1` pass.
- Cross-builds passed for Linux AMD64 and macOS ARM64; `build/crow-terminal` was rebuilt.
- `cd tui && go test ./cmd/crow -run TestShiftCardMovementAndDeletionInARealPTY -count=1 -v` passed (0.67s): the real PTY sent xterm Shift+Right, Shift+Left, CSI-u Shift+l, and CSI-u Shift+Backspace; the board moved Alpha between columns, then deleted it while keeping Beta, Gamma, the board settings block and the linked note bytes; the screen advertised `Shift+←↑↓→ move` and reported `Removed board card`.

### Limits and remaining work

- Plain Backspace and Command/Ctrl/Meta Backspace remain reserved for terminal/mode handling and do not delete board cards; deletion requires Shift+Backspace (or Shift+Delete).
- This slice changes the Go terminal runtime and docs only; Inbox capture removal keeps its existing `x`/action confirm flow and is not bound to Shift+Backspace.
