# Terminal board parity — domain evidence and wiring map

Date: 2026-12-14

Status: domain packages implemented and tested; terminal UI/workspace wiring and
native/PTY verification remain with the integration track.

Scope owner: this track owns only `tui/internal/markdown`, `tui/internal/vaults`,
the new `tui/internal/filters` and `tui/internal/cardcreation` packages, and this
document. `tui/internal/ui`, `tui/internal/workspace`, capture/automation,
handoff and Linkage work are owned by other tracks and were not edited. No
commit, push, PR, app uninstall, live handler registration or production note
was touched.

Related contracts:

- [Product spec](../../SPEC.md) §6 (views and filtering), §§8–10 (card identity,
  creation, links), §14 and later amendments (Obsidian boards, multiple vaults).
- [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md).
- [Terminal Crow](../specs/2026-12-14-terminal-crow.md) — outstanding items 112–114.
- [Add a Kanban card](../specs/2026-12-03-add-kanban-card.md).
- [Command palette](../specs/2026-12-02-command-palette.md) — saved filters, Create
  New Board, Add Column, focus/clear text.
- [Leader key](../specs/2026-12-01-leader-key.md) and [ADR 009](../adr/009-new-card-creation.md),
  [ADR 004](../adr/004-vaults-and-wiki-links.md).

## What this track delivers

1. **Portable saved-filter criteria** in `tui/internal/filters` with the exact
   native group semantics, native JSON key names, duplicate names with stable
   UUIDs, builder parsing/validation and parent-view helpers.
2. **Portable card creation rules** in `tui/internal/cardcreation`: Swift-parity
   title validation and filename derivation, first-free ` 2` collision suffix,
   exclusive note creation that preserves authored text, board insertion at the
   top of the exact column, linked-note tasks, hidden-by-filter outcomes,
   zero-column and all-hidden destination resolution, and partial-save errors.
3. **Secure missing-target creation** in `tui/internal/vaults`: enclosing
   `.obsidian` detection, longest authorized owning root, creation-root choice,
   path-qualified target resolution, and symlink-safe exclusive creation using
   `os.Root`.
4. **Board filter helpers and audited Markdown/Obsidian parser fixes** in
   `tui/internal/markdown`, plus the upstream zero-column new-board template.
5. This evidence and an exact wiring map for the UI/workspace track.

## Test-first evidence (observed 2026-12-14)

New APIs were first written as inert stubs so the red failures were behavioral
assertions, not compile errors. Representative observed failures before
implementation (`cd tui`, package-scoped runs):

```text
--- FAIL: TestMatchesCombinesGroupsAndSupportsAllOrAnyTags
    filters_test.go:35: expected a candidate matching every group to match
--- FAIL: TestTextMatchesOnlyTitleAndPreview
    filters_test.go:57: text "plan" should match title or preview
--- FAIL: TestCollectionKeepsDuplicateNamesWithStableIDs
    filters_test.go:153: IDs = "" / "", want distinct non-empty IDs
--- FAIL: TestFilterJSONRoundTripsNativeShapeAndDefaults
    filters_test.go:228: encoded filter is missing "parentView": {"id":"id","name":"Plan","text":"plan"}

--- FAIL: TestSafeFilenameDerivesFromTheFirstLine
    cardcreation_test.go:41: SafeFilename("Plan: launch / review\nBody") = "", want "Plan- launch - review"
--- FAIL: TestAvailableNameUsesSpaceSuffixFromTwo
    cardcreation_test.go:58: available name = "", want Meeting notes 3
--- FAIL: TestCreateNotePreservesAuthoredTextAndNeverOverwrites
    cardcreation_test.go:76: first path = ""
--- FAIL: TestInsertTextCardReportsFilteredVisibility
    cardcreation_test.go:162: a card hidden by the active filter must report Hidden
--- FAIL: TestResolveBoardTargetAppliesActiveVisibleAndZeroColumnRules
    cardcreation_test.go:208: a zero-column board must request Add Column

--- FAIL: TestMissingNestedTargetCreatesAnEmptyFileAndReusesIt
    creation_test.go:19: the first activation should create the target
--- FAIL: TestAbsoluteEscapingAndSchemeTargetsAreRejected
    creation_test.go:95: TargetPath("/etc/passwd") error = <nil>, want ErrUnsafeTarget
--- FAIL: TestSymlinkAncestorsAndTargetsCannotEscapeTheRoot
    creation_test.go:118: TargetPath("escape/New note") error = <nil>, want ErrUnsafeTarget
--- FAIL: TestEnclosingVaultPrefersTheNearestObsidianRoot
    creation_test.go:161: expected an enclosing vault
--- FAIL: TestConcurrentCreationDoesNotOverwriteOrDuplicateContent
    creation_test.go:266: created counts = 0, want exactly one creator

--- FAIL: TestParseBoardIgnoresFrontMatterColumnsAndCards
    parity_test.go:12: columns = [{ID:2 Title:"Not a column"} {ID:6 Title:"Real"}], want only Real
--- FAIL: TestIndentedHeadingStaysInsideItsCard
    parity_test.go:33: columns = [{Title:"Do"} {Title:"Subsection"}], want only Do
--- FAIL: TestTaskWithTabAfterCheckboxIsACard
    parity_test.go:45: cards = []markdown.Item(nil), want two tab-separated tasks
--- FAIL: TestFencedCardContentIsRetainedButNotParsedStructurally
    parity_test.go:71: details = []string(nil), want the indented fenced block
--- FAIL: TestFenceClosesOnlyWithTheSameMarkerAndLength
    parity_test.go:78: cards = [Card], want Card and Next
--- FAIL: TestNewBoardTemplateIsAZeroColumnMarkedBoard
    parity_test.go:112: template did not carry the marker: ""
```

Green evidence after implementation:

```text
cd tui
gofmt -l internal/markdown internal/filters internal/cardcreation internal/vaults
                                            # no output
go vet ./internal/markdown ./internal/filters ./internal/cardcreation ./internal/vaults
                                            # pass
go test ./internal/markdown ./internal/filters ./internal/cardcreation ./internal/vaults -count=1 -v | grep -c '^=== RUN'
80                                          # 80 runs, 0 failures
go test -race ./internal/markdown ./internal/filters ./internal/cardcreation ./internal/vaults ./internal/ui -count=1
                                            # all ok at the time of this run
go test ./internal/ui -count=1              # ok at the time of this run
```

Runs by package: markdown 37 (including marker subtests; 10 of them new or
extended), filters 12, cardcreation 13, vaults 18 (13 new creation tests).
`go test ./...` was **not** clean even at the first baseline: other tracks were
adding `automation`, `handoff`, `capture`, `filing`, `ingress`, `cli`, agent and
`workspace/migrate` code in this same working tree. Immediately after this
track's final run, the integration track edited `tui/internal/ui/model.go`
mid-flight (unused `filing`/`ingress` imports and undefined
`pendingFileTarget`/`systemOpener`), so `internal/ui` and `cmd/crow` do not build
in the shared tree until that track completes. Those failures are outside this
track; the four domain packages remain green on their own. Re-run the UI suite
after the integration track lands its wiring.

No PTY, native macOS/Linux installation, Obsidian plugin or Swift-side run was
performed for this track. Domain tests are not evidence of an interactive user
path.

## Implemented domain behavior

### `tui/internal/filters`

`Filter` mirrors the native `SavedFilter` fields and JSON names (`id`, `name`,
`text`, `projects`, `sources`, `tags`, `statuses`, `requireAllTags`, `locked`,
`available`, `parentView`) so the workspace track can persist it directly.

`Matches(Candidate)` applies the product rules:

| Group | Rule |
| --- | --- |
| Text | Case-insensitive substring of `Title + " " + Preview` only. The filename is used only when the title is empty. Project, source, tags and filename are **not** searched. |
| Project | OR over values; case-insensitive equality; empty projection equals `No project`. |
| Source | OR over values; case-insensitive equality; empty projection equals `markdown`. |
| Status | OR over statuses; empty means any. |
| Tags | OR by default; `RequireAllTags` switches to AND. Requested values trim `#` and whitespace and compare case-insensitively against the card's tags. |
| Locked | Tri-state: `nil` any, `true` locked only, `false` unlocked only. |
| Available | Tri-state: `nil` any, `true` available only, `false` missing only. |

Groups combine with AND. An empty filter matches every card.

Also provided:

- `New(id, name)` sets `ParentView: "All work"`.
- `Normalized()` trims values, drops empty/duplicate group values and defaults a
  blank parent view; always independent slices.
- `Validate()` rejects blank names and unknown statuses.
- `ParseGroups`, `ParseStatuses`, `StatusesValid` map the builder's
  comma-separated inputs.
- `Collection` supports duplicate names, stable IDs, `Add`, `ByID`, `Rename`,
  `Remove`, `ParentOf`; duplicate IDs return `ErrDuplicateID`.
- `NewID()` returns a UUID-shaped v4 identifier.
- Older filters without `parentView` decode with an empty value and
  `ParentOr("All work")` returns the default; an explicit default is emitted by
  `Normalized()`.

### `tui/internal/cardcreation`

- `ValidateTitle` trims, rejects blank/multiline titles, `/`, `\`, `:` and NUL,
  and rejects `.`/`..`; returns the trimmed title.
- `SafeFilename` derives only the filename from the first line: strips leading
  `#` runs, one list/quote marker (`- [ ] `, `- [x] `, `- [X] `, `- `, `* `,
  `+ `, `> `), replaces `/ \ : * ? " < > |` and NUL with `-`, trims surrounding
  whitespace and dots, truncates to 100 runes and falls back to `Untitled`.
  Authored text is never altered.
- `AvailableName` strips a trailing `.md`, then returns the base or the first
  free ` 2`, ` 3`, … name. Collisions never overwrite.
- `CreateNote(directory, base, content)` requires an existing destination
  directory (`ErrUnusableFolder`), preserves `content` byte-for-byte and retries
  exclusively so two callers cannot claim the same name.
- `CreateNoteAt` / `CreateEmptyNote` use `O_CREATE|O_EXCL`, report `created`
  and reuse an existing regular file without overwriting. They refuse a
  non-regular file at the target.
- `InsertTextCard` rejects blank text (`ErrEmptyText`), inserts at the top of the
  exact column identity via `markdown.InsertTask`, returns the new item line ID
  and `Hidden` when the active filter does not match the new card's title or own
  details.
- `InsertLinkedNoteCard` / `LinkedTaskText` produce `[[Note name]]` tasks.
- `ResolveBoardTarget` implements: zero columns → Add Column; a valid active
  column always wins (even empty or hidden); with no active column, no filter
  uses the first column; with a filter, the first column containing a matching
  card wins; if all are hidden, the caller must show the full board chooser.
- `InsertAtGroupTop` returns a copy with a new membership inserted before the
  first existing member of its workflow group (append when empty), giving the
  workspace the portable "top of the active column" rule without mutating input.
- `RequiresNameError` carries the proposed collision-free name before any file
  exists; `PartiallySavedError` keeps the saved note path visible for retry.

### `tui/internal/vaults`

- `EnclosingVault(file)` walks up to the nearest directory containing
  `.obsidian` (parity with the native board-open auto-connect).
- `OwningRoot(file, roots)` returns the longest canonical authorized root that
  strictly contains the file.
- `CreationRoot(source, roots, fallback)` prefers the enclosing vault, then the
  owning authorized root, then the capture folder. A configured but missing
  capture folder is returned (not silently created) so the composer can offer a
  usable replacement. No candidate returns `ErrNoCreationRoot`.
- `UsableDirectory` reports an existing directory for that recovery flow.
- `TargetPath(reference, root)`:
  - percent-decodes the target and trims whitespace;
  - rejects empty targets, absolute paths, `~`, backslashes, NUL, scheme-like
    targets (`Note: plan` is rejected like the native `URL(string:)` check),
    empty components and `.`/`..` traversal;
  - appends exactly one `.md` to the final component;
  - rejects lexical escapes and existing ancestors/targets whose resolved
    symlinks leave the canonical root.
- `CreateMissingTargetFor(sourcePath, reference, roots, fallback)` chooses the
  authorized creation root first and then creates the target, so callers cannot
  accidentally create relative to an unauthorized path.
- `CreateMissingTarget` creates missing parent directories and one empty
  `0600` Markdown file inside an `os.Root`, which enforces containment for every
  operation even if a symlink changes after the preflight. `O_EXCL` makes
  creation race-safe; an existing target is reused (`created == false`) without
  overwriting; `/etc`, escaping and symlinked-out targets return
  `ErrUnsafeTarget`. The containing note is never rewritten.

### `tui/internal/markdown`

- `TaskMatches(item, filter)` matches a task's title and its own indented
  Markdown case-insensitively; a blank filter matches.
- `FilterBoard(board, filter)` preserves every column, order and identity and
  keeps only matching cards (blank filter keeps all), matching the native
  `KanbanBoard.filtered`.
- `NewBoardTemplate` is the upstream zero-column front matter
  `---\n\nkanban-plugin: board\n\n---\n\n`.
- Parser fixes listed below.

## Audited Markdown/Obsidian parity defects

These are defects against the product contract and Obsidian/Markdown semantics.
Where the Swift parser has the same defect, this is called out so the Swift
authority can be updated or the divergence recorded; it was not edited here.

| # | Defect | Fix | Authority note |
| --- | --- | --- | --- |
| 1 | Terminal text filter searched tags, project and filename, while SPEC §6 says text matches title and preview (native `SavedFilter` does too). | `filters.Candidate` + `Matches` search title/preview only; wiring replaces `cardMatches`. | Matches native/Swift. |
| 2 | Quick-capture backing notes were written as `# <title>\n\n<body>`, changing authored text. | `cardcreation.CreateNote` writes the authored text exactly. | Swift writes `text` verbatim; fixes terminal parity. |
| 3 | Backing-note names were lowercased/slugified and collisions used `-2` (`meeting-notes-2.md`), while the product uses `Meeting notes 2.md`. | `SafeFilename` preserves case/spaces except invalid characters; `AvailableName` uses ` 2`. | Matches native `CardNaming`. |
| 4 | Board parsing treated lines inside closed YAML front matter (block scalars or `##` comments) as columns and cards. | `ParseBoard` skips a closed top-of-file front matter block while preserving line identities. | Swift parser has the same defect; SPEC says front matter is metadata. |
| 5 | An indented `  ## Subheading` inside a card started a new column and detached its following tasks. | Only column-0 `## ` starts a column; indented headings stay in details. | Swift trims before checking; SPEC says nested content belongs to its card. |
| 6 | Indented fenced code inside a card was dropped from `Details` (so task editing/search lost it), and any `~~~` toggled a backtick fence, swallowing following cards. | Fence state tracks the opening marker/length; indented fenced content stays in the card's details; top-level fences never attach. | Swift has the same defect; SPEC requires own indented Markdown. |
| 7 | Tasks written with a tab after the checkbox (`- [ ]\tTask`) were not cards. | Space or tab after `]` is accepted; edit/remove/move operate on the same six-character prefix. | Swift only accepts a space; Obsidian/Markdown accept a tab. Update Swift or record the divergence. |
| 8 | Missing wiki links were preserved but explicit activation only reported "missing"; no authorized creation existed. | `vaults.TargetPath`/`CreateMissingTarget` implement the ADR 009 rules. | Matches native `WikiTargetCreation`, with stronger symlink-race containment. |
| 9 | No enclosing `.obsidian` detection or creation-root selection in the terminal domain. | `EnclosingVault`, `OwningRoot`, `CreationRoot`, `UsableDirectory`. | Matches native `creationRoot`/`noteDirectory`. |
| 10 | Board creation had no hidden-by-filter outcome. | `InsertResult.Hidden` using `TaskMatches`. | Matches native `hiddenOnBoard`. |
| 11 | Zero-column and all-hidden destinations had no domain decision; the terminal returned "no columns". | `ResolveBoardTarget` returns Add Column / column / chooser decisions. | Matches the New Card contract. |
| 12 | Multi-field named saved filters did not exist in the terminal. | `filters` package. | Matches native `SavedFilter` semantics and JSON shape. |

Intentional differences from native, recorded for review:

- New notes use `0600` (terminal convention) instead of Swift's `0644`.
- `CreateNoteAt` refuses to reuse a symlink or any non-regular file, where Swift
  would return "already exists". This is stricter and safer.
- `TargetPath`/`CreateMissingTarget` reject any scheme-like prefix, so a manual
  path containing a colon before the first slash is rejected. Native's
  `URL(string:)` check has the same effect.
- Text comparison uses Unicode simple case folding (`strings.ToLower`), not the
  native `localizedCaseInsensitiveContains`; locale or diacritic-specific folding
  is not implemented.
- `os.Root` prevents symlink escapes for supported macOS/Linux builds. External
  non-cooperating writers can still race Crow's advisory locks, but cannot make
  this creation path write outside the root.

## Exact subsequent wiring map

The UI/workspace track should apply the following. Names in `code` are existing
symbols unless marked **new**. Do not treat this list as optional detail: each
step keeps the documented contracts (revision checks, locks, authored note text,
no passive writes, exact column identity).

### A. Workspace schema and persistence (`tui/internal/workspace`)

1. Add to `Workspace`:
   ```go
   Filters filters.Collection `json:"filters,omitempty"`
   ```
   (a named slice; it marshals as the same JSON array as a bare
   `[]filters.Filter`, so native-shape import stays mechanical).
   `LastView` continues to hold the active view: a built-in name or a saved
   filter ID.
2. In `validate()`, after membership validation:
   - reject a filter with an empty ID or duplicate ID;
   - call `filter.Validate()` and report a workspace error on failure;
   - allow duplicate names.
3. In `Load`, normalize each decoded filter (`Normalized()`) and, when
   `LastView` names a filter that no longer exists, fall back to `All work`
   (native behavior). Persist on the next `Save`.
4. Do not import or rewrite a native Swift workspace. `looksNative` already
   treats a `filters` key as native; terminal state keeps its own `schema`.
5. Keep filters independent from memberships, vault references and open boards.

### B. Model state and filtering (`tui/internal/ui/model.go`, `board.go`, `render.go`)

1. Keep **two** text scopes:
   - `m.filter` (or `m.board.filter`) is the transient live text search;
   - a saved filter's `Text` lives in `filters.Filter` and is part of criteria.
   Render both consistently, e.g. `filter “…” · saved “Name”`.
2. **new** helpers:
   - `func (m *Model) vaultPaths() []string` — `path` from `m.ws.Vaults`.
   - `func (m *Model) activeSavedFilter() *filters.Filter` — lookup
     `m.view` in `m.ws.Filters`.
3. Replace `cardMatches(card, query)` with:
   ```go
   candidate := filters.Candidate{
       Title: card.Projection.Title, Preview: card.Projection.Preview,
       Project: card.Projection.Project, Source: card.Projection.Source,
       Tags: card.Projection.Tags, Status: card.Status,
       Locked: card.Locked != nil, Available: !card.Missing,
       Filename: card.Filename,
   }
   if saved := m.activeSavedFilter(); saved != nil && !saved.Matches(candidate) {
       return false
   }
   if query := strings.TrimSpace(m.filter); query != "" {
       return strings.Contains(strings.ToLower(candidate.Title+" "+candidate.Preview), strings.ToLower(query))
   }
   return true
   ```
   `columnCards` calls this for every card. Workspace text search no longer
   matches project, tags or filename.
4. `validView`/`setView`: accept a saved filter ID in addition to built-in
   names. A saved filter groups by the existing workflow columns, so
   `visibleWorkflows()` returns all five workflow columns for a filter view
   (single-status built-ins stay single-column). Validate the ID through
   `m.ws.Filters.ByID`; unknown IDs fall back to `All work`.
5. Clearing:
   - Escape in `ModeFilter` clears only the transient text.
   - A "Clear filters" action (no-match state and palette) sets the view to the
     saved filter's `ParentOr(filters.DefaultParentView)` and clears transient
     text. `filters.Collection.ParentOf(id, filters.DefaultParentView)` gives
     the parent; clearing never deletes the saved definition.
6. `render.go`: keep empty columns visible; keep the active saved filter name
   and a "Clear filters" affordance in the no-match state. Preserve per-view
   selection where cheap; if the selected card no longer matches, move selection
   to the nearest remaining card without opening it.
7. `boardColumns`/board filtering: replace the ad-hoc loop with
   `markdown.FilterBoard(m.board.board, m.board.filter)` and preserve column
   indices; this gains the audited fenced-content and case behavior. Do not
   filter or reorder columns.

### C. Filter builder, saved views, palette and leader

1. **new** `beginSaveFilter()`:
   - seed `Text` from the active transient filter text;
   - parent = current view's parent when the current view is a saved filter,
     otherwise the current view (`All work` for none);
   - collect optional project/source/tag/status groups and the Has all /
     Has any toggle, lock and availability;
   - validate statuses with `filters.ParseStatuses`; name is required;
   - `f := filters.Filter{Name:..., Text:..., ...}; m.ws.Filters.Add(f)` then
     `saveWorkspace()`, then `setView(f.ID)`; duplicate names are allowed.
   - A cancelled flow writes nothing and leaves the live text intact.
2. Sidebar and palette add saved filters as rows with `Kind: "Filter"` (or
   `"View"` to match existing category wording), `ID: "filter:"+f.ID`,
   `Detail`: parent view or ID only when names collide. Dispatch
   `filter:<id>` through `setView(id)` using the same transition as a real
   sidebar row. Rename/remove use `Collection.Rename`/`Remove` plus
   `saveWorkspace()`; removing the active filter returns to its parent.
3. Palette **new/changed commands**:
   - `Save Current Filter as a View…` → `beginSaveFilter()`.
   - `Clear Filter Text` → clear transient text; disabled with reason
     `Filter is already empty` when it is blank (keep the active view).
   - `Focus Filter` → `ModeFilter`, select-all behavior: the first printable
     character replaces existing text; Backspace/Delete clears it.
   - `Add Column…` → standalone-board Add Column flow below.
   - `Create New Board…` → creation flow below.
   - `Jump to Column` → reveal the column and focus its first visible card, or
     its header when empty; keep the filter applied.
4. **new** `beginNewMarkdownCard()`; leader `New` group becomes:
   `n t` (`new-card`, text) and `n m` (`new-markdown`, Markdown note). Update
   `openLeader`: do **not** disable the New group for a zero-column board; only
   a board lock disables creation. Add `runAction("new-markdown")`.
5. `cycleView` must include saved filters after the built-ins; wrap in both
   directions. Persist `LastView` on every switch.

### D. Card creation flows (`tui/internal/ui/actions.go`, `board.go`, `model.go`, `leader.go`)

Shared helpers:

```go
func (m *Model) visibleWorkflowsForCreation() []markdown.Workflow // active column or first visible; filter applies
func (m *Model) boardColumnIndex(id int) int
func (m *Model) reportCreated(hidden bool)
```

`reportCreated`: when not hidden, select the new card/task and scroll minimally;
when hidden, keep the filter, restore the previous focus where available, and
set `Card created · Hidden by filter`. Success is reported only after the board
or workspace save succeeded.

1. **Workspace quick text** (`n t` / `Command-N`):
   - If `m.ws.NewNoteFolder == ""`, run the existing first-capture folder prompt
     and remember the choice in `NewNoteFolder` (already persisted). Cancelling
     keeps the draft and creates nothing.
   - On submit, nonblank text:
     `path, err := cardcreation.CreateNote(m.ws.NewNoteFolder, cardcreation.SafeFilename(text), text)`.
     Map `ErrUnusableFolder` to "The capture folder is missing or unusable.
     Choose another folder." and keep the draft.
   - Register the note with a new membership at the **top** of the target
     workflow: choose `workflow := m.visibleWorkflows()[clamp(m.selection.Col,...)]`
     (first workflow if none), then
     `m.ws.Files = cardcreation.InsertAtGroupTop(m.ws.Files, file, statusOf, workflow)`
     where `statusOf` returns `effectiveStatus(file, projection)`. Save once.
   - Failure after note creation: return
     `cardcreation.PartiallySavedError{Message: "The note was saved but the card could not be registered.", NotePath: path}`
     and keep `m.prompt.savedNote = path`. Retry must call
     `registerBackingNote(path)` only; never call `CreateNote` again, so no
     duplicate note or card is produced.
   - Delete the old `createBackingNote` heading injection and `slugify`/`uniquePath`
     usage for creation.
2. **Workspace Markdown card** (`n m`):
   - Prompt for a title; `title, err := cardcreation.ValidateTitle(raw)`; show
     `InvalidTitleError` inline.
   - `available := cardcreation.AvailableName(title, folder, nil)`;
     if `available != title` and the user has not accepted the proposal, return
     `cardcreation.RequiresNameError{Proposed: available}` and create nothing.
   - Create an **empty** note at
     `cardcreation.CreateNoteAt(filepath.Join(folder, available+".md"), "")`,
     register it at the top of the active workflow, and do **not** open the
     editor. Partial/failed registration follows step 1.
3. **Board quick text** (on `ScreenBoard`):
   - Resolve the destination **when the composer opens** and capture
     `columnID` plus `m.board.snapshot.Revision`:
     ```go
     target := cardcreation.ResolveBoardTarget(m.board.board, m.board.selection.Col, m.board.filter)
     ```
     `NeedsAddColumn` → run Add Column (step 6) and resume; `NeedsColumnChoice`
     → show all columns in board order (duplicate headings numbered) and resume
     with the chosen identity; cancelling either cancels creation without writes.
   - Before writing, re-check `m.boardLock()`.
   - `result, err := cardcreation.InsertTextCard(m.board.snapshot.Text, columnID, text, m.board.filter)`;
     then `m.commitBoard(result.Markdown)` (revision + lock guarded). On stale
     revision keep the draft and follow `commitBoard`'s existing reload
     instruction; do not retry automatically.
   - On success set `m.board.selection = {Col: indexOf(columnID), Row: 0}` and
     call `reportCreated(result.Hidden)`.
4. **Board Markdown card** (`n m`):
   - Validate the title and collision exactly as step 2.
   - `root, err := vaults.CreationRoot(m.board.path, m.vaultPaths(), m.ws.NewNoteFolder)`.
     On `ErrNoCreationRoot` or an unusable fallback, keep the draft and offer
     "Change capture folder…" (existing `set-folder` prompt).
   - Check the board lock **before** creating the note. Create the note at
     `filepath.Join(root, available+".md")` with `CreateNoteAt(..., "")`.
   - `cardcreation.InsertLinkedNoteCard(m.board.snapshot.Text, columnID, available, m.board.filter)`
     and `m.commitBoard`. On board failure after note creation, return
     `PartiallySavedError` with the note path and keep the same note/name so a
     retry inserts `[[available]]` without creating another note.
   - After success add the note to the authorized candidates so the link
     resolves immediately (append the canonical path to `m.authorized` and
     rebuild the index, or `m.refresh()` then `m.rebuildVaultIndex()`).
5. **Create New Board** (palette):
   - Prompt for the destination path (terminal substitute for the native Save
     dialog). If it does not exist:
     `cardcreation.CreateNoteAt(path, markdown.NewBoardTemplate)`; if that
     returns `created == false` (race), treat it as an existing destination and
     require the replacement confirmation below.
   - If it exists, confirm **Replace <file>?** Capture
     `snapshot, err := safeio.Read(path)`, check the lock, then
     `safeio.Save(path, markdown.NewBoardTemplate, snapshot.Revision)`.
     `safeio.ErrChanged` means the file changed after confirmation: keep the
     newer contents and ask again. Cancelling preserves the active board and the
     destination file.
   - Open the new board immediately (`m.openBoard(path, true)`); zero columns
     must open successfully with an **Add Column…** affordance.
6. **Add Column / zero-column continuation**:
   - Prompt for a name; `markdown.AddColumn` trims and rejects empty/multiline
     names (`markdown.ErrInvalidColumn`).
   - `updated, err := markdown.AddColumn(m.board.snapshot.Text, name)`; then
     `m.commitBoard(updated)` keeping the `%% kanban:settings` block untouched.
   - Select/scroll the appended column; duplicate names remain distinct.
   - If creation was pending, resume the same composer kind with the new
     column ID (last column in the reparsed board). Cancel cancels creation and
     writes nothing.
7. **Add Column palette command** uses the same flow and is enabled for any
   standalone board, including one with zero columns and an already populated
   board.

### E. Missing wiki-target activation (`tui/internal/ui/detail.go`)

1. Extend `linkView` with the original reference, e.g.
   `referenceRef vaults.Reference` (the display `reference` may be an alias) and
   populate it wherever `vaults.ParseReferences` builds views. Passive detail
   rendering still must not create anything.
2. In `handleLinksKey`, replace the `default:` missing branch:
   ```go
   sourcePath := m.detail.path // note or owning board path
   path, created, err := vaults.CreateMissingTargetFor(
       sourcePath, view.referenceRef, m.vaultPaths(), m.ws.NewNoteFolder)
   // ErrNoCreationRoot / unusable fallback -> offer "Change capture folder…"
   // ErrUnsafeTarget -> "That link points outside the authorized folder."
   // other errors -> show the error and keep the detail view
   if created {
       // register/refresh so a second activation resolves:
       m.rebuildVaultIndex() // and add enclosing vault to ws.Vaults if not present
   }
   // continue the requested operation: open `path` as a note or board
   ```
3. Never echo or overwrite the authored link; the source note is not rewritten.
4. Ambiguous links keep the existing "use a path-qualified wiki link" message
   and must never guess or overwrite.
5. Embedded references: passive rendering remains inert. An explicit Enter on a
   listed reference may create (explicit activation); if the integration chooses
   to mirror native card-level auto-open, skip embedded references there.
6. Folders are created only through `CreateMissingTarget`; do not call
   `os.MkdirAll` directly from the UI for link targets.
7. If the link belongs to a board task, create under the board's root, not a
   task-scoped path, and leave the board revision untouched.

### F. Connect the enclosing vault when opening a board

Native `openBoard` auto-connects an enclosing `.obsidian` vault, so a board
outside the configured vault list can resolve/create its links immediately.
Wiring on `openBoard` success:

```go
if vault, ok := vaults.EnclosingVault(path); ok {
    if not already authorized (canonical path) {
        m.ws.AddVault(newID(), vault) // save with the open-board record
    }
}
m.rebuildVaultIndex()
```

This is an authorization change; removing the vault later must still not delete
files or memberships. If the team prefers not to authorize automatically,
`CreationRoot` still finds the vault for creation, but link resolution and the
native parity test "Opening board connects its owning vault" remain unmet; record
the choice explicitly.

### G. Error and message mapping

| Domain error | Suggested message |
| --- | --- |
| `cardcreation.ErrEmptyText` | Enter some card text first. |
| `cardcreation.ErrEmptyTitle` | Enter a note title first. |
| `cardcreation.InvalidTitleError` | its reason (single-line; path separators; normal file name) |
| `cardcreation.RequiresNameError` | That name is already used. Use “<proposed>” or revise the title. (no file created) |
| `cardcreation.ErrRequiresCaptureFolder` / `ErrUnusableFolder` | Choose a usable capture folder before saving this card. |
| `cardcreation.PartiallySavedError` | its message plus the saved note path; keep the draft and retry with that path |
| `vaults.ErrNoCreationRoot` | No authorized folder is available for the new note. |
| `vaults.ErrUnsafeTarget` | That link points outside the authorized folder. |
| `markdown.ErrInvalidColumn` | Use a single-line, non-empty column name. |
| `safeio.ErrChanged` | Keep the existing "changed on disk" reload instruction; require a fresh decision. |
| `locks` match | Existing "Locked by <owner>" messages; no note is created for a locked board. |

## Acceptance criteria not implemented in this track

These remain open and must not be claimed as terminal parity until the wiring
and verification land:

- No filter-builder, sidebar/palette saved-filter view, rename/remove, parent
  view, persistence or no-match "Clear filters" UI.
- No `LastView`-as-filter-ID handling in the UI/workspace yet; not wired to
  `filters.Collection`.
- No leader `n m`, zero-column continuation, all-hidden column chooser,
  Create New Board Replace confirmation, Add Column command, or palette
  focus/clear filter commands.
- No missing-target creation call from link activation; no immediate index
  registration after creation; no enclosing-vault auto-connect on board open.
- No note-first/board-second composition or partial-save retry in the UI; only
  the domain errors and exclusive-create primitives exist.
- No workspace top-of-column insertion helper; the UI must implement the
  insertion described in D1/D2.
- No standalone-board saved views (the palette's `StandaloneView` contract),
  canonical board discovery/recents, or palette ranking of filters.
- No selection/scroll preservation across view switches and no filtered-out
  focus reconciliation beyond the domain's hidden flag.
- No Swift-side update for audited defects 4–7, so Swift and Go may disagree on
  front matter comments, indented headings, fenced details and tab-separated
  tasks until the authority is updated or the divergence is accepted.
- No PTY, native macOS/Linux, Obsidian plugin round-trip, VoiceOver/accessibility,
  reduced-motion or performance verification.
- `filters` matching is Unicode simple-fold, not locale/diacritic-aware; no
  candidate list or tag autocomplete.
- `Create Note` permissions are `0600` and reuse of a symlinked target is
  refused; confirm these are acceptable terminal conventions.
- No changelog/spec status update and no ADR change; the parent should record
  the filter/persistence decision in the workspace track's schema note and
  update `docs/TERMINAL-PARITY.md` rows for saved filters and New Kanban card.

## Files changed by this track

- `tui/internal/filters/filters.go`, `filters_test.go` (new)
- `tui/internal/cardcreation/cardcreation.go`, `cardcreation_test.go` (new)
- `tui/internal/vaults/creation.go`, `creation_test.go` (new)
- `tui/internal/markdown/parity.go`, `parity_test.go` (new)
- `tui/internal/markdown/kanban.go` (parser fixes)
- `docs/handoffs/2026-12-14-terminal-board-parity-evidence.md` (this file)

No other production file was modified.
