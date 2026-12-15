# Terminal palette discovery and recents-cap evidence

Date: 2026-12-14

Status: implemented and tested on macOS ARM64. Linux PTY and a persistent
cross-palette index remain open.

Related contracts:

- [Command palette](../specs/2026-12-02-command-palette.md), especially the
  opening list, search, Recent Boards and discovery rules.
- [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md).
- [Terminal parity audit](../TERMINAL-PARITY.md).
- [Board UI handoff](2026-12-14-terminal-board-ui-evidence.md), whose
  “Palette board discovery is synchronous” and “Empty-query Recent Boards is
  not capped” gaps this slice closes.

Scope owner: this track owns palette discovery and the empty-query recents cap
in `tui/internal/ui`. It did not change the workspace schema, board parsing,
ingest, filing, automation, agents, platform adapters or any Swift code. It did
not commit, push, open a PR, touch production notes, register handlers or launch
live providers.

## Behavior

1. **Background, batched, cancellable authorized discovery.** Opening the
   palette builds the command catalog, open boards and recents synchronously and
   returns a command. `startPaletteDiscovery` snapshots authorized `.md` paths
   that no open board or recent already represents. Each command examines at
   most `paletteDiscoveryBatchSize` (64) files off the UI goroutine, merges its
   board rows, and schedules the next batch. The palette renders and accepts
   keys between batches.
2. **Progress and results.** The status line reports
   `Indexing authorized boards… scanned/total` while scanning and
   `Indexed N authorized notes · M board(s)` when finished. Discovered rows are
   ordinary enabled Board rows (plus the existing Close board command rows) and
   zero-column or legacy `basic` marker boards qualify.
3. **Stale results and cancellation.** Every palette open increments a
   generation. A message from another generation, or a message that arrives
   with no palette open, is dropped. Closing the palette, activating a result
   or opening a new palette cancels the token; the next batch checks it at each
   file boundary and stops without further reads.
4. **Highlight and activation safety.** Arrow navigation records the chosen row
   ID. If discovery adds higher-ranked rows, the cursor follows the same result
   by stable ID; editing the query returns to the first enabled result. A Board
   row is revalidated for its Kanban marker immediately before activation. A
   target that lost the marker is disabled with
   `File unavailable or no longer a Kanban board`, the palette status asks for
   another result, and nothing is opened.
5. **Five-row Recent Boards opening cap.** Empty-query ranking hides Recent
   Boards and their Remove/Locate action rows beyond the first five entries, in
   persisted most-recent-first order. The full 20-entry persisted list stays in
   the palette items, so any typed query still searches and opens older
   recents. The status line reports `showing 5 of N recents` when the cap
   applies. Commands, views, filters, open boards, columns, drafts and notes
   keep their existing order and reasons.

## Red/green evidence (observed 2026-12-14)

The new tests are in `tui/internal/ui/palette_discovery_test.go` and
`tui/cmd/crow/palette_pty_test.go`. The first test run failed to compile because
the async API did not exist. After adding only the returned-command signature,
message/token types and the two `paletteItem` fields (no behavior change), the
tests failed behaviorally:

```text
$ cd tui && go test ./internal/ui -run 'TestPalette(Discovers|Discovery|Ignores|EmptyQuery|Requires)'
--- FAIL: TestPaletteDiscoversMarkedBoardsAcrossAuthorizedSourcesInBackground (0.01s)
    palette_discovery_test.go:57: opening the palette did not start background board discovery
--- FAIL: TestPaletteDiscoveryPreservesHighlightAndKeepsSearchResponsive (0.03s)
    palette_discovery_test.go:107: opening the palette did not start background board discovery
--- FAIL: TestPaletteIgnoresDiscoveryResultsFromAnEarlierPalette (0.01s)
    palette_discovery_test.go:174: opening the palette did not start background board discovery
--- FAIL: TestPaletteDiscoveryStopsWhenThePaletteCloses (0.01s)
    palette_discovery_test.go:217: opening the palette did not start background board discovery
--- FAIL: TestPaletteEmptyQueryCapsRecentsAndKeepsThemSearchable (0.00s)
    palette_discovery_test.go:285: empty-query recents = [], want the five most recent in order [Board 08 Board 07 Board 06 Board 05 Board 04]
--- FAIL: TestPaletteRequiresAFreshSelectionWhenABoardChangesBeforeActivation (0.00s)
    palette_discovery_test.go:326: mode = 0, want the palette to stay open for a fresh selection
FAIL
```

Green evidence after implementation (macOS 27.2.1, go1.27.1 darwin/arm64):

```text
$ cd tui
gofmt -l .                 # no output
go vet ./...               # pass
go test ./... -count=1     # all packages ok
go test -race ./... -count=1
                           # all packages ok
```

The behavior tests cover: deferred discovery of vault, card-with-acquired-marker
and marked zero-column/legacy boards while an unmarked note with headings stays
a Note; one-batch-at-a-time merging with a preserved manual highlight and a
responsive command query; rejection of a result produced for an earlier palette;
cancellation before the first read and between batches with zero post-close
reads; the five-of-eight empty-query cap in most-recent order with the oldest
recent still searchable and openable; and a board that loses its marker after
the palette opened, which stays disabled with a reason instead of opening.

## Real PTY evidence

`TestPaletteDiscoveryAndRecentsCapInARealPTY` starts the helper process in a
real PTY at 120×30 with a disposable workspace and vault: 2,500 plain notes,
seven recent boards, one never-opened marked board and one legacy `basic` board
(2,509 authorized notes). It drives raw key bytes and asserts rendered text and
the resulting board selection. One observed run:

```text
--- PASS: TestPaletteDiscoveryAndRecentsCapInARealPTY (1.20s)
    palette_pty_test.go:164: palette visible after 61ms; indexing of 2509 authorized notes completed within 43ms
```

The command row `Create New Board` was searchable while that indexing finished,
so palette opening and command search did not wait for vault-wide reads. The run
also asserted `showing 5 of 8 recents` after opening the discovered board, then
searched and opened the oldest (`Board 01`) recent, proving the cap does not
discard persisted history.

## Remaining gaps and limits

- **No Linux PTY run of this slice.** The code is portable and package tests are
  green; a Linux PTY pass remains for the next environment.
- **Discovery runs per palette open.** There is no persistent board index or
  watcher; a large vault is re-examined each time the palette opens and the
  progress line reports it. Revalidation covers activation, not a note/view
  target whose content changes while the list is open.
- **Pointer input and per-window persistence** after focus changes are still
  unimplemented, as recorded in the audit.
- **Update 2026-12-15:** discovered and recent-only boards no longer get
  `Close board:` rows. Close board is now emitted only for boards in the
  workspace's `OpenBoards` list; see
  [the palette Close board spec](../specs/2026-12-15-palette-close-open-boards.md).
  This supersedes this slice's earlier note that discovered boards kept those
  command rows.
- Linux/native accessibility passes do not apply the same way to the terminal;
  the PTY run covered 120×30 only for this slice.

## Files changed by this slice

- `tui/internal/ui/palette.go` — background batched discovery, generation and
  cancellation, highlight preservation, activation revalidation and the
  empty-query recents cap.
- `tui/internal/ui/model.go` — palette discovery state, token and message
  handling; `Update` dispatch; palette open call sites return commands.
- `tui/internal/ui/render.go` — indexing/indexed and recents-cap status line.
- `tui/internal/ui/inbox.go`, `tui/internal/ui/linkage.go` — propagate the
  palette command from the existing shortcuts.
- `tui/internal/ui/palette_discovery_test.go` (new) — six behavior tests.
- `tui/cmd/crow/palette_pty_test.go` (new) — real-PTY large-vault test.
- `docs/TERMINAL-PARITY.md` — palette row and progress paragraph.
- This document.

No other production file was modified.

## Independent verification

The 2,509-path PTY test passed in Linux ARM64 and AMD64 containers. The palette
appeared in 43 ms and 42 ms, respectively. Indexing finished within another
61 ms and 66 ms. Review reproduced an oversized board incorrectly appearing as
an enabled result. Discovery and activation now use the bounded Markdown
reader. The regression, full macOS race suite, and vet passed after the fix.
