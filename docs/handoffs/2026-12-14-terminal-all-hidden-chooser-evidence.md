# Terminal all-hidden column chooser — evidence

Date: 2026-12-14

Status: the audited all-hidden chooser gap is closed for keyboard, palette and
cancellation paths; guarded destination identity is covered by behavior tests
and a disposable macOS ARM64 PTY run. Linux PTY and native Swift parity were not
re-run in this slice.

Scope owner: this slice owns `tui/internal/ui/create.go`, the small board-state
addition in `tui/internal/ui/{model,board}.go`, the new
`tui/internal/ui/create_chooser_test.go`, and this evidence note. It appends a
closure note to the [board UI handoff](2026-12-14-terminal-board-ui-evidence.md)
remaining-gap bullet. No other track's production files were edited. No
production workspace, note, vault or board was read or written; no OS handler or
app registration, commit, push or PR was performed.

Related contracts:

- [Add a Kanban card](../specs/2026-12-03-add-kanban-card.md), especially the
  active-column, all-hidden, zero-column, duplicate-heading, cancellation,
  stale-revision and hidden-by-filter cases.
- [Board parity domain handoff](2026-12-14-terminal-board-parity-evidence.md)
  (`ResolveBoardTarget`, exact-column `InsertTask`, hidden results).
- [Board UI handoff](2026-12-14-terminal-board-ui-evidence.md), whose remaining
  gap this slice closes.

## What changed

- `boardState.activeColumn` records an explicitly active column and starts at
  `-1` on board open. Navigation, column selection, moves, removal, Add Column
  and successful creation set it. Creation no longer treats the cursor’s
  position as an active column, so a freshly opened or saved-view-filtered board
  with every card hidden reaches `NeedsColumnChoice`.
- The chooser lists every column in board order, numbers duplicate headings by
  occurrence, and stores the exact line-index column ID and heading occurrence.
  Choosing a number resumes the requested text or linked-Markdown composer.
- A captured destination tracks the board revision. If the board is reloaded
  while the composer is open, a fresh submission keeps the draft and explains
  the change instead of applying a stale line-index ID to the new revision. The
  chooser reopens against the current full board. The saved-note retry path
  re-resolves the captured heading and occurrence, so duplicate headings stay
  distinct and the note is never duplicated.
- Linked-Markdown creation resolves the destination before creating the note, so
  a missing destination cannot leave an orphan note.
- Submit paths reload the lock fixture before writing (in addition to
  `commitBoard`’s guarded revision and lock check).
- Escape cancels the chooser, Add Column continuation and composers without
  writing; cancelling Add Column also cancels the pending card.
- Zero-column text and linked-Markdown continuation were both exercised.
  Hidden-by-filter feedback is asserted for text and linked Markdown.

## Test-first evidence

New behavior tests were run first against the existing wiring. Representative
observed red output (`cd tui && go test ./internal/ui -run …`):

```text
--- FAIL: TestAllHiddenBoardTextCreateChoosesDuplicateColumnFromKeyboard
    create_chooser_test.go:46: expected prompt "choose-column", got mode=5 kind="new-board-card"
--- FAIL: TestAllHiddenBoardMarkdownCreateViaPaletteKeepsDuplicateIdentity
    create_chooser_test.go:87: expected prompt "choose-column", got mode=5 kind="new-markdown"
--- FAIL: TestAllHiddenColumnChooserCancelWritesNothing
    create_chooser_test.go:119: expected prompt "choose-column", got mode=5 kind="new-board-card"
--- FAIL: TestBoardCreateKeepsDraftWhenBoardChangesWhileComposerIsOpen
    create_chooser_test.go:237: mode=0, want the draft kept after the board changed
```

The chooser revision test was added with the guard; with the guard disabled it
failed as:

```text
--- FAIL: TestAllHiddenChooserRebuildsAfterBoardRevisionChanges
    create_chooser_test.go:216: expected prompt "choose-column", got mode=5 kind="new-board-card"
```

`TestZeroColumnMarkdownCreateContinuesAfterAddColumn` and
`TestZeroColumnAddColumnCancelCancelsCreation` passed on the pre-change tree;
they are recorded as audited acceptance checks, not red/green evidence.

Green evidence (macOS 27.2.1, go1.27.1 darwin/arm64):

```text
cd tui
gofmt -l internal/ui internal/markdown internal/cardcreation internal/vaults internal/filters
                                            # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test -race ./internal/ui ./internal/cardcreation ./internal/markdown \
  ./internal/vaults ./internal/filters -count=1
                                            # all ok
go test ./internal/ui -count=1 -v | grep -c '^=== RUN'
179                                         # 179 runs, 0 failures
```

New tests in `tui/internal/ui/create_chooser_test.go`:

- keyboard all-hidden chooser with duplicate headings, exact second `Archive`
  destination and hidden feedback;
- palette `New Markdown card` chooser, duplicate destination, vault note and
  hidden feedback;
- chooser cancellation from keyboard and palette with unchanged board bytes and
  no new notes;
- zero-column linked-Markdown continuation and Add Column cancellation;
- explicit empty active column skipping the chooser;
- chooser rebuild after a board revision change;
- draft retention when the board changes while the text composer is open.

Existing create acceptance tests still pass, including exact duplicate-column
insertion, zero-column text continuation, linked-note creation and immediate
resolution, collision proposals, partial-save retry without a duplicate note,
lock blocking and board-task reveal.

## Disposable PTY run

A Python PTY harness launched the built `cmd/crow` binary with a fresh
`CROW_WORKSPACE_PATH`, a disposable vault, `NO_COLOR=1` and a board with two
`Archive` headings. It drove real key bytes:

```text
PTY OK: all-hidden chooser by keyboard and palette, duplicate identity,
        cancel without writes, hidden text and linked Markdown feedback
Board: '---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Pty Note]]\n- [ ] Alpha\n## Archive\n- [ ] Old\n## Archive\n- [ ] Needle\n- [ ] Later\n'
```

Exercised paths:

- `/ zzz` hid every card; `Space n t` opened **Choose a column · filter hides
  every card** listing `1 To do`, `2 Archive`, `3 Archive (2)` with the
  all-hidden reason. Choosing `3` and entering `Needle` inserted only under the
  second `Archive`; the first was unchanged; `Hidden by filter` was reported and
  the filter stayed applied.
- `Space n m` opened the same chooser; Escape left the board bytes unchanged and
  the process running.
- After resizing to 32×14, `Ctrl+P → New Markdown card` opened the chooser,
  choosing `1` created the empty vault note `Pty Note.md` and inserted
  `- [ ] [[Pty Note]]` at the top of `To do`, with hidden feedback.

The harness, binary and fixtures live outside the repository in the session
temp directory and were removed after the run.

## Remaining limits

- No Linux PTY or native macOS UI run in this slice; behavior is covered by the
  portable Go tests and the macOS PTY run above.
- The native Swift implementation is unchanged. Cross-machine sync remains
  deferred by the feature spec.
- Active-column position remains an index across an external board refresh
  outside an open composer, matching the native index behavior; a composer that
  is open when the revision changes refuses the stale destination instead of
  silently mapping it.

## Independent verification

Real terminal checks on macOS ARM64 and Linux ARM64 and AMD64 containers
confirmed exact placement under the second duplicate heading, preserved
filtering, and cancel without creating a linked note or changing the board.
Review found that retrying an already-saved note after its original column was
removed could silently select another column. The retry now asks for a
replacement. The regression, macOS full Go race suite and vet passed.
