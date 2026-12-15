# Feature: Terminal Inbox board jump and quieter palette opening list

Status: implemented and verified with Go behavior tests, race/vet suites, cross-builds and a real macOS ARM64 PTY fixture

Date: 2026-12-15

Related: [terminal Crow](2026-12-14-terminal-crow.md), [Inbox](2026-12-04-inbox.md), [command palette](2026-12-02-command-palette.md), [Inbox-default and board layout](2026-12-15-terminal-inbox-default-and-board-layout.md), and [ADR 022](../adr/022-terminal-inbox-default-and-aggregate-board-retirement.md).

## Problem and outcome

From Inbox, switching to a Kanban board required opening the general command palette or walking the leader menu. Opening `Ctrl+P` also showed every authorized Markdown note in its empty-query list, burying boards and commands under vault notes. A terminal user should be able to press one key in Inbox to open a board-only quick-jump list, while the command palette's opening list stays concise and still searches notes once a query is typed.

## Scope and constraints

- In scope: the Go terminal runtime, Inbox keyboard routing, board jump list and its background discovery, palette empty-query filtering, Obsidian exclusion/archive-folder filtering for listed and discovered items, and terminal docs/help.
- Out of scope: changing the native SwiftUI app, workspace JSON schema, source Markdown, board discovery markers, or locking/write paths.
- Compatibility: `b` on a standalone board still returns to Inbox. Lowercase `p` in Inbox still resumes an incomplete capture. `Ctrl+P` remains the command palette shortcut and now also accepts Command/Super+P and uppercase `P` from Inbox.
- Safety: the board jump list is read-only until selection, revalidates a board's marker before opening, keeps unavailable entries disabled with a reason, and never rewrites or deletes files.

## Behavior and acceptance criteria

- Given Inbox is active, when the user presses `b`, then a board-only jump list opens immediately. Its opening list contains only Kanban board destinations from the current/open boards, Recent Boards, and marked boards discovered in authorized vaults or memberships. Commands, views, columns, drafts and plain Markdown notes are not listed. Boards and notes inside an `Archive`, `Archived` or `Archives` folder, or matching the vault's Obsidian Excluded files (`userIgnoreFilters` in `.obsidian/app.json`), are omitted from the board jump, palette discovery and typed note searches; source files are never modified or deleted.
- Board discovery continues in background batches. The jump list opens before discovery finishes, reports scanning progress, ignores stale results after closing, and preserves a manually highlighted row by identity. Pressing Escape closes the jump list and returns to Inbox without changing files.
- Typing filters board names using the existing palette matching. Up/Down move through enabled boards, Enter reopens and validates the selected board, and an unavailable board remains visible and disabled with a reason. With no boards found, the list explains that no Kanban boards are available and Escape returns to Inbox.
- Given the command palette is opened with an empty query, its opening list does not include authorized Markdown note rows. Commands, board destinations, views, columns and drafts remain visible as before. Typing a nonempty query still searches authorized notes and opens the selected note detail.
- Inbox opens the command palette for `Ctrl+P`, Command/Super+P, `Ctrl+Shift+P`, and plain uppercase `P`. Option-modified chords do not trigger it, and lowercase `p` keeps its Inbox resume behavior.
- Help, footer text and README document Inbox `b` for board jump and the palette's note-search behavior. Existing workspace records, source bytes and the exclusion of the retired aggregate board are unchanged.

## Design and decisions

The Inbox `b` key opens the existing palette surface in a board-only mode backed by the same background discovery, ranking, marker revalidation and activation path. Board-only mode filters the ranked list to Board rows, including unavailable board rows so their reasons stay discoverable. No new persistence or source-file behavior is introduced.

The palette's empty-query ranking omits Note rows while retaining them in the searchable item catalog. This keeps notes reachable by typing without dumping a vault into the opening list.

Obsidian stores its Excluded files setting in `.obsidian/app.json` as `userIgnoreFilters`: plain path fragments match vault-relative paths case-insensitively and `/regex/` entries are treated as regular expressions (with optional `i`/`m`/`s` flags); malformed entries are ignored without failing startup. In addition, directory components named `Archive`, `Archived` or `Archives` (case-insensitive) are treated as archived, while a note or board merely named `Archive.md` stays visible. Excluded paths are filtered out of the authorized discovery set and out of recorded open/recent board listings for the palette and jump surfaces; explicit path opens and file contents are untouched.

## Test plan

- Red behavior tests first: Inbox `b` board-only list, background discovery, selection and return to Inbox; empty/unavailable board states; palette empty-query hides notes while nonempty query opens note detail; Inbox palette modifiers including Super+P, Ctrl+Shift+P and uppercase P; lowercase `p` unaffected; Obsidian `userIgnoreFilters` plain and `/regex/` rules, invalid regex tolerance, archive folders and archived open/recent boards omitted from both listings.
- Fixtures: temporary vaults, marked boards, unavailable recent board paths and isolated `CROW_WORKSPACE_PATH` JSON. Verify source bytes are unchanged and cancelling the jump list does not rewrite workspace JSON; selecting a board updates open/recent records only through the ordinary open path.
- Real PTY integration: drive the compiled terminal binary from Inbox with disposable boards and plain notes, press `b`, verify only boards appear and open one, then verify `Ctrl+P` does not list plain notes until queried.
- Regression: run full Go test suite, `go vet`, race checks on affected packages, and cross-build for macOS ARM64 and Linux AMD64.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

New tests were written before implementation in `tui/internal/ui/board_jump_test.go` and `tui/cmd/crow/board_jump_pty_test.go`. The first targeted run failed because the board-only palette surface did not exist:

```text
internal/ui/board_jump_test.go:48:61: m.palette.boardsOnly undefined (type *paletteState has no field or method boardsOnly)
internal/ui/board_jump_test.go:157:13: emptyModel.openBoardJump undefined (type *Model has no field or method openBoardJump)
```

After wiring the surface, the first behavior run failed because the unavailable-board reason was truncated behind the full path detail on a 120-column terminal. Palette rows now render a disabled reason before path detail; the targeted tests then passed.

### Green behavior evidence

- `cd tui && gofmt -l .` (no output), `go vet ./...` pass.
- `cd tui && go test ./... -count=1` all packages pass, including the new Inbox board jump, unavailable/empty list, quiet palette opening list, Command/Ctrl+Shift/uppercase-P shortcut tests, and Obsidian/archive exclusion coverage in `internal/ui/vault_exclusions_test.go` and `internal/vaults/exclusions_test.go` (plain path fragments, `/regex/` and `/regex/i` rules, invalid regex tolerance, archive folders, missing archived recent paths, unchanged workspace bytes).
- `cd tui && go test -race ./internal/ui ./internal/vaults ./cmd/crow -count=1` pass.
- Cross-builds passed: `GOOS=linux GOARCH=amd64 go build` and `GOOS=darwin GOARCH=arm64 go build` of `./cmd/crow` to disposable outputs.
- `cd tui && go test ./cmd/crow -run TestInboxBoardJumpAndQuietPaletteInARealPTY -count=1 -v` passed (1.17s). The real PTY started in Inbox with a vault containing `.obsidian/app.json` exclusions plus `Archived/` and `Ignored/` boards. `b` rendered `Crow · Jump to board` with the background-discovered `Ops Board` and no plain note, archived board or Obsidian-excluded board; Enter opened the board; Escape returned to Inbox; `Ctrl+P` showed the command palette without plain notes or excluded boards, typed `old board` stayed hidden, and typing `plain vault note` still found and opened the note detail. The active board, plain note, archived board and ignored board bytes were unchanged afterward.

### Limits and remaining work

- This slice changes the Go terminal runtime and terminal documentation only; no native SwiftUI, workspace schema or production data changes.
- Exclusion follows Obsidian's `userIgnoreFilters` setting for vault-relative paths, `/regex/` patterns with optional `i`/`m`/`s` flags, and conventional `Archive`/`Archived`/`Archives` folders; invalid patterns are ignored. Explicitly opening a known path and existing board files remain untouched. Files are not deleted or moved by Crow.
- The real PTY check ran on macOS ARM64. Linux cross-build succeeded; a Linux PTY run was not repeated for this small slice.
- Actual terminal emulators differ in whether physical Command+P is forwarded as Super+P or remapped to Ctrl+P; the Inbox and board handlers accept both terminal representations plus uppercase P, while ordinary Ctrl+P remains the portable shortcut.
