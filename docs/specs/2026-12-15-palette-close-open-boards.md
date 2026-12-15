# Feature: Command palette Close board only for open boards

Status: implemented and verified with Go behavior tests, race/vet suites and cross-builds

Date: 2026-12-15

Related: [command palette](2026-12-02-command-palette.md), [terminal Crow](2026-12-14-terminal-crow.md), and [Inbox board jump](2026-12-15-terminal-inbox-board-jump.md).

## Problem and outcome

The command palette's background discovery added a `Close board: …` command for every marked Kanban board found in authorized vaults, even though those boards were never opened and therefore cannot be closed. Searching `close` listed the whole vault. `Close board` should only be offered for boards currently in the workspace's Open boards list, while recent and discovered boards remain available as ordinary Board destinations.

## Scope and constraints

- In scope: palette discovery and palette command generation; terminal tests and docs.
- Out of scope: leader Open boards switch/close behavior, recent-board removal, board file deletion, and native SwiftUI behavior.
- Compatibility: opened boards keep their palette Close board command; closing an open board still never deletes its file. Recent/discovered boards remain searchable and openable as Board rows.
- Safety: no file writes; removing the extra palette command rows changes no workspace records or source bytes.

## Behavior and acceptance criteria

- Given a vault containing marked boards that are not in `OpenBoards`, opening or searching the command palette does not show `Close board: …` rows for those discovered or recent-only boards.
- Given a board recorded in `OpenBoards`, the palette still shows its `Close board: …` command, and searching `close` returns only open-board close commands.
- Background discovery still adds marked boards as Board rows and preserves progress, cancellation, stale-result rejection, highlight preservation, archive/exclusion filtering and opening behavior.
- Board-only Inbox jump behavior is unchanged.

## Design and decisions

Keep Close board command creation in the workspace-backed palette builder where `ws.OpenBoards` is known. Stop emitting `board-close:` rows from the background discovery batch, which only proves a file is a marked board—not that Crow has it open.

## Test plan

- Red test first in `tui/internal/ui/palette_discovery_test.go`: an open board keeps its Close board row; a recent-only board and a background-discovered vault board get Board rows but no Close board rows; querying `close` lists only the open board.
- Regression: full Go suite, vet, race checks on affected packages, and cross-builds.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

`TestPaletteCloseBoardOnlyListsOpenBoards` was added first in `tui/internal/ui/palette_discovery_test.go` and failed because background discovery created `board-close:` commands for Discovered Board (a marked vault board not in `OpenBoards`); querying `close` returned both the open and discovered board close commands.

### Green behavior evidence

- Removed `board-close:` emission from `paletteDiscoveryCmd`; workspace-backed `buildPaletteItems` continues to emit Close board only for `ws.OpenBoards`.
- `TestPaletteCloseBoardOnlyListsOpenBoards` passes: open board retains its Close board command and query `close` returns only that row; recent-only and discovered boards remain Board rows without Close board commands.
- Full Go suite, `go vet`, race checks and cross-builds passed; `build/crow-terminal` was rebuilt.
