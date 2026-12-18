# Feature: Add a card to a Kanban board

Status: implemented for local workspace and opened Obsidian boards; cross-machine sync remains deferred. Native keyboard checks were completed at normal and smaller window sizes with disposable fixtures; see evidence below.

Date: 2026-12-03

Related: [Crow product spec](../../SPEC.md), [Leader Key](2026-12-01-leader-key.md), [Command Palette](2026-12-02-command-palette.md), [agent sessions and joins](2026-12-02-leader-key-agent-sessions.md), [board models](../adr/003-board-models.md), [safe Markdown writes](../adr/002-safe-markdown-writes.md), and [leader command registry](../adr/006-leader-command-registry.md).

## Problem and outcome

A user working on a board can capture a new card from the keyboard. Crow should make the kind of card, its destination column, and any file it will write clear before the user commits.

## Scope and constraints

### Confirmed shortcuts

| Input | Intent |
| --- | --- |
| Leader → `n` → `t` | New text card |
| Leader → `n` → `m` | Prompt for a title, create a Markdown note named from it, and reference the note from the new card |
| `⌘N` | Start a new card immediately with its text field focused and ready to type. |

Crow's current leader key is Space. The existing leader menu requires board keyboard focus and a highlighted card. Creation targets the active column, including an empty active column. The New group therefore needs board context even when there is no highlighted card. If no column is active, use the first visible column in board order. If the board has zero columns, open the existing **Add Column** flow and resume the requested card creation in the new column after it succeeds. Cancelling Add Column cancels card creation. If all existing columns are hidden and no column is active, let the user choose from the full board in board order. Keep the filter active. Cancelling the chooser cancels creation without writes.

Creation is in scope on both the aggregate workspace and opened Obsidian Kanban boards. A Markdown-file card starts from a title supplied by the user and creates an empty Markdown note named from that title. The workspace card references the new note as its source file. On an opened Obsidian board, the card is a task referencing a note created at the root of the vault that owns the board by default. For a standalone board outside an identifiable vault, use the configured workspace capture folder. This release uses local file access and local workspace state.

Saving card text containing `[[new file]]` persists the link without creating its missing target. The first explicit open or action targeting that link, including a join, creates the missing Markdown file before continuing the requested operation. Existing targets use the authorized wiki resolver. Passive rendering and previewing leave the target unresolved. Ambiguity must never silently select or overwrite a file. This rule applies to new and previously saved links. Actions targeting the containing card leave its links unresolved. For links on an Obsidian board, an unqualified missing target defaults to the owning vault root. For unqualified targets whose source has no owning vault, use the workspace capture folder. For a path-qualified missing link such as `[[Projects/New note]]`, resolve the path relative to the same creation root and create any missing parent folders on activation. Reject absolute paths and paths that escape the authorized root, including through symlinks. Preserve the authored link and create an empty Markdown file at its target.

For workspace quick capture, committing the text creates a backing Markdown file in a configured folder, named from the first line. On first workspace capture, ask the user to choose a folder if none is configured. Remember the chosen folder for subsequent captures. If the user cancels the folder picker, retain the draft and leave the card and backing file uncreated.

If the derived filename already exists, quick workspace capture automatically uses the first available numeric suffix beginning at 2, such as `Meeting notes 2.md`. Explicit Markdown-file creation offers the next available suffixed name and lets the user accept it or revise the title before creating the note. A collision never overwrites an existing file. Wiki link activation follows resolution rules instead of silently creating a suffixed target. On an Obsidian board, quick text creates a task directly in the board file.

Existing source writes require explicit commitment, authorized file access, current lock checks and coordinated revision checks. Use exact column identity within the captured board revision because heading names can repeat. Preserve line endings, unrelated Markdown and linked notes. Keep `⌘O` as the existing Add Markdown files action.

## Behavior and acceptance criteria

### Established contract

- Given an eligible board context, when the user enters Leader → `n` → `t` or Leader → `n` → `m`, Crow starts the corresponding creation flow.
- Given an eligible board context, when the user presses `⌘N`, Crow enters card text input immediately, with the insertion cursor in the field and no type chooser.
- Given the flow updates an existing board file, when its captured revision is stale or a lock blocks the write, Crow preserves the disk contents and the user's draft and explains why creation did not complete.
- Given a title entered in the Markdown-file flow, when creation succeeds, the new card references the newly created note. For an Obsidian board, that note is inside the owning vault.
- Given an active column, when the user commits a new card, Crow inserts it at the top of that column, including when it was empty.
- Given zero columns, when the user invokes New Card, Crow opens Add Column and resumes the requested card type in the new column after creation.
- Given a successful card creation through any shortcut, Crow stays on the board. The Markdown-file flow does not open the new note editor automatically.
- Given a missing path-qualified link with a valid path under the authorized creation root, explicit activation creates any missing directories and the empty target. Viewing the card alone creates neither.
- Given a visible new card, Crow selects it, returns keyboard focus to the board, and scrolls just enough to reveal it. If the filter hides it, Crow keeps the filter, restores the previous board focus where available, and reports **Card created · Hidden by filter**.
- Given a configured workspace capture folder, when the user commits a text card, Crow creates the backing Markdown file named from the first line and registers it as the card's source.
- Given a missing target, when the user saves or views the card, the wiki link is preserved and the target file is absent. When the user first opens or acts on the link, Crow creates the file and uses it for the requested action. A second activation resolves the existing file.
- Given a nonempty uncommitted draft, when the user presses Escape, Crow closes it immediately without creating a card or file.
- Given an existing filename, when the user commits quick workspace capture, Crow creates a distinct suffixed file and preserves the original. Explicit Markdown-file creation waits for a new title or acceptance of the proposed name.
- Given that the note file was created but the board insertion or workspace registration failed, report the saved file location and retain the draft. Retry uses the same file and must not create a second note or card. Preserve the saved note on dismissal or exit. Relaunch does not resume the unfinished creation. Crow reports success only after the card is saved.
- Given two columns with identical headings, when the user commits into one, only the intended column receives the card.

### Capture interaction

Return commits the quick text draft, and Shift-Return inserts a newline. Draft text remains editable with standard shortcuts. The proposed design shows the destination and provides a **Create Card** button. Escape dismisses an uncommitted draft immediately, even when it contains text. Before commit, dismissing the composer creates neither a card nor a Markdown file.

```mermaid
flowchart TD
    Board["Eligible board context"] -->|"Leader → n → t"| Text["Text creation"]
    Board -->|"Leader → n → m"| Markdown["Enter note title"]
    Board -->|"⌘N"| Text
    Text --> Column{"Destination column?"}
    Markdown --> Column
    Column -->|"Active or first visible"| Draft["Draft with visible destination"]
    Column -->|"All columns hidden"| Choose["Choose from the full board"]
    Choose --> Draft
    Column -->|"Board has zero columns"| Add["Add Column"]
    Add -->|"Column created"| Draft
    Draft -->|"Escape or Cancel"| Return["Return to board"]
    Draft -->|"Return or Create Card"| Check{"Target still valid and writable?"}
    Check -->|"Yes"| Write["Commit card"]
    Write -->|"Visible"| Visible["Show new card"]
    Write -->|"Filtered out"| Hidden["Keep filter and report card created"]
    Check -->|"No"| Recover["Explain failure and retain draft"]
    Recover --> Draft
```

```mermaid
flowchart LR
    Entry["New card"] --> Surface{"Which board is open?"}
    Surface -->|"Aggregate workspace"| Member["Workspace membership → Markdown file"]
    Surface -->|"Obsidian Kanban"| Task["Board Markdown → task in one column"]
    Task -.->|"For a linked card"| Note["Separate Markdown note"]
    Member --> Link["Saved wiki link"]
    Task --> Link
    Link -->|"First open or link-targeted action"| Resolve{"Target resolves?"}
    Resolve -->|"Existing note"| Act["Continue requested action"]
    Resolve -->|"Missing and safe to create"| Create["Create missing parent folders and empty target note"]
    Create --> Act
```

## Design and decisions

Use the existing terminal-appropriate Prism styling and the [leader menu](2026-12-01-leader-key.md) for interaction; the native Prism/Sentinel design handoff and reference screenshots were retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)). This draft wireframe shows the information the interaction needs. Inline versus sheet presentation remains open.

```text
New Text Card
Column   Work
[ Card text                               ]
                      [Cancel] [Create Card]
```

### Cross-machine storage

This release uses local capture-folder configuration, authorization, workspace membership and ordering. Cross-machine sync will have its own specification. Preserve the distinction between Markdown files and workspace state when designing references so future sync can account for different local paths.

### Input and recovery details

Reject empty or whitespace-only text and titles inline, preserving the draft. An explicit note title supplies a filename, so reject path separators and invalid filenames inline. Preserve the authored quick-capture text in the note and derive a safe filename from its first line. This is separate from path-qualified wiki links, which accept authorized relative folder paths.

If a remembered folder is missing or unwritable, keep the draft and offer to choose a usable folder or retry. The recovery flow must never silently change the destination. A partially saved note remains on disk if the user quits. Retry is available while the composer is open.

The keyboard paths define the required entry points. The wireframe is a design reference. The implementation can use the existing native board and composer patterns, provided the text cursor is immediately ready, the destination is apparent, and the specified focus behavior passes native verification.

## Test plan

- Write failing behavior tests for the agreed entry points and exact persistence outcomes before implementation. Verify each successful action creates one card at the intended position and survives reload.
- Test board writes against temporary Markdown fixtures with duplicate headings, neighboring tasks and indented content, board settings, LF and CRLF. Compare untouched bytes and verify separately referenced notes.
- Exercise stale revisions, newly acquired locks, permission loss, cancellation and repeated submission. If the chosen design writes two files or updates membership after file creation, test partial failure and retry for duplicates and data loss.
- Use a temporary vault and an isolated `CROW_WORKSPACE_PATH` for native tests. Check shortcuts, text focus, empty states, placement, filtered visibility, keyboard cancellation, VoiceOver announcements and layout at normal and smaller window sizes.

## Evidence and remaining work

### Test-first evidence (2026-12-03)

- Red: the new `CardCreationNamingTests`, `KanbanInsertTaskTests`, `WikiTargetCreationTests`, `NewCardStoreTests` and `NewCardLeaderTests` were run against stub APIs before implementation. The observed failures were the stub naming results (`Meeting notes` instead of `Meeting notes 3`, unsanitized `# Meeting notes`), unchanged board Markdown after `insertTask`, `notImplemented` from `WikiTargetCreation`, `notImplemented` from the store creation methods, and the New leader group not yet registered. No red claim covers a path that was not executed.
- Green: `swift test` executed 176 tests with 0 failures. The New Card suite covers filename validation and suffixing, exact-column insertion with duplicate headings, CRLF and final-line preservation, workspace backing-note creation and content preservation, workspace membership at the top of the target column, vault-root Markdown notes, collision proposal and acceptance, missing-link preservation and on-demand nested creation, path escape rejection, lock preservation, stale-revision partial failure, retry reuse without duplicate cards or notes, filtered visibility reporting, immediate vault-note resolution, owning-vault connection on board open, and the New leader group/rows.
- Native checks used `CROW_WORKSPACE_PATH` pointing at a disposable workspace and a disposable `Vault` with `Board.md` and `.obsidian`; no saved user notes were read or written.
  - Normal window (1728×1084): `Space n t` opened a focused text composer with destination **Backlog**; Return inserted the card at the top, selected it, and returned focus to the board. `Space n m` opened the title composer, created `Native Note.md` at the vault root and inserted `[[Native Note]]` at the top; the link resolved after the owning vault was connected. `⌘N` inserted a card without a type chooser. A second `⌘N` followed by Escape created neither a card nor a file.
  - Smaller window (900×560): the composer remained usable and `⌘N` created another card. Add Column created a new empty column, and `⌘N` then inserted the card at the top of that empty column.
  - A disposable missing link was saved without a target and created on explicit activation only in behavior tests; native keyboard automation did not complete that path.
- Not completed natively: the zero-column Add Column resume flow (the code path is implemented and shares the tested Add Column/insertion operations, but opening the zero-column fixture through the native card path was not finished), the first workspace capture-folder picker, filter-hidden creation feedback, a lock/stale-revision dialog, and VoiceOver. These remain verification gaps rather than claimed passes.

### Remaining work

The implementation registers `Space n t` / `Space n m` and `⌘N`, uses the workspace capture folder for workspace text and Markdown cards, creates board tasks directly for Obsidian quick text, and creates missing link targets locally on explicit activation. Cross-machine sync is deferred to a later specification. The spec interprets the recovery choice as retry within the current composer while preserving the saved note on disk; relaunch intentionally does not resume an unfinished creation.
