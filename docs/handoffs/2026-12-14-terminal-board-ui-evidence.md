# Terminal board UI cutover — evidence and remaining gaps

Date: 2026-12-14

Status: terminal UI/workspace integration implemented and tested on macOS ARM64.
Linux/Pty, large-vault performance and some confirmation paths remain unverified.

Scope owner: this track owns `tui/internal/ui` shared board navigation, model,
palette, leader, editor/creation and filter surfaces; `tui/internal/workspace`
only for filter, board and standalone-view state; and this document. It did not
edit `ui/inbox.go`, `ui/linkage.go`, the agent/`t3.go` files, `ingress`,
`filing`, `cli`, automation/handoff/agent packages, or platform adapters. No
commit, push, PR, production note or live handler registration was performed.

Related contracts:

- [Product spec](../../SPEC.md) §§6, 8–10, 14–15 and later amendments.
- [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md).
- [Command palette](../specs/2026-12-02-command-palette.md).
- [Leader key](../specs/2026-12-01-leader-key.md) and [edit/reveal](../specs/2026-12-02-leader-key-edit-selected-card.md).
- [New Kanban card](../specs/2026-12-03-add-kanban-card.md).
- [Board parity domain handoff](2026-12-14-terminal-board-parity-evidence.md)
  (the `filters`, `cardcreation` and `vaults` APIs this track wires up).
- [ADR 004](../adr/004-vaults-and-wiki-links.md), [ADR 009](../adr/009-new-card-creation.md).

## What this track wires into the real TUI

1. **Workspace schema.** `Workspace` now persists `filters`
   (`filters.Collection`, native JSON key names), `standaloneViews` and
   `recentBoards`. Load normalizes filters and validates unique filter/view IDs,
   required names and duplicate recent paths. Duplicate filter names remain
   valid. A `lastView` that names a removed filter falls back to `All work` in
   the UI. Native Swift workspaces are still rejected, never rewritten.
2. **Saved filters as views.** A filter ID is a first-class view: it groups by
   the five workflow columns, applies every criteria group, and persists as
   `lastView`. `v`/`V` cycle built-ins then saved filters and wrap both ways.
   `Esc` clears only the transient text. `Ctrl+P → Clear Filter Text` clears the
   text only; `Clear Saved View` returns to the saved filter's parent without
   deleting the definition. Transient text and saved text are shown separately
   as `filter “…” · saved “Name”`.
3. **Multi-field saved-filter builder.** `Ctrl+P → Save Current Filter as a
   View…` runs a stepped prompt that stores name, text, projects, sources, tags,
   Has all/Has any tags, statuses, locked/unlocked and available/missing with a
   parent view. The current transient text seeds the new filter. Duplicate names
   are allowed and palette rows gain secondary detail when names collide.
   Rename and remove use the same collection; removing the active filter returns
   to its parent. Cancelling writes nothing.
4. **Command palette** now includes Create New Board, Add Markdown Files, Focus
   Filter, Clear Filter Text, Clear Saved View, Save Current Filter as a View,
   Add Column, Jump to Column, Go Back, New Markdown card, saved filters, saved
   standalone board views, columns, built-in views, open boards with Close board,
   persistent Recent Boards, canonical authorized board discovery, notes, drafts
   and vault removal. Disabled rows carry a specific reason (for example
   `Filter is already empty`, `Nowhere to go back`, `File unavailable or no
   longer a Kanban board`). Arrow navigation skips disabled rows; Return never
   runs a disabled row; the first enabled row is highlighted on open.
5. **Back history and recents.** A per-window Back stack retraces
   board → view → board, skipping unavailable entries and reporting when nothing
   remains. Recent Boards deduplicate by canonical path, move a reopened board to
   the front, cap at 20, persist across launches, show missing files as
   unavailable, and offer Remove from Recents and Locate….
6. **Create New Board / Add Column / Jump to Column.** Create New Board uses a
   path prompt as the terminal Save-dialog substitute, writes the upstream
   zero-column template, opens it immediately, keeps workspace membership
   unchanged and records it in both Open boards and Recents. An existing
   destination requires an explicit Replace confirmation with lock and revision
   checks; a change after confirmation keeps the newer file and asks again.
   Add Column appends one level-two heading, preserves the `%% kanban:settings`
   block, allows duplicate headings and reveals the new column. Jump to Column
   reveals the column and selects its first visible card, or its header when the
   filter hides every card.
7. **Creation flows.**
   - Workspace quick text writes the authored text byte-for-byte, uses the
     first free ` 2` name, registers the note at the top of the active workflow,
     asks for a capture folder on first use, and keeps the draft if the folder is
     unusable.
   - Workspace `n m` validates the title, proposes a collision-free name without
     creating anything, creates an empty note after acceptance, registers it at
     the top of the active workflow and does not open the editor.
   - Board quick text resolves the destination when the composer opens, inserts
     at the top of the exact column identity (duplicate headings stay distinct),
     rechecks the lock, uses the guarded revision save, selects the new card, and
     reports `Card created · Hidden by filter` while keeping the filter and the
     previous focus when hidden.
   - Zero-column boards open Add Column and resume the same card type in the new
     column. Cancelling either step writes nothing. An all-hidden board chooser
     is implemented for the `NeedsColumnChoice` decision.
   - Board `n m` creates an empty note at the enclosing `.obsidian` vault root,
     otherwise the owning authorized root, otherwise the capture folder;
     inserts `[[name]]`; connects the enclosing vault; and makes the link
     resolve immediately. A collision is proposed before any file exists.
   - Note-first/board-second failures keep the saved note path visible and retry
     with the same note. A board changed on disk during retry is reloaded and
     the destination is re-resolved, so no second note is created.
8. **Missing wiki targets.** Passive link rendering still creates nothing.
   Explicit Enter on a missing link calls
   `vaults.CreateMissingTargetFor` with the note or owning board as the source,
   creates path-qualified parents inside the authorized root with `os.Root`
   containment and `O_EXCL`, connects an enclosing vault, refreshes the index,
   then opens the new target. Absolute/escaping/scheme targets report
   `That link points outside the authorized folder.` The containing note is
   never rewritten and ambiguous links never guess.
9. **Leader edit/reveal.** `Space r` reveals the selected source (exact file via
   `open -R` on macOS; containing folder via `xdg-open` on Linux) and performs no
   writes. Reload moved to `Space f r`, so `r` is no longer ambiguous. The New
   group offers `n t` and `n m` on zero-column boards; only a board lock disables
   creation.
10. **Board filtering.** Standalone filtering now uses `markdown.FilterBoard`,
    preserving column order and identity, matching title plus own indented
    Markdown, including audited fenced-content and tab-task behavior.

## Test-first evidence (observed 2026-12-14)

New behavior tests were written before the UI wiring compiled against real
flows; the first run produced behavioral failures rather than compile errors.
Representative observed red output (`cd tui && go test ./internal/ui -run …`):

```text
--- FAIL: TestSavedFilterViewFiltersMatchingCardsAndSurvivesReload
    cutover_test.go:56: view = "All work", want the saved filter ID
--- FAIL: TestSaveFilterBuilderStoresEveryGroupAndCanClearToParent
    cutover_test.go:83: expected prompt "filter-name", got mode=0 kind=""
--- FAIL: TestWorkspaceQuickCreateUsesActiveColumnTopAndAuthoredText
    cutover_test.go:146: open .../notes/Plan 2.md: no such file or directory
--- FAIL: TestWorkspaceMarkdownCreateProposesCollisionFreeName
    cutover_test.go:173: expected prompt "new-markdown", got mode=0 kind=""
--- FAIL: TestBoardCreateUsesExactColumnAndReportsHiddenCard
    cutover_test.go:214: message = "Added board card. Only the board file was rewritten.", want filtered visibility feedback
--- FAIL: TestBoardZeroColumnCreateContinuesAfterAddColumn
    cutover_test.go:229: expected prompt "add-column", got mode=5 kind="new-board-card"
--- FAIL: TestBoardLinkedNoteCreateResolvesImmediatelyAndUsesVaultRoot
    cutover_test.go:249: expected prompt "new-markdown", got mode=0 kind=""
--- FAIL: TestMissingWikiTargetCreatesOnlyOnExplicitActivation
    cutover_test.go:308: mode = 0, want links
--- FAIL: TestPaletteCreateNewBoardAndReplaceConfirmation
    cutover_test.go:334: expected prompt "new-board", got mode=0 kind=""
--- FAIL: TestPaletteAddColumnAndJumpToColumn
    cutover_test.go:377: expected prompt "add-column", got mode=0 kind=""
--- FAIL: TestPaletteBackRetracesBoardsAndViews
    cutover_test.go:414: first back: screen=1, want the workspace view
--- FAIL: TestRecentBoardsPersistAndCanBeRemoved
    cutover_test.go:435: recent boards = []workspace.RecentBoard(nil), want the opened board
--- FAIL: TestPaletteClearFilterIsDisabledWithAReason
    cutover_test.go:458: palette is missing Clear Filter Text
--- FAIL: TestStandaloneSavedViewAppliesTransientText
    cutover_test.go:484: expected prompt "board-view-name", got mode=0 kind=""
--- FAIL: TestLeaderRevealSourceAndReloadBinding
    cutover_test.go:516: path is empty
--- FAIL: TestLeaderNewGroupOffersMarkdownOnZeroColumnBoard
    cutover_test.go:539: New group does not offer both creation types on a zero-column board
```

Green evidence after implementation (macOS 27.2.1, go1.27.1 darwin/arm64):

```text
cd tui
gofmt -l internal/ui internal/workspace internal/filters internal/cardcreation internal/vaults internal/markdown
                                            # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test -race ./internal/ui ./internal/workspace ./internal/filters \
  ./internal/cardcreation ./internal/vaults ./internal/markdown -count=1
                                            # all ok
go test ./internal/ui -count=1 -v | grep -c '^=== RUN'
94                                          # 24 are new cutover tests
```

New tests in `tui/internal/ui/cutover_test.go` cover: saved-filter view
selection and reload with duplicate names; the full multi-field builder and
parent clear; workspace capture with collision, authored text and active-column
top insertion; first-capture folder choice; Markdown-card collision proposal;
exact duplicate-column insertion and hidden-by-filter feedback; zero-column
Add Column continuation; linked-note creation/resolution at the vault root;
linked-note collision acceptance; explicit missing-target creation and reuse;
Create New Board with Replace confirmation/cancellation; Add Column and Jump to
Column; Back across boards and views plus exhausted history; persistent recents
and removal; disabled palette reasons; standalone saved board views; reveal and
the separate reload binding; zero-column leader New rows; board lock blocking;
partial board save retry without a duplicate note; focus-filter select-all;
cycle-view inclusion of saved filters; and closing an open board while keeping
its file.

Workspace/domain packages remain green: `workspace` (filter/view/recent schema),
`filters` 12, `cardcreation` 13, `vaults` 18, `markdown` 37+ tests.

## PTY evidence

An independent Python PTY harness launched the built `cmd/crow` binary with a
disposable workspace, a disposable vault containing `.obsidian`, a board with
two columns and an `Archive` column, and `NO_COLOR=1`. It drove real key bytes
and asserted rendered text and resulting files. It passed at 120×30 and after a
SIGWINCH resize to 32×14:

```text
PTY OK: palette board open, leader markdown create, add column, saved filter,
32x14 palette, zero-column continuation
Board: ---\nkanban-plugin: board\n---\n## To do\n- [ ] [[Pty Note]]\n- [ ] Alpha\n## Archive\n- [ ] Old\n## Extra\n
Empty: ---\n\nkanban-plugin: board\n\n---\n\n## Todo\n- [ ] First\n
```

Exercised user paths:

- `Ctrl+P`, type a board title, Return opened the board (palette → board).
- `Space n m`, title `Pty Note`, Return created `Vault/Pty Note.md` and inserted
  `[[Pty Note]]` at the top of the active board column, reporting success.
- `Space c`, name `Extra`, Return appended `## Extra` after the existing
  columns.
- Palette Save Current Filter as a View completed the stepped builder and
  reported `Saved view`.
- At 32×14 the palette remained visible with its dismissal footer and the
  process stayed alive.
- On a zero-column board, `Space n t` opened Add Column; `Todo` then resumed the
  text composer; `First` produced `## Todo\n- [ ] First`.

The harness and the binary live outside the repository in the session temp
directory; no fixture is a real note or workspace.

## Remaining gaps and limits

- **Linux not exercised here.** No Linux PTY/native run was possible in this
  environment. `systemReveal` has a Linux `xdg-open <folder>` path and the Go
  packages are portable, but that path is unverified.
- **Palette board discovery is synchronous.** `buildPaletteItems` reads
  authorized Markdown to find marker-bearing boards. The spec asks for
  incremental discovery while the palette stays responsive; a large vault may
  pause on open. Recents and open boards are already persisted, so a subsequent
  cutover should index discovery in the background.
- **Empty-query Recent Boards is not capped at five rows.** Up to 20 persisted
  recents are built and the list scrolls; the five-row opening limit is not yet
  applied.
- **The terminal "sidebar" is the palette.** There is no persistent side pane;
  built-in views, saved filters and standalone views are palette rows.
- **All-hidden column chooser is not reachable through ordinary navigation.**
  The active column is always a valid identity, so `NeedsColumnChoice` (the
  domain rule for "filter hides every column and no column is active") is
  implemented but not exercised end to end. *Update: the later
  [all-hidden chooser checkpoint](2026-12-14-terminal-all-hidden-chooser-evidence.md)
  tracks an explicit active column, so keyboard, palette and cancellation
  paths now reach the chooser; a board reloaded during the composer no longer
  retargets a stale line-index destination.*
- **Create New Board uses a path prompt**, not a native save dialog. Replace,
  cancel, lock and revision checks are unit-covered; the "changed after
  confirmation" re-prompt and Locate… were not driven in a PTY.
- **Standalone view rename/remove** are implemented with stable IDs and
  duplicate names, but only activation/persistence is covered by tests; rename
  and removal were not PTY-checked.
- **Saved-filter criteria editing is implemented in a later slice.** The
  [criteria editing handoff](2026-12-14-terminal-criteria-editing-evidence.md)
  adds seeded, in-place editors for every aggregate filter criterion and for a
  standalone view's name/text, with stable IDs, cancel/validation, view and
  selection preservation, palette actions and a real-PTY fixture.
- **Recents/missing-board Locate…** validates the Kanban marker before opening
  but was not PTY-checked.
- **Accessibility and system appearance passes do not apply the same way** to a
  terminal UI; VoiceOver/Reduce Motion/Increase Contrast were not repeated.
  Text output is sanitized, the palette and leader popup fit 32×14, and no
  panic occurred at that size.
- **Filter text matching is Unicode simple-fold**, not locale/diacritic aware;
  no tag or project autocomplete.
- **Capture, automation, agent sessions, Linkage, filing and T3 handoff remain
  other tracks.** This track only wires board/filter/palette/leader/edit/reveal
  behavior. In particular, `Space a`, joined items, automation indicators and
  PTY agent hosting are outside this handoff.
- **The Swift authority is unchanged** for audited parser divergences 4–7 from
  the board-parity handoff (front matter comments, indented headings, fenced
  details, tab-after-checkbox tasks).
- During final verification another DeepSeek track added `ui/t3.go` and
  `ui/t3_test.go` mid-flight; this track did not edit them. The UI package
  briefly failed to build from that file's incomplete write, then passed again
  after that track finished. The final full-suite run above includes those files.

## Files changed by this track

- `tui/internal/workspace/workspace.go` — filters/standalone views/recents schema,
  validation and load normalization.
- `tui/internal/workspace/views.go` — new recent-board and standalone-view
  operations.
- `tui/internal/ui/model.go` — saved-filter view state, candidate matching,
  vault paths, history/creation/reveal fields, removed the old slug/heading
  backing-note writer.
- `tui/internal/ui/board.go` — open-board recents/vault connection, filtered
  board projection, history on back.
- `tui/internal/ui/render.go` — saved-view labels, split filter summary,
  no-match Clear affordance.
- `tui/internal/ui/palette.go` — full command catalog, filters/standalone
  views/recents/columns/discovery, disabled reasons, Back, creation routing.
- `tui/internal/ui/leader.go` — `n m`, zero-column New rows, `r` reveal,
  `f r` reload.
- `tui/internal/ui/actions.go` — prompt routing, filter select-all, new actions,
  confirmations.
- `tui/internal/ui/detail.go` — missing-link creation on explicit activation.
- `tui/internal/ui/create.go` (new) — named creation flows, zero-column/add-column
  continuation, board creation/replacement, partial-save retry.
- `tui/internal/ui/filters_ui.go` (new) — stepped filter builder, standalone
  board views, rename/remove, view labels.
- `tui/internal/ui/history.go` (new) — per-window Back stack.
- `tui/internal/ui/reveal.go` (new) — platform reveal.
- `tui/internal/ui/cutover_test.go` (new) — 24 behavior tests.
- `docs/TERMINAL-PARITY.md` — updated the palette, leader edit/reveal and new-card
  rows and the board progress paragraph.
- This document.

No other production file was modified.
