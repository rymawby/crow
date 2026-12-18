# Feature: Command Palette

Status: implemented 2026-12-02; behavior tests and native palette flows verified, with remaining gaps listed in Evidence

Date: 2026-12-02

Related: [Crow product spec](../../SPEC.md), especially §§6, 8–10 and 14–15. See the [current architecture](../ARCHITECTURE.md), [Leader Key](2026-12-01-leader-key.md), [board models](../adr/003-board-models.md), and [safe Markdown writes](../adr/002-safe-markdown-writes.md).

## Problem and outcome

A keyboard-first Crow user should be able to find and launch a command from a single prompt. Use it to create a board, go directly to a sidebar view, or put the caret into the board's text filter.

## Scope and constraints

- **Requested:** Open the palette with `⌘⇧P`. Include Create New Board, navigation to views in the left sidebar, and Focus Filter.
- **Current behavior:** `⌘⇧K` opens a sheet with built-in view shortcuts, a few actions, and aggregate card results. The query filters card titles and previews. Command rows are static. The sidebar has built-in views and UUID-backed saved views, which can share a name.
- **Shortcut contract:** `⌘⇧P` replaces the old `⌘⇧K` command sheet. `⌘K` and the other Move Card Up bindings stay in place.
- **Two board models:** The aggregate board projects individually selected Markdown files. An explicitly opened Obsidian Kanban board projects tasks from a separate Markdown document. Create New Board creates a standalone Obsidian Kanban Markdown file. It starts with zero columns and opens directly in board mode after saving.
- **Existing protections:** Route commands through the same availability checks and actions as their regular UI entry points. Navigation that leaves a dirty draft must honor the existing close guard. Any mutation retains its applicable storage, authorization, lock and revision rules. Removing workspace membership leaves the source file intact.

## Behavior and acceptance criteria

- Pressing `⌘⇧P` in the active Crow window opens the palette with focus in an empty query field. The opening list shows available commands and a short **Recent Boards** section. Highlight the first result on open while keeping keyboard focus in the query field. Show up to five Recent Boards entries on open, most recently opened first.
- Pressing `⌘⇧P` again or pressing Escape cancels the open palette and restores origin focus. Up and Down cycle through enabled results, wrap at the ends and keep the highlighted row visible. With no enabled results, neither arrow selects a row.
- One query searches commands, authorized standalone boards, sidebar views and columns on the active board together. Matching destinations can be opened directly from the results. Preserve distinct results across types and for duplicate names within a type. Show matches in one list ranked by relevance across result types, with a visible type label such as Command, Board, View or Column. Allow fuzzy matches based on letters appearing in order. For example, `cnbrd` matches **Create New Board**. Rank stronger text matches above fuzzy matches. Use the matching order below.
- An unavailable command that matches a nonempty query appears disabled with a specific reason, for example **Filter is already empty**. The empty-query command list shows available commands. If the top match is disabled, highlight the first enabled match. Return runs the visibly highlighted enabled result. If every row is disabled, Return performs no action.
- Add secondary identifying detail only where results of the same type share a display name. Use the duplicate-label rules below.
- `⌘⇧P` also opens the palette from the Markdown editor. Opening and cancelling preserves the draft and restores the editor caret. A command that would leave a dirty draft uses the existing save guard before navigating. Use the shortcut priority below.
- Selecting a sidebar view runs the same transition as choosing that actual sidebar row. Resolve saved views by stable identity and distinguish duplicate labels.
- **Open Existing Board** searches connected vaults, individually added Markdown files, and Recent Boards within Crow's authorized paths. A board qualifies for discovery only if it has the Obsidian Kanban marker. A marker-bearing board with zero columns qualifies. Newly created boards must include the marker. Create zero-column files with a top-of-file YAML frontmatter block containing `kanban-plugin: board`, matching the [upstream new-board template](https://github.com/obsidian-community/obsidian-kanban/blob/main/src/parsers/common.ts). Verify empty and populated boards in Crow and Obsidian before marking compatibility verified.
- **Go Back to Previous Board** retraces navigation across both standalone boards and sidebar views. Given Board A → Work view → Board B, Back returns to Work, and the next Back returns to Board A. Going Back must not add a new history entry. Skip deleted views and unavailable boards until the next reachable destination. If none remains, stay on the current destination and report that there is nowhere to go back to. Use the history lifetime below.
- **Focus Filter** puts keyboard focus in the active board’s text filter and selects all existing text for replacement. Keep the existing aggregate filter and add a task text filter to standalone boards, which currently have no text filter. Standalone filtering matches the task’s title line and its own indented Markdown. Linked documents are outside this filter’s search scope. Keep all columns visible and in their original order, including columns with no matching tasks. Remember each standalone board’s filter independently until Crow quits, including when revisiting through Back or Recent Boards. Filtering changes visibility only.
- Selecting Create New Board opens a native Save dialog every time. The user chooses the filename and folder. Cancelling the dialog leaves the filesystem and active board unchanged.

  Terminal amendment: [vault destination selection](2026-12-16-board-vault-destination.md) replaces the terminal's free-form path prompt; the native Save dialog is unchanged.
- A successful save creates a standalone Obsidian Kanban Markdown file with zero columns and opens it immediately in board mode. Creating the board leaves aggregate workspace membership unchanged. A valid board with zero columns must open successfully. The empty state shows an **Add Column…** action.
- An existing destination triggers the native **Replace** confirmation. Cancelling preserves the existing file. Replacement requires explicit confirmation for that exact destination and must respect authorization, lock and revision checks. If the target changes after confirmation, keep the newer contents and require a fresh decision. On failure, surface the error and keep the current board available.
- **Recent Boards** appears in both the palette and the sidebar. Every standalone board successfully opened in Crow enters the same recent list, including boards reached through wiki links and boards created outside connected vaults. Recent entries are separate from aggregate workspace membership. Keep up to 20 distinct boards across app launches. Reopening a board moves it to the top. Keep missing or moved files visible as unavailable and offer **Locate…** and **Remove from Recents**. Removing the entry changes only the recent list. Locating a board requires the user to select the target file; validate its Kanban marker before making the recovered entry available.
- **Add Column…** lets the user name and add a column to any standalone Obsidian board, including a board that already has columns. Offer the action on the board and as a searchable palette command for that board. Both entry points use the same flow and checks. A successful action adds one level-two heading to the owning Markdown file through the coordinated, revision-checked write path. Append the new column after the last existing column and scroll to reveal it. Duplicate column names are allowed. Cancelling or failing to write preserves the file. Use the control placement below.
- **Save Current Filter as a View…** uses the existing saved-view flow in the aggregate workspace. On standalone boards, save a named, reusable text filter associated with that board. Persist the view in Crow’s local workspace data with a stable view ID, the board reference, its display name, and the filter text. Show standalone views in the sidebar and palette from any destination. Selecting one opens its board and applies the saved text. Support rename and removal through the same actions as aggregate saved views. Saving, renaming or removing the view does not write to the board file.
- **Jump to Column** reveals the target column and selects its first visible card without opening it. If there are no visible cards, focus the column header. The current filter stays applied.
- Each accepted command needs a defined target, eligibility, success and failure behavior. Search and selection previews must leave the workspace, board files and editor drafts untouched.

## Design and decisions

The approved native Prism design handoff was retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)); preserve the existing terminal Prism palette and surfaces for visual changes. Use a paneled terminal list with a focused search field, a scrolling list and visible selection. Rows show the action or destination name and a second line only when context is needed, such as two saved views with the same label.

```mermaid
flowchart TD
    W["Eligible Crow window"] -->|"⌘⇧P"| P["Palette with query focus"]
    P --> I["Available commands and short Recent Boards list"]
    I -->|"Type a query"| R["Search commands, boards, views and active-board columns together"]
    R --> B["Create new board"]
    R --> V["Select sidebar view"]
    R --> F["Focus filter"]
    B --> C["Native Save dialog"]
    C -->|"Existing filename"| Q["Native Replace confirmation"]
    Q -->|"Confirm and write succeeds"| E["Open new empty board"]
    Q -->|"Cancel"| O["Return to original view"]
    Q -->|"Write fails"| X["Show save error"]
    C -->|"New file saved"| E
    E --> A["Add Column…"]
    E --> L["Recent Boards in sidebar and palette"]
    C -->|"Cancel"| O["Return to original view"]
    C -->|"Save fails"| X["Show save error"]
    V --> S["Existing view transition"]
    F --> T["Caret in board filter"]
```

```mermaid
stateDiagram-v2
    state "Palette open" as Open
    state "Origin focus" as Origin
    state "Destination focus" as Destination
    state "Existing draft guard" as Guard
    Origin --> Open: Open palette
    Open --> Origin: Escape or press ⌘⇧P again
    Open --> Guard: Run action that would leave dirty draft
    Guard --> Origin: Keep Editing or save fails
    Guard --> Destination: Discard or successful save
    Open --> Destination: Run action with no draft conflict
```

Cancelling from a Markdown editor restores its caret and draft. A cancelled action or failed save restores usable focus in the originating view and surfaces any error.

### Interview decisions

The interview reviewed these proposals one at a time. Each received an independent yes/no vote. The catalog below defines the approved scope.

| # | Idea | Intended result | Vote |
| --- | --- | --- | --- |
| 1 | Open an existing board | Find an accessible Obsidian Kanban board by name and open it in board mode, including boards never previously opened in Crow. | Yes |
| 2 | Find and open a card | Search for a card by name and open it directly from the palette. | No |
| 3 | Add Markdown files… | Start the existing import flow from the keyboard. | Yes |
| 4 | Save current filter as a view… | Open the existing saved-filter form. | Yes |
| 5 | Clear board filter text | Clear the text field in one action. Keep the active view and its saved definition. | Yes |
| 6 | Jump to a column | Scroll the active board to a named column and focus it or a card within it. | Yes |
| 7 | Move selected card to… | Use the existing safe move flow for the selected card. | No |
| 8 | Edit selected card… | Open the existing Markdown edit path for an eligible selection. | No. See [Leader Key card actions](2026-12-02-leader-key-edit-selected-card.md). |
| 9 | Reveal selected card's source in Finder | Show the source Markdown file. An Obsidian task's source is its owning board. | No. See [Leader Key card actions](2026-12-02-leader-key-edit-selected-card.md). |
| 10 | Go back to previous board | Use board navigation history to return to the board you came from. | Yes |

### Confirmed palette catalog

| Entry | Intended operation |
| --- | --- |
| Create New Board… | Save and open an empty standalone Obsidian Kanban file. |
| Sidebar views | Switch to a built-in or saved view using its stable identity. |
| Focus Filter | Move keyboard focus to the board filter. |
| Open Existing Board | Find and open an authorized standalone Obsidian Kanban board, including one Crow has never opened. |
| Recent Boards | Reopen a previously opened standalone board from the shared recent list. |
| Add Markdown Files… | Use the existing aggregate import flow. |
| Save Current Filter as a View… | Open the saved-view flow with the current text. Support both aggregate views and named, reusable standalone board filters. |
| Clear Filter Text | Clear the active board’s transient text filter while preserving the current destination and any saved view definition. |
| Jump to Column | Find and reveal a column on the active board. |
| Add Column… | Open the active standalone board’s column creation flow. |
| Go Back to Previous Board | Follow board navigation history in reverse order. |

Direct card search and card movement are outside the palette catalog. Edit and Reveal in Finder belong in the [Leader Key side spec](2026-12-02-leader-key-edit-selected-card.md).

### Interaction and persistence rules

At an empty query, list eligible command rows in this order: Create New Board…, Add Markdown Files…, Focus Filter, Clear Filter Text, Save Current Filter as a View…, Add Column…, Go Back to Previous Board. Append the Recent Boards section. Board, view and column destinations are direct results when searching. Grouping labels and unavailable rows never activate. A pointer click on an enabled row invokes the same action as Return. Keep the query field focused during arrow navigation and scroll the result list independently. When the user edits the query, highlight its first enabled result. Preserve normal text entry and composition.

For standalone filtering, use a case-insensitive substring over the task title and its own indented Markdown. Clearing the filter restores the full task projection in source order. Preserve visible card selection when possible. If filtering hides the selection, clear it so a card action cannot target a hidden task. All operations still target identities in the unfiltered source revision.

Trim a new column name and reject an empty or multiline name before writing. Create one level-two heading and preserve all existing bytes and line-ending conventions around the insertion. Keep any trailing Obsidian Kanban settings block after the columns. Show errors in the initiating flow and allow the user to retry or cancel.

**Prism layout reference**

```text
┌──────────────────────────────────────┐
│ Search commands, boards and views    │
├──────────────────────────────────────┤
│ ▸ Work                         View │
│   Work                        Column │
│   Work                         Board │
│   Studio / Operations               │
│   Work                         Board │
│   Studio / Planning                 │
└──────────────────────────────────────┘
```

When names collide within a result type, show secondary detail on every colliding row. At small sizes keep the query visible and let the results scroll.

- **Search.** Trim the query and compare case- and diacritic-insensitively. Rank exact names first, then name prefixes, then matches where all whitespace-separated query words appear as contiguous substrings, then in-order fuzzy matches ignoring whitespace. Break ties by display name, result type, then stable source order. Use the existing board title or filename fallback. Show **No results** for a completed empty result set with a nonempty query. Open the palette before board discovery finishes, keep command search responsive, show indexing progress, and preserve a manually chosen highlight by stable identity while results arrive. If the highlighted target becomes invalid before activation, report the change and require a fresh selection.
- **Duplicate labels.** Use vault-relative folder or parent path for boards, original column position for columns, and board name or sidebar order as needed to distinguish saved views. Collate the same board from multiple authorized sources into one result.
- **Keyboard and layout.** Use the centered Prism panel and add a native menu item labelled **Command Palette…** with its shortcut. Recognize `⌘⇧P` by the physical P key as well as by the produced character so remapped and non-Latin keyboard layouts still trigger it, matching `BoardKeyRouter`'s physical-key routing. Accept Shift+Control+P as a compatibility alias when a system remapper swaps Command and Control, so both physical Control keys and both Command keys open the palette; Option still disqualifies the chord. Allow the shortcut in the board filter. Existing native dialogs and alerts retain priority. Opening the palette dismisses Leader Key first. If the original control disappears while the palette is open, restore focus to the active board. Put **Add Column…** in the standalone board toolbar when populated and in its empty state when it has no columns.
- **History and recovery.** Keep Back history per window for the current session. Restore the destination’s view identity and its remembered state when available. Surface Locate… and Remove from Recents in the sidebar entry’s context menu. Show the unavailable reason on matching palette results. If a saved view’s board is unavailable, keep the view, explain why it cannot open, and let the user restore the board reference through Locate…. Keep saved board references independent of the Recent Boards retention limit.
- **Standalone saved views.** Apply the saved text on each activation. Edits to the live filter stay transient. Disable saving a new standalone view when the filter text is blank. Allow duplicate names using stable IDs, as in aggregate views. Existing workspace data opens with an empty standalone saved-view collection.
- **New board format detection.** Treat the top-level `kanban-plugin` values `board` and legacy `basic` as markers. Match the approved sources only and retain Crow’s existing file access and vault traversal rules.

## Test plan

- Check board discovery across all three authorized sources, including a marked zero-column board and an unmarked note with headings and tasks. Exercise Back through standalone boards and saved or built-in views, including stale entries and an exhausted history. Check recents recovery and Jump to Column with and without matching cards.
- Verify matches from indented Markdown alone, stable column order with zero matches, independent filters for two standalone boards, and clearing on relaunch.
- Verify that Focus Filter selects existing text in both board modes and that recents survive relaunch, deduplicate on open and respect the 20-entry storage and five-row opening limits.
- Cover the opening list, initial highlight, toggle dismissal, arrow wrapping, unified ranking with type labels, fuzzy abbreviations, duplicate-name detail, disabled reasons and first-enabled selection, and caret restoration from a dirty editor.
- Verify standalone saved views from the sidebar and palette, including relaunch, rename, removal, missing-board recovery, and unchanged source bytes.
- Write behavior tests first for the agreed query and result rules, stable identity and duplicate names, context eligibility, and stale-target rejection.
- Use isolated temporary Markdown files and vaults with `CROW_WORKSPACE_PATH`. Compare workspace state and source bytes around cancelled or failed commands.
- Verify that creating a zero-column board opens it immediately, cancellation and failed saves preserve the active board, and `⌘⇧K` no longer opens the palette.
- Exercise confirmed replacement, cancellation, and a destination modified after confirmation. Verify reopening from Recent Boards outside connected vaults and adding a first or subsequent column with safe writes. Verify that appending a duplicate column keeps both columns independently selectable.
- Exercise native keyboard and pointer paths, focus return and modal priority with the aggregate board, an Obsidian board, the filter field, and clean and dirty editors. Include the existing Move Card Up shortcut and Leader Key coexistence.
- Check the palette at normal and minimum window sizes with keyboard navigation and VoiceOver, including long labels, empty results, Reduce Motion and Reduce Transparency. Use representative fixture counts for the approved search domains.

## Evidence and remaining work

Implemented on 2026-12-02. Behavior coverage lives in `Tests/CrowCoreTests/CommandPaletteTests.swift` and `CrowStoreTests.swift`: ranking and fuzzy abbreviations, duplicate-name detail, first-enabled/arrow selection, empty-query order and disabled reasons, marker detection, the upstream new-board template, Add Column byte preservation and duplicate headings, standalone filtering, navigation history, recents retention/deduplication, standalone view persistence, external board opening, discovery across vault/member/recent sources, safe creation after external changes, and Add Column revision/lock failures. `swift test` passes 125 tests.

Native checks used disposable boards and an isolated `CROW_WORKSPACE_PATH`:
- `⌘⇧P` opened the centered palette with query focus and the first enabled row highlighted; `⌘⇧P`/Escape dismissal worked through the same path.
- Typing `cnbrd` matched **Create New Board** as the only result. Typing `clear` showed **Clear Filter Text** disabled with **Filter is already empty**; Down/Return on that row did nothing.
- Create New Board wrote the upstream zero-column template, opened board mode immediately, showed the empty state **Add Column…**, and added the board to Recent Boards.
- Add Column appended one `## Backlog` heading without touching frontmatter. Recent Boards reopened the board after relaunch.
- Focus Filter, `needle` detail-only filtering, preserved Backlog/Done column order, Clear Filter Text, per-board independent filters, Jump to Column to a filtered-empty header and to a first visible card, Save Current Filter as a View, and Back history across board → view → board → All work were exercised. Source files were unchanged by filtering and saved views.
- The palette was checked at 900×508 and at the minimum 700-wide window (480-point content height); labels, the Recent Boards section, disabled rows and the scrolling list remained readable, and the compact panel stayed inside the window. Palette rows expose type labels and disabled reasons, and the panel uses Prism tokens, Reduce Transparency and Reduce Motion paths.

XCUITest now runs after changing the development app and UI-test targets to ad-hoc signing (`CODE_SIGNING_ALLOWED=YES`, `CODE_SIGN_IDENTITY=-`); the unsigned runner hung before connecting on macOS 27. `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` executed 29 UI tests: 18 passed and one pre-existing drag-and-drop test failed identically on the unmodified baseline commit. Passing native coverage includes palette opening/navigation, `⌘K` remaining Move Card Up (not the palette), `⌘⇧K` no longer opening the palette, Move Card Up, physical-key `⌘L` routing with the Move selected right menu command, Add Column, editor caret/draft restoration on palette cancel, the dirty-draft guard on palette navigation, Recent Boards removal without deleting its file, Recent Board Locate… recovery, standalone-view rename/removal without changing board bytes, and the existing save/conflict/window-close flows.

The 9 December 2026 reliability fix adds `PaletteShortcutTests` for physical P-key, character fallback and Command/Control-swap routing plus a store-level hostile-front-matter discovery test. The marker reader now inspects the composed YAML node instead of constructing a dictionary, so arbitrary vault notes cannot trap board discovery; see [the handoff](../handoffs/2026-12-09-yaml-discovery-crash-and-palette-hotkey.md).

Remaining or blocked: a native pass with a switched non-Latin or remapped keyboard layout is still outstanding. Native Replace confirmation and save-panel cancellation still need a quiet manual pass; the store tests cover existing-destination refusal and a destination changed after confirmation. VoiceOver reading order, Increase Contrast, and large representative discovery counts remain unverified. The drag-and-drop UI test fails on the unmodified baseline and is unrelated to this feature. No Obsidian Kanban plugin installation was found in the accessible vault configuration, so the Obsidian round trip is unverified. Leader Key is not implemented in this branch; opening the palette posts `CrowDismissLeaderKey` so a later Leader session can dismiss its popup.
