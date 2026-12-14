# Terminal saved-filter and standalone-view criteria editing evidence

Date: 2026-12-14

Status: implemented and tested on macOS ARM64. Linux PTY and a native Swift
criteria editor remain open.

Related contracts:

- [Product spec](../../SPEC.md) §6, which defines the aggregate filter builder,
  the criteria groups, duplicate names with stable UUIDs, rename/removal and
  view-specific selection preservation.
- [Command palette](../specs/2026-12-02-command-palette.md), especially Save
  Current Filter as a View…, standalone saved views, rename/removal through the
  same actions as aggregate views, applying saved text on activation, transient
  live-filter edits, and preserving or clearing selection under filtering.
- [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md), which asks for
  saved filters and standalone views in the terminal workflow.
- [Terminal parity audit](../TERMINAL-PARITY.md), whose palette row listed “Full
  criteria editing of an existing saved filter” as remaining work.
- [Board UI handoff](2026-12-14-terminal-board-ui-evidence.md), whose
  “Saved-filter criteria editing is not implemented” gap this slice closes.

Scope owner: this track owns in-place criteria editing for aggregate saved
filters and standalone board views in `tui/internal/{filters,workspace,ui}`. It
did not change the Swift app, board parsing, ingress, filing, automation, agents,
platform adapters or production data. It did not commit, push, open a PR,
register handlers or launch live providers.

## Spec warrant and decision

The explicit specs warrant the criteria set, stable UUID identity, duplicate
names, the same rename/removal actions for both scopes, applying a standalone
view's saved text on activation, keeping live filter edits transient, and
preserving selection when it remains visible. They do not spell out an “edit
criteria” command; the parity audit listed it as the remaining palette gap. This
slice therefore extends the existing saved-view contract rather than inventing a
second form:

- An aggregate filter edit reuses the same stepped builder as Save Current
  Filter as a View…, seeded from the stored filter, and updates that UUID in
  place. It never creates a duplicate, changes the parent view, or writes a note.
- A standalone view edit changes only its display name and saved filter text.
  Its UUID and board reference are preserved, so Recents/Locate and duplicate
  names continue to resolve by stable identity. The board Markdown is untouched.
- The native Swift app still offers rename/removal only. Criteria editing is a
  terminal parity extension requested by this track; no Swift behavior is
  claimed.

## Behavior

1. **Aggregate criteria editing.** Palette rows now include
   `Edit saved view: <name>…` for every stored filter. Activating one opens the
   existing sequence (`filter-name`, `filter-text`, `filter-projects`,
   `filter-sources`, `filter-tags`, optional `filter-tag-mode`,
   `filter-statuses`, `filter-conditions`) with every field pre-filled. The name
   is required, statuses and conditions are parsed, and the tag match accepts
   only `all` or `any`. A successful edit normalizes the criteria, keeps the
   stable ID and collection position, persists the workspace and leaves the
   transient text filter alone.
2. **Aggregate view and selection preservation.** Editing the active filter
   keeps the same view. The selected workspace card is anchored by path/membership
   and restored if it still matches; otherwise the nearest visible row is used,
   or the first remaining card when the current column becomes empty. The status
   line reports when the selection moved. Editing an inactive filter changes no
   screen or selection.
3. **Standalone view editing.** Palette rows include
   `Edit saved board view: <name>…`. Activating one seeds a two-step editor with
   the stored name and filter text. Both are required, the UUID and board
   reference stay fixed, and the board file is never written. If the edited view
   is the one currently applied to the open board (same board path and live
   filter text), the live filter updates immediately and the selected task is
   restored by task ID. If the task is hidden, the row selection is cleared so a
   card action cannot target a hidden task. Editing an unapplied view leaves the
   live filter alone.
4. **Cancel and failure.** Escape at any builder/editor step discards the draft
   and leaves the stored definition, view, screen and selection unchanged. A
   validation error keeps the prompt open with the message, and the previous
   definition remains in place until a valid step completes. A workspace save
   failure surfaces in the prompt and can be retried.

## Red/green evidence (observed 2026-12-14)

Tests were written first in `tui/internal/ui/criteria_edit_test.go`,
`tui/internal/filters/filters_test.go`,
`tui/internal/workspace/views_test.go` and
`tui/cmd/crow/criteria_pty_test.go`. The first UI run failed behaviorally
because the palette had no edit rows and dispatch opened no prompt:

```text
$ cd tui && go test ./internal/ui -run 'TestEditSavedFilter|TestEditStandaloneView|TestPaletteOffersEditActions' -count=1
--- FAIL: TestEditSavedFilterSeedsEveryCriterionAndKeepsStableIdentity (0.03s)
    criteria_edit_test.go:67: expected prompt "filter-name", got mode=0 kind=""
--- FAIL: TestEditSavedFilterPreservesSelectionIdentityWhenEarlierCardsAppear (0.02s)
    criteria_edit_test.go:166: expected a prompt, got mode=0 prompt=(*ui.promptState)(nil)
--- FAIL: TestEditSavedFilterCancelAndValidationLeaveDefinitionUnchanged (0.02s)
    criteria_edit_test.go:194: expected prompt "filter-name", got mode=0 kind=""
--- FAIL: TestEditSavedFilterMovesFocusWhenTheSelectedCardNoLongerMatches (0.02s)
    criteria_edit_test.go:246: expected a prompt, got mode=0 prompt=(*ui.promptState)(nil)
--- FAIL: TestEditStandaloneViewSeedsAndUpdatesTheAppliedBoardWithoutWritingIt (0.02s)
    criteria_edit_test.go:279: expected prompt "sview-edit-name", got mode=0 kind=""
--- FAIL: TestEditStandaloneViewLeavesAnUnappliedLiveFilterAlone (0.02s)
    criteria_edit_test.go:324: expected a prompt, got mode=0 prompt=(*ui.promptState)(nil)
--- FAIL: TestEditStandaloneViewCancelAndValidationPreserveTheDefinition (0.02s)
    criteria_edit_test.go:347: expected a prompt, got mode=0 prompt=(*ui.promptState)(nil)
--- FAIL: TestPaletteOffersEditActionsForSavedFiltersAndStandaloneViews (0.03s)
    criteria_edit_test.go:399: filter edit row = ui.paletteItem{ID:"", ...} (present=false)
FAIL
```

Three further behavior tests (inactive-filter isolation, empty-column fallback
and hidden-board-selection clearing) were added after this first red run and
pass with the implementation.

The domain tests first failed to compile because the update operations did not
exist. After adding only non-behavioral stubs, they failed as assertions:

```text
$ go test ./internal/filters ./internal/workspace -run 'TestUpdate' -count=1
--- FAIL: TestUpdateReplacesAllCriteriaAtTheSameIdentityAndPosition (0.00s)
    filters_test.go:278: saved filter editing is not implemented
--- FAIL: TestUpdateStandaloneViewKeepsIdentityBoardAndOrder (0.00s)
    views_test.go:16: UpdateStandaloneView reported a missing view
FAIL
```

Green evidence after implementation (macOS 27.2.1, go1.27.1 darwin/arm64):

```text
$ cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok, 527 runs
go test -race ./... -count=1                # all packages ok
GOOS=linux GOARCH=amd64 go build -o /tmp/crow-terminal-linux ./cmd/crow
GOOS=darwin GOARCH=arm64 go build -o /tmp/crow-terminal-darwin ./cmd/crow
                                            # both builds pass
```

The behavior tests cover seeded values for every aggregate criterion, stable ID
and order, duplicate names with parent detail, tag-mode validation, status
validation, cancel without persistence, active-view identity and transient text
preservation, editing an inactive filter without changing the active view or
selection, selection preservation when earlier cards appear, nearest-card
fallback, another-column fallback when the selected column empties, seeded
standalone name/text, applied-board live update and task-ID selection
preservation, clearing a hidden board selection, leaving an unapplied live
filter alone, board-byte preservation, and both palette edit rows.

## Real PTY evidence

`TestSavedFilterAndBoardViewCriteriaEditingInARealPTY` starts the helper process
in a real PTY at 120×30 with a disposable workspace: two Markdown members, a
marked board, one saved aggregate filter with a non-default text criterion and
one standalone board view. It drives raw key bytes through both editors and
asserts the rendered screen and the persisted workspace. One observed run:

```text
$ cd tui && go test ./cmd/crow -run TestSavedFilterAndBoardViewCriteriaEditingInARealPTY -count=1 -v
=== RUN   TestSavedFilterAndBoardViewCriteriaEditingInARealPTY
--- PASS: TestSavedFilterAndBoardViewCriteriaEditingInARealPTY (1.03s)
PASS
ok  	crow/tui/cmd/crow	1.323s
```

The run opened the palette, searched for the edit command, confirmed the seeded
name and text, replaced the text through the real prompt input, advanced every
remaining seeded step, and observed the workspace projection switch from Alpha
to Beta. It then opened the recent board, applied the standalone view, confirmed
the hidden Alpha task, edited the view's name and text in place, and observed
both tasks return. After quitting it reloaded the workspace JSON: the filter and
view kept their original IDs, the filter name and new text were stored, the
view's board path was unchanged, and the board file bytes were identical.

## Remaining gaps and limits

- **No Linux PTY run of this slice.** The packages are portable and both
  cross-builds pass; a Linux PTY pass remains for the next environment.
- **Native Swift still lacks criteria editing.** The Swift palette and sidebar
  offer rename/removal only. This slice does not claim native parity.
- **Duplicate names with the same parent remain visually ambiguous.** Both rows
  use the parent-view detail, matching the existing filter-row convention. The
  action still targets the correct stable ID, but the palette cannot distinguish
  two same-named filters with the same parent beyond order. A short stable-ID
  suffix or sidebar order would be a later presentation change.
- **No pointer input.** Edit rows are keyboard-activated like the rest of the
  terminal palette.
- **External changes during an open editor are not reconciled.** The editor
  holds a draft only; it writes the workspace at completion. A concurrent
  workspace writer that ignores Crow's coordination can still win between the
  final read and write, as with the existing rename/remove paths.
- **Standalone text cannot be edited to blank.** Creation already disables a
  blank standalone filter; this slice applies the same rule to editing. The
  aggregate builder still allows an empty criteria set.
- **Accessibility passes do not translate directly** to the terminal. Text is
  sanitized, prompts remain within 120×30, and no animation was added; a
  VoiceOver-equivalent review is not applicable to this TUI.

## Files changed by this slice

- `tui/internal/filters/filters.go` — `Collection.Update` replaces all criteria
  in place, preserving ID and order with normalization/validation.
- `tui/internal/filters/filters_test.go` — update identity/order and rejection
  tests.
- `tui/internal/workspace/views.go` — `UpdateStandaloneView` preserves ID, board
  reference and order; rejects missing IDs and blank names.
- `tui/internal/workspace/views_test.go` (new) — standalone update tests.
- `tui/internal/ui/filters_ui.go` — seeded aggregate edit draft, in-place update,
  workspace/board selection anchors, standalone view editor, tag-mode validation.
- `tui/internal/ui/model.go` — standalone view draft state.
- `tui/internal/ui/actions.go` — prompt dispatch/cleanup for the standalone
  editor and cancel handling.
- `tui/internal/ui/palette.go` — both edit rows and dispatch.
- `tui/internal/ui/criteria_edit_test.go` (new) — eleven UI behavior tests.
- `tui/cmd/crow/criteria_pty_test.go` (new) — real-PTY fixture.
- `docs/TERMINAL-PARITY.md` — palette row and checkpoint.
- `docs/specs/2026-12-14-terminal-crow.md` — terminal filtering limit now
  records the in-place editors and their remaining native/duplicate-label gaps.
- `docs/handoffs/2026-12-14-terminal-board-ui-evidence.md` — closed-gap note.
- `README.md` — palette line now mentions editing an existing saved filter or
  board view in place.
- This document.

No other production file was modified.

## Independent verification

The criteria editing PTY test passed in Linux ARM64 and AMD64 containers.
Independent review reproduced two issues. Editing an unapplied board view
with the same filter text as the applied view changed the live filter, and a
failed save left the changed criteria in memory. The applied view is now
tracked by ID. A failed save restores the original criteria. The two
regressions and the full macOS race suite and vet passed.
