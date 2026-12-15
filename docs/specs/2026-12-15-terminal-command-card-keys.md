# Feature: Terminal Command card movement and deletion

Status: implemented and verified with Go behavior/PTY tests, race/vet suites and cross-builds

Date: 2026-12-15

Related: [product spec §15](../../SPEC.md), [terminal Crow](2026-12-14-terminal-crow.md), [board models](../adr/003-board-models.md), and [safe Markdown writes](../adr/002-safe-markdown-writes.md).

## Problem and outcome

The native Crow keyboard contract moves the selected card with Command+arrows (and Command+H/J/K/L), and removes the focused Obsidian Kanban card with Command+Backspace. Terminal Crow prominently advertised Shift+arrows as the movement binding, making Command look secondary even though the native shortcut was the intended primary contract. The terminal should advertise and handle Command movement first, keep a portable fallback for terminals that intercept Command, and support Command+Backspace deletion on standalone boards with the same lock and revision checks as the existing Remove card action.

## Scope and constraints

- In scope: terminal card movement shortcuts and helper text, standalone-board card deletion via Command+Backspace, terminal documentation, and Go behavior/PTY tests.
- Out of scope: native SwiftUI changes, workspace JSON schema changes, undo history, Inbox capture removal semantics, and deleting linked Markdown notes.
- Compatibility: plain arrows/H/J/K/L keep navigating focus. Command+arrows and Command+H/J/K/L move cards when the terminal forwards Command as Super or Meta. Shift+arrows and Shift+H/J/K/L remain portable fallbacks for terminals that intercept Command. Command+Backspace (and Ctrl+Backspace as a terminal fallback) removes only the focused standalone-board task.
- Safety: deletion uses the coordinated, revision-checked board write and lock checks; a stale external change, locked board, or missing selection refuses deletion without rewriting the board. Linked notes and unrelated board columns/cards are preserved.

## Behavior and acceptance criteria

- On a standalone board, Command+Left/Right moves the selected task to the adjacent column at the top and follows the selection; Command+Up/Down exchanges it with its neighbor in the same column. Command+h/j/k/l performs the same moves when the terminal reports the letter with Command/Super. Plain arrows and h/j/k/l only change focus. Meta-decoded Command sequences and Shift fallbacks continue to work.
- The board and legacy workspace footers/help advertise Command+arrows as the primary card-movement shortcut and identify Shift+arrows as a fallback.
- On a standalone board, Command+Backspace (Super/Meta) immediately removes the focused task from the board, preserves linked notes and all other cards/columns, leaves the workspace records consistent, and reports the removal. Ctrl+Backspace provides the same deletion fallback.
- Locked boards and boards changed externally reject deletion with the existing visible error and leave the board bytes untouched. With no selected card, Command+Backspace performs no write.
- Command+Backspace while a modal/prompt/editor is open is handled by that mode, not by board deletion.
- Help, `--help`, README, terminal spec, and tests document the Command-primary shortcuts and the Shift/Ctrl fallbacks.

## Design and decisions

Use the existing `moveSelected`/`moveBoard` and `removeSelectedBoardCard` paths so movement and deletion retain board parsing, lock checks, revision checks, linked-note preservation, automation/agent cleanup, and status rendering. Normalize lock-key modifiers before routing Command chords. Keep Shift fallback because many terminal emulators consume Command+arrow before the application sees it.

## Test plan

- Red behavior tests first in `tui/internal/ui/card_keys_test.go`: Command/Super and Meta arrows and letters move standalone-board cards; plain arrows only change focus; Command/Meta and Ctrl Backspace remove a focused card immediately while preserving linked notes; stale external changes, locks, and missing selection refuse deletion.
- PTY integration: drive the real binary on a disposable board with CSI-u Super sequences for right-arrow/letter movement and Super+Backspace deletion; verify board bytes and linked-note preservation.
- Regression: full Go suite, `go vet`, race checks, cross-builds, and rebuild of `build/crow-terminal`.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

New tests in `tui/internal/ui/card_keys_test.go` failed before the implementation: `Super+l` left the card in `To do` instead of moving it to `Done`; Super+Backspace and Meta+Backspace left the focused card in the board; locked, externally changed, and empty-selection board tests received no removal or lock/stale report.

### Green behavior evidence

- `cd tui && gofmt -l .` (no output), `go vet ./...` pass.
- `cd tui && go test ./... -count=1` all packages pass, including `card_keys_test.go` coverage for Super/Meta arrow and letter movement, Shift fallback, Command/Meta/Ctrl Backspace deletion, linked-note preservation, settings-block preservation, locked board refusal, external-change refusal, and empty selection.
- `cd tui && go test -race ./internal/ui ./cmd/crow -count=1` pass.
- Cross-builds passed for Linux AMD64 and macOS ARM64; `build/crow-terminal` was rebuilt.
- `cd tui && go test ./cmd/crow -run TestCommandCardMovementAndDeletionInARealPTY -count=1 -v` passed (0.69s): the real PTY sent CSI-u Super+Right, Super+Left, Super+l, and Super+Backspace; the board moved Alpha between columns, then deleted it while keeping Beta, Gamma, the board settings block and the linked note bytes; the screen advertised `Cmd+←↑↓→ move` and reported `Removed board card`.

### Limits and remaining work

- Whether a physical Command chord reaches the application is controlled by the terminal emulator; terminals that consume Command+arrow/Backspace still need the documented Shift+arrow and Ctrl+Backspace fallbacks.
- This slice changes the Go terminal runtime and docs only; Inbox capture removal keeps its existing `x`/action confirm flow and is not bound to Command+Backspace.
