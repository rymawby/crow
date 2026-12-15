# Feature: Terminal Inbox default and standalone board column layout

Status: implemented and verified with Go behavior tests, race/vet suites, cross-builds and macOS ARM64 real PTY fixtures at wide and narrow widths

Date: 2026-12-15

Related: [Product spec](../../SPEC.md), [terminal Crow](2026-12-14-terminal-crow.md), [Inbox](2026-12-04-inbox.md), [terminal Inbox and Kanban transfers](2026-12-15-inbox-kanban-transfers.md), and [ADR 022](../adr/022-terminal-inbox-default-and-aggregate-board-retirement.md).

## Problem and outcome

The terminal was opening a synthetic aggregate board (`All work`) with fixed Triage, Backlog, Work, Done and Archive lanes. That projection was an implementation interpretation of the older native requirement, not the daily terminal workflow: Inbox captures and standalone Obsidian Kanban files are the real card surfaces. Wide standalone boards were also capped at five visible columns and 44 cells per column, wasting terminal width and hiding columns.

A terminal user starts in Inbox unless an explicit or resumable standalone board applies. Closing or backing out of the last standalone board returns to Inbox (or the screen the board was opened from). Aggregate fixed lanes are retired from normal runtime routes while their persisted workspace records, domain operations and headless/CLI compatibility remain intact. Notes and standalone boards remain reachable through ordinary discovery and detail paths. Standalone boards use the actual terminal width to show as many columns as readable, up to the board's own column count.

## Scope and constraints

- In scope: terminal startup and return destinations, public keyboard/palette/menu routes, discovery/detail access to notes and boards, standalone board column geometry at wide and narrow widths, and persistence compatibility.
- Out of scope: changing the native SwiftUI app; changing headless workspace filing/automation contracts; deleting workspace JSON records, memberships, filters, standalone views, open/recent boards, Linkage data or source Markdown; changing the Obsidian board file format.
- Compatibility: `ScreenWorkspace`, aggregate view/filter/placement logic and workspace schema remain in the codebase for legacy state, domain tests and headless filing/dispatch. They are not a normal public runtime destination. Existing workspace records and source notes are never deleted or rewritten by this retirement.
- Safety: keep revision-checked guarded board writes, lock checks, control-character sanitization, path authorization and `CROW_WORKSPACE_PATH` isolation unchanged.

## Behavior and acceptance criteria

- Given no explicit path and no valid resumable standalone board, launching the terminal shows Inbox Active (with any captures or empty-Inbox guidance), not `All work` or fixed workflow lanes. Persisted note memberships, overrides, filters and `lastView` decode and remain on disk unchanged.
- Given an explicit marked Kanban board path or a valid `currentBoardPath`, launching opens that standalone board. An unavailable or unmarked current board is cleared with a visible report and falls back to Inbox.
- Given a standalone board opened from Inbox or at startup, Escape, `b`, the Board action Back row and closing the last open board return to Inbox. Closing a board when another open board remains switches to the remaining board as before. If a board was opened from another screen, backing out returns to that originating screen. Inbox and Linkage used as root screens never fall back to the synthetic aggregate board.
- Public keyboard (`v`/`V`), palette view/filter entries, `Save Current Filter as a View`, Board/Leader back labels and menu routes do not navigate to the fixed aggregate board. Board filter, board creation, column management and standalone saved board views continue to work.
- Legacy member notes are searchable in the command palette and open in their note detail, editable when permitted by membership and lock state. Marked boards remain discoverable and openable from explicit prompt, palette discovery/open/recent entries, leader Open boards and detail/link actions. Opening or closing a board or note never deletes a source note or workspace record.
- Given a standalone board with 8–12 columns, visible column count is derived from actual terminal width, a readable minimum column width (22 cells) and 2-cell gaps, capped only by the board's column count. It is never capped by the fixed five workflow lanes. When all columns fit, available width is distributed across them (including any remainder cells) instead of capping columns at 44.
- Given a 0-column board, rendering and navigation do not divide by zero or panic. Given a 1-column board, it uses the available width without artificial gaps.
- Resizing a board preserves horizontal navigation and keeps the focused column selected and visible. Wide-character titles and cards are measured by display cells and stay inside their lane/lane gap without overwriting adjacent lanes or widget boundaries; rendering never exceeds the terminal width in normal board view.
- A board opened via explicit path, palette discovery or recent board still opens, can be navigated horizontally and vertically, and persists its file/workspace history like before.

## Design and decisions

- README/spec terminology now treats the fixed workflow board as a legacy/compatibility surface. New terminal behavior is Inbox-first and standalone-board-first. See [ADR 022](../adr/022-terminal-inbox-default-and-aggregate-board-retirement.md).
- Keep legacy aggregate code paths internally reachable for compatibility and targeted domain tests, but do not initialize the public app on that screen and do not offer normal runtime navigation into it.
- Board layout is a pure function of terminal width, minimum readable lane width, gap and the board's column count. Focused column index is preserved; only the visible column window shifts when the count changes.
- Lane content is truncated/padded by terminal display width (not bytes) so double-width characters and styled text respect exact lane boundaries.

## Test plan

- Red tests first: startup Inbox default for empty workspace and legacy notes, explicit/resumable board startup, unavailable board fallback, board Escape/back/close-last return to Inbox (and originating screen), absence of public palette/keyboard/menu routes into `All work`, legacy workspace records preserved, palette note discovery/detail editing, explicit board open/recent navigation.
- Board layout tests: 8–10 column board at wide (>5 visible columns and full-width distribution) and narrow (one readable column), focused column retained across resize, 0-column and 1-column safety, wide-character/emoji titles at lane boundaries, total rendered line width never exceeding terminal width.
- Integration/PTY: drive the real terminal binary with disposable workspace/notes/boards through a real PTY at wide and narrow sizes; verify Inbox startup, board open/recent, 8–10 column wide/narrow rendering, resize/focus, Escape/close returns to Inbox.
- Regression: run full Go test suite, `go vet`, race checks on affected packages and cross-build check; preserve unrelated uncommitted Alfred edits.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-15)

New tests were written before implementation in `tui/internal/ui/board_lifecycle_test.go` and `tui/internal/ui/board_layout_test.go`. Representative observed failures from `cd tui && go test ./internal/ui -run 'TestTerminalStarts|TestBoardBackEscape|TestBoardReturns|TestPaletteAndMenusExposeNo|TestExplicitBoardOpenPrompt|TestStandaloneBoard' -count=1`:

```text
--- FAIL: TestTerminalStartsInInboxWithoutAResumableBoard
    screen = 0, want Inbox by default
--- FAIL: TestTerminalStartsOnExplicitOrResumableBoardAndFallsBackToInbox
    unavailable current board startup = screen 0, want Inbox
--- FAIL: TestBoardBackEscapeAndCloseReturnToInboxOrOrigin
    Escape from board = 0, want Inbox
--- FAIL: TestStandaloneBoardUsesActualWidthForVisibleColumnCount
    width 46: visibleColumnCount = 1, want 2
    width 160: visibleColumnCount = 5, want 6
    width 200: visibleColumnCount = 5, want 8
    width 240: visibleColumnCount = 5, want 10
--- FAIL: TestStandaloneBoardAllColumnsFitDistributesFullWidthBeyond44
    visibleColumnCount = 5, want all 3
--- FAIL: TestStandaloneBoardHandlesZeroAndOneColumnLayouts
    zero-column visible count = 4, want 0
    one-column visible count = 5, want 1
--- FAIL: TestPaletteAndMenusExposeNoAggregateBoardRoutesFromInbox
    screen = 0, want Inbox
```

### Green behavior evidence

- `cd tui && gofmt -l .` (no output), `go vet ./...` pass, `go test ./... -count=1` all packages pass, including `crow/tui/cmd/crow`.
- `cd tui && go test -race ./internal/ui ./internal/workspace ./internal/filing ./internal/host ./internal/cli ./cmd/crow -count=1` pass.
- Cross-builds passed: `GOOS=linux GOARCH=amd64 go build` and `GOOS=darwin GOARCH=arm64 go build` of `./cmd/crow` to disposable temp outputs.
- New behavior tests cover Inbox startup for empty/note workspaces, explicit and resumable marked board startup, unavailable `currentBoardPath` fallback, board Escape/`b`/palette close/leader close-current returning to Inbox or originating Linkage/Inbox-from-board screens, root Inbox Escape/q, no public palette view/filter/menu routes into `All work`, preserved legacy workspace records/source bytes, member-note palette discovery/detail/editability, explicit prompt/leader/palette/recents board opening, 10-column board counts at 32/46/60/120/160/200/240/320 widths, full-width distribution beyond 44 cells, 0/1-column safety, focused-column preservation across resize and horizontal navigation, and wide-character/emoji lane boundaries with exact terminal-width lines.
- Existing tests that exercise retained internal/domain compatibility explicitly enter the legacy workspace surface through `newLegacyTestModel`/`enterLegacyTestWorkspace`; public cmd/crow PTY tests were moved to Inbox and standalone-board routes (including rules/automations via Inbox leader, leader navigation via a marked parent board, T3 handoff via a board task linked to a note, palette discovery of a member note, and criteria editing of a standalone board view).

### Real PTY evidence

`cd tui && go test ./cmd/crow -run TestInboxDefaultAndWideBoardColumnsInARealPTY -count=1 -v` drove the compiled terminal binary with disposable workspace JSON, a member note, a legacy saved filter, and a 10-column marked board:

```text
=== RUN   TestInboxDefaultAndWideBoardColumnsInARealPTY/wide
=== RUN   TestInboxDefaultAndWideBoardColumnsInARealPTY/narrow
--- PASS: TestInboxDefaultAndWideBoardColumnsInARealPTY (2.44s)
    --- PASS: .../wide (1.12s)
    --- PASS: .../narrow (1.32s)
```

Observed with disposable data:

- Wide 240×30: started on `Crow · Inbox · Active` (no `All work`/lane), palette had no `Legacy filter`/aggregate view rows, palette search opened `Crow · Board · Wide Board`, all `Lane 01`–`Lane 10` rendered at once, `l` moved focus through `● Lane 02`…`● Lane 08` with `▶ [ ] Card 08` selected, real PTY resize to 40×16 reduced the view to the focused `Lane 08` with `Lane 01` absent, resize back restored all 10 lanes, Escape returned to Inbox, and root Inbox Escape stayed on Inbox.
- Narrow 32×14: started on Inbox, opened the same board via palette, rendered only `Lane 01` (no `Lane 02`), seven Right-arrow presses followed focus to `Lane 08` with `Lane 01` absent, and Escape returned to Inbox then stayed there.
- After exit, disposable workspace JSON still contained the legacy member, `lastView: "Done"` and saved filter record; `currentBoardPath` was cleared, the board file still existed, and the source note bytes were unchanged.

Existing public PTY coverage was also rerun green (`cmd/crow` full package): Inbox Kanban transfers at 120×30/32×14, palette discovery/recents, external observation with live capture and open-note refresh, leader linked-board navigation via a marked parent board, rules/script editing and narrow rules screen, rule controls, binding rebind via a board task, criteria editing of a standalone board view, and T3 payload selection via a board task linked to a note.

### Limits and remaining work

- This slice changes the Go terminal runtime and docs only. It does not change the SwiftUI app, native workspace data or production files, and no production data, installs, commits, pushes or PRs were used.
- Linux PTY recheck for this specific slice was not rerun (cross-build succeeded); prior Linux PTY evidence remains in the earlier terminal handoffs. Real terminal emulator variations, IME/wide-character input, accessibility/VoiceOver and reduced-motion checks were not exercised.
- Legacy aggregate filters and fixed-workflow placement remain readable/writable by headless CLI and internal domain tests; they are intentionally not exposed as normal public navigation. No migration or deletion of legacy records was performed.

Independent Linux ARM64 and AMD64 terminal runs passed the ten-column
240×30 view, 32×14 overflow navigation, focus-preserving resize, and Inbox
return. Review also reproduced the Linkage launcher opening a remembered
board instead of history. Explicit board arguments retain precedence, while
a Linkage launch now overrides normal board restoration and keeps the saved
board path. The regression test covers that distinction.
