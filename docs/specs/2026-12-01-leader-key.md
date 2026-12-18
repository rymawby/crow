# Feature · Leader key

Status: implemented and verified for leader navigation, opening a workspace card or linked Kanban board, the Open boards sidebar list, both card models, Obsidian app routing (URL and menu verified; launch into a registered vault remains owner-tested), and T3 Code Text/Full-rendered-text draft preparation; the later [manual T3 handoff spec](2026-12-14-manual-t3-handoff.md) extends `Space a t` with an explicit **Start and track** mode and replaces this spec's draft-only wording for that action. File attachment and Crow card links remain unavailable; native UI automation is blocked by a runner connection failure.

Date: 2026-12-01

Related: [Crow product spec](../../SPEC.md) §§6, 10, 14–15, [architecture](../ARCHITECTURE.md), [safe writes](../adr/002-safe-markdown-writes.md), [board models](../adr/003-board-models.md), [native UI and locks](../adr/005-native-ui-and-locks.md).

## Problem and outcome

When a card is highlighted, the user can press Space to discover and run card commands without memorizing every shortcut. A compact popup opens at the bottom right. Each subsequent key either enters a submenu, runs its associated action, or closes the popup when it has no match. Adding and editing commands should be straightforward through an extensible command system.

## Scope and constraints

- The trigger, placement, and single-key branch, action, and unmatched-key outcomes come from the feature request. Activation requires board keyboard focus and a highlighted card. Move and Apps are the initial commands. The initial extension audience is the owner of Crow. Source edits are acceptable for the first release. Move and Apps work in both board modes. Individual payload choices depend on the selected card.
- Crow has two card models. An aggregate card identifies a selected Markdown file through a workspace membership. An Obsidian board card identifies a top-level task in a particular revision of its owning board file. Two columns with the same heading remain distinct. Moving a workspace card changes workspace state; moving an Obsidian task writes its owning board file.
- Crow already routes keys through AppKit and uses different selection state for the aggregate workspace and opened boards. Existing navigation, command search, native menus, dialogs, text editing and draft handling constrain how leader mode can claim input.
- The popup and command declarations must preserve the authority and safety rules of the actions they expose. Use existing operation entry points for lock checks, coordinated revision-checked writes, confirmation, and failure feedback. A card removal cannot delete a linked note.

## First-release command map

| Sequence | Intended result | Contract |
| --- | --- | --- |
| `Space m` | Show column destinations for the highlighted card | Display each column number. Support its first letter as a shortcut. A shared initial opens a shortlist. Use More columns for numeric overflow |
| `Space m <destination>` | Move through the corresponding Crow board operation | Commit immediately in either board mode through the existing operation, with its lock and revision checks. Insert at the top of the destination and keep the current view |
| `Space k` | Open the highlighted card's Kanban target | For a workspace card: its own board when it has level-two columns, otherwise a linked board in the note. For a board task: a linked board in the task, excluding the current board. Show a shortlist when several targets exist; omit the row when none. Opening is read-only and does not rewrite the source |
| `Space a` | Show apps that can receive content from the highlighted card | Start with source-registered destinations, including T3 Code and Obsidian |
| `Space a o` | Open the highlighted card in Obsidian | Appears only when the card's file is inside an Obsidian vault and Obsidian is installed. Open the owning vault with the note's relative path; for a board task, open the owning board |
| `Space a e` | Open the highlighted card in the default editor | Retained from the existing app action; re-keyed from `o` so `o` is unambiguously Obsidian |
| `Space a t` | Start a T3 Code handoff for the highlighted card | Let the user choose **Start and track** or **Prepare draft**, then a payload and T3 project. Start submits the chosen payload through the supported CLI and tracks the run; draft prepares a new unsent draft for review. File is omitted until T3 exposes an attachment ingress. The [manual T3 handoff spec](2026-12-14-manual-t3-handoff.md) supersedes the draft-only wording for this row |

### Move

Number columns from 1 in the full board order. Include empty and filtered-out destinations. Omit the current column without renumbering. Identify destinations by the board model’s identity, and distinguish duplicate headings by their displayed numbers.

- The first page covers columns 1–9 using their original digits. Press `0` for **More columns** when another page exists. Each later page covers the next nine column numbers and uses page-local shortcuts `1`–`9`, labeled separately from the original numbers. For example, `Space m 0 3` selects column 12 if it is available.
- Match the first letter case-insensitively across all eligible destinations, including later pages. A unique initial selects directly. A shared initial opens a shortlist in board order with original column numbers. For example, `Space m b` can show **2 Backlog** and **5 Blocked**, and `5` selects Blocked. Use the same numbered page ranges for shortlists, skipping empty pages. A number selects only a row shown on the current page.
- Capture a stable map for the sequence. If refreshing the board invalidates the origin or chosen destination, cancel and tell the user to reopen the menu. Never reassign keys mid-sequence.
- The final key or row selection commits once through the existing safe move path and places the card at the top. It stays in the current view. If the destination is filtered out, announce the successful move and reconcile focus to a remaining visible card or the board. When visible, follow the moved card using Crow’s normal focus and minimal scrolling behavior. Report a failed move through the existing error path.

### Open as board

`Space k` opens the highlighted card's Kanban target. For a workspace card, the card's own file is the target when it has level-two columns; otherwise resolved wiki links in the note that point to board files are targets. For a board task, resolved wiki links in the task's text and indented content are targets, excluding the current board. Opening is read-only and never rewrites the source. When several targets exist, show a numbered shortlist in board order; selecting one opens it. Omit the row when there is no target. Revalidate the selected card or task revision before opening.

### Open boards

Every board opened from a card, `Space k`, a wiki link, a board-history step, or the default board is added to **Saved views → Open boards**. The list stays visible while switching views or returning to All work. Selecting a row switches to that board. The `×` control closes that board; closing the current board switches to the last remaining open board, or returns to the workspace when none remain. Closing an entry never deletes the board file.

Open boards and the active board are persisted in the workspace JSON by stable file path. On relaunch, the last active board is restored and all open boards are listed; if the user left on a workspace view, the workspace is restored. The first launch after this change seeds the list from the existing default board; after that, closing a board prevents it from reopening automatically. Vault-linked boards are reloaded on demand by their saved path.

### Apps

Crow currently supports opening a source file in its default editor and in Obsidian when the file belongs to a vault. The T3 Code adapter offers an explicit **Start and track** action (submit the chosen payload through the supported CLI) and a **Prepare draft** action (open an unsent draft for review). Choosing a payload or project, or preparing a draft, does not submit a prompt; only the explicit start does. This paragraph is superseded for T3 Code by [the manual T3 handoff spec](2026-12-14-manual-t3-handoff.md). Verify the supported T3 draft and CLI entry points before building the adapter.

Obsidian is offered only when the focused card's file is inside an Obsidian vault and Obsidian can handle an `obsidian://` URL. Resolve the owning vault (connected vault or enclosing `.obsidian` directory), then open `obsidian://open?vault=<vault name>&file=<relative note path without extension>`; for a board task, open the owning board. Opening is a user action and does not write the source. Omit the row when no vault or app is available.

| Payload choice | Meaning | Scope |
| --- | --- | --- |
| Text | Raw Markdown of the workspace note or selected task, including its indented content | Use the selected card as the content boundary |
| File | Attach a Markdown file | Attach the source Markdown for a workspace card. For an Obsidian task, offer each applicable variant explicitly, including a task-only Markdown export, a linked note, and the entire owning board |
| Link | Insert a link that opens the card or its source | Offer each applicable link explicitly, including a Crow card link, an Obsidian location link, and the original source URL |
| Full rendered text | Insert the readable text Crow displays when the card is opened | Include the visible text of embeds already rendered inside the opened card. Preserve ordinary links without expanding their targets |

Offer a link only when it can resolve to the labeled target. A link to the owning board may be offered with that label when a stable task link is unavailable. Use the existing authorized link resolver. If several linked notes are eligible, show their names and let the user choose one. Omit a payload that cannot be produced rather than showing a dead row; document the missing capability in this spec and the app documentation. File is therefore not offered until T3 Code exposes an attachment ingress. Keep exported attachments alive until the receiver has ingested them. Preserve all original notes.

Cancel before creating a draft if the card’s revision or authorization no longer supports the chosen payload. Report missing T3, unavailable projects, or failed draft preparation without starting a run. A draft must visibly contain the chosen payload in the chosen project. Verify this against a disposable card. This feature extends the original integration scope with user-initiated draft preparation. Production locks and automated agent execution stay outside the feature.

App adapters and their default keys and labels live in Swift source for the first release. Register them through the same command registry as other built-in actions.

## Behavior and acceptance criteria

| Given | When | Then |
| --- | --- | --- |
| An eligible card is highlighted on a supported surface | The user taps Space | The bottom-right popup shows the root key map |
| The popup is on any level with a matching group | The user presses its key | The same popup shows the group's entries |
| The popup is on any level with a matching available action | The user presses its key | Crow invokes the associated action once |
| A workspace card has level-two Kanban columns | The user presses Space then `k` | Crow opens that file as the root board, clears board history, and leaves the source bytes unchanged |
| A board task contains a link to another Kanban board | The user presses Space then `k` | Crow opens the linked board; the current board is not offered as a target |
| A card has no board and no linked board target, or several targets exist | The user presses Space then `k` | With no target the row is absent; with several targets a numbered shortlist appears and selecting a row opens only that board |
| A board is opened | The app adds it to Saved views → Open boards | Switching views does not remove it. Selecting the row returns to that board |
| An open-board row is closed with its `×` control | The board is removed from the list | If it was current, the last remaining open board opens; if none remain, the workspace returns. No note is deleted |
| The app quits with open boards | It launches again | The same open-board list returns and the last active board is restored; a workspace view remains the workspace view |
| The card's file is inside an Obsidian vault and Obsidian is installed | The user presses Space then `a` then `o` | Obsidian opens the owning vault and the card's note (or its owning board for a board task); the source is unchanged |
| The card is outside an Obsidian vault or Obsidian is unavailable | The user opens Apps | The Obsidian row is absent; pressing `o` does nothing |
| The popup is open | The user presses an unmatched sequence key | The popup closes. Consume the key so an existing board shortcut cannot also act |
| A text field, Markdown editor, sheet or native menu owns input | The user presses Space | The active control handles the key normally |
| A submenu is open | The user presses Escape or Delete (⌫) | Escape closes every level; Delete returns to the parent. At root, Delete closes |
| The user pauses or holds down a key | A delay or key-repeat event occurs | The popup stays open until deliberate input or dismissal; repeats never dispatch or advance a sequence |
| The popup is open | The user presses Space again or clicks outside | Close the popup. An outside click continues to its normal target |
| The popup is open | The user clicks a row or navigates with Up/Down and presses Return | Follow the same branch or action as the row’s shortcut |
| The card or board context becomes invalid during a sequence | The user finishes the sequence | No command runs against a replacement selection; stale writes remain blocked by the existing operation |
| A command needs confirmation or an editor | The user chooses it | Dismiss the popup before handing control to the existing UI, with its normal cancel, focus and error behavior |

Native menus, sheets and text entry take priority over leader input. While open, the popup claims supported sequence and navigation keys before the board. Command, Control and Option chords dismiss and pass through to normal macOS or Crow routing. Shifted letters match case-insensitively using the active keyboard layout. Closing without dispatch restores the origin focus if valid, unless another control or window has taken focus. Window deactivation, board switches and stale origin context end the sequence.

Leader menus are context-filtered: a row appears only when the focused card can run it now. Inapplicable or unavailable actions are omitted rather than shown as disabled placeholders. For example, Open as Kanban board is absent when the focused card or task has no own or linked board target; a board task does not offer its current board as a target. File is absent because T3 prompt links have no attachment ingress; and a project without a repository identity is absent. A parent group is omitted when it has no applicable rows. Document missing capabilities in this spec and the app documentation instead of advertising a dead row. This keeps the visible key map equal to the executable key map.

## Design and decisions

### Popup layout

Use the supplied LazyVim screenshot as a reference for placement, density, aligned key labels, visible submenu rows and a small dismissal footer. The approved native Prism design handoff was retired with the native app ([ADR 033](../adr/033-retire-native-macos-app.md)); use the existing terminal-appropriate Prism palette and spacing in the Go implementation. The wireframe shows illustrative keys and commands. Display single-letter keys in lowercase, matching the unshifted key; digits and named keys keep their usual labels.

```text
Board viewport
┌──────────────────────────────────────────────────────────┐
│                                                          │
│  [ highlighted card ]                                   │
│                                                          │
│                               ┌─ Space › Move ─────────┐ │
│                               │ 1 / t   Triage         │ │
│                               │ 2 / b   Backlog        │ │
│                               │ 3 / w   Work           │ │
│                               │ 4 / d   Done           │ │
│                               │ 5 / a   Archive        │ │
│                               │ Esc Close      ⌫ Back  │ │
│                               └────────────────────────┘ │
└──────────────────────────────────────────────────────────┘
```

Anchor within the board viewport so it remains fixed while board content scrolls. Align key labels, distinguish branches with a chevron and accessible description, and keep the path and dismissal hints readable. At smaller window sizes, constrain and scroll the rows while keeping the footer reachable. Verify accessibility announcements, reading order, focus restoration, and Reduce Motion, Reduce Transparency and Increase Contrast. Expose the Space shortcut in Crow’s keyboard help or an existing board hint.

### Interaction flow

```mermaid
stateDiagram-v2
    [*] --> Closed
    Closed --> Root: Space with an eligible card
    Root --> Submenu: Matching group key
    Submenu --> Submenu: Matching nested group key
    Root --> Dispatch: Matching available action
    Submenu --> Dispatch: Matching available action
    Dispatch --> Closed: Invoke existing action once
    Root --> Closed: Unmatched key or dismissal
    Submenu --> Closed: Unmatched key or dismissal
    Submenu --> Parent: Delete returns one level
    Parent --> Root: Parent is root
    Parent --> Submenu: Parent is another submenu
    Root --> Closed: Origin becomes invalid
    Submenu --> Closed: Origin becomes invalid
```

Dispatch returns to normal keyboard routing before handing control to another surface.

### Command architecture

Start with a typed in-app command registry. Feature modules contribute groups and actions. Groups declare paths and labels; action descriptors declare a stable action ID, key path, label, supported contexts, and availability. Both rendering and dispatch use the same resolved tree so visible bindings and executable bindings agree. Handlers call existing Crow operations with a revalidated target. Binding validation catches duplicate sibling keys and action/group collisions. Document where the owner adds a group, binding, or app adapter.

```mermaid
flowchart LR
    Modules[Built-in feature modules] --> Registry[Validated command registry]
    Registry --> Tree[Command tree for current context]
    Context[Window, board, card and revision] --> Tree
    Tree --> Popup[Popup rows and key labels]
    Tree --> Router[Sequence matching]
    Router --> Check[Revalidate target and availability]
    Check --> Action[Existing Crow action]
    Check --> Rejected[Cancel or omit unavailable]
```

The extension contract for this release is source-registered Swift modules. Record the architecture decision in an ADR during implementation.

## Test plan

- Begin with failing behavior tests for root activation, nested matching, single dispatch, unmatched-key cancellation, candidate collisions, and stale-context rejection. Add cases for the agreed grammar and column alias policy. Observe the intended failure before implementing each behavior.
- Exercise both card models. Test duplicate heading names and a board file modified between opening the popup and invoking a mutation. Check that locked or stale mutations preserve source bytes, and that workspace placement changes leave source bytes intact.
- Run native tests and manual checks using temporary Markdown files and vaults with an isolated `CROW_WORKSPACE_PATH`. Verify opening, branching, acting, cancelling, restoring board focus and normal typing. Exercise sheets, menus, rapid sequences, key repeat, window switching and external refresh.
- Verify numbered and first-letter moves against duplicate initials, duplicate headings, filtered views and overflow. Verify that the final destination selection immediately invokes the existing move operation once in each board mode. Check that column 12 retains its number in More columns and that pressing `1` at the first level commits without waiting for a second digit. Verify that opening a shared-initial shortlist performs no move and selecting an original number targets the intended column. Verify `Space k` opens a workspace board, opens a linked board from a board task, excludes the current board, shows a shortlist for several targets, and is absent when there is no target. Verify that every opened board appears under Saved views → Open boards, switching views does not remove it, and the `×` control closes it and selects another board or the workspace. Quit and relaunch with boards open and with a workspace view to verify the persisted list and active board, including a vault-linked board. Verify `Space a o` appears only for vault files, resolves the owning vault and relative note path, and is absent outside a vault or when Obsidian is unavailable. For Apps, use a fake receiver to check payload boundaries, rendered embeds versus ordinary links, one dispatch, cancel without submission, and unavailable-app behavior, then exercise the agreed T3 Code flow with a disposable card.
- Inspect the native popup at regular and small window sizes, including overflow, VoiceOver and accessibility appearance settings. Check that opening it does not unexpectedly scroll the board or wait on disk I/O.

## Evidence and remaining work

### Automated

On 2 December 2026, `swift test` passed 76 tests. New red/green coverage added during implementation includes:

- destination numbering after the current column is omitted, page-local shortcuts, shortlist paging that skips empty pages, and off-page number rejection;
- registry rejection of invalid keys, nested sibling collisions and duplicate action IDs;
- rendered-text extraction (front matter removed, ordinary links kept as label plus target, resolved embeds expanded, missing embeds left as their label);
- linked Kanban target resolution from a board task, a workspace board itself, a plain note linking to a board, and an on-demand vault board;
- workspace open-board refs decoding with defaults, round-tripping, persisting, resolving to a workspace card and clearing on close;
- vault open-board refs persisting by path and resolving after an on-demand reload;
- board-command availability used to omit the row when the card or task has no board target;
- Obsidian app URL construction with the owning vault name, nested relative path and absence outside a vault;
- link choices that omit unresolvable targets and append resolved wiki-linked notes by name;
- payload choices that omit File and unresolvable links;
- the store read offering `Source file` / `Owning board` plus resolved linked notes without changing source bytes;
- `T3DraftLink` repository targeting, the 8,000-unit limit and `+` encoding;
- project catalog decoding and omission of entries without a targetable repository.

`scripts/build-app.sh` completed and produced `build/Crow.app`.

### Native checks

All checks used disposable Markdown files and a temporary workspace via `CROW_WORKSPACE_PATH`. A temporary `t3-projects.json` supplied two projects through `CROW_T3_PROJECTS_PATH`.

- Workspace move: Space → m showed original numbers 1 Triage, 3 Work, 4 Done and 5 Archive (current Backlog omitted); `w` moved the card to Work. The workspace JSON gained `override: work`; the source Markdown was unchanged.
- Open as board: a workspace card with Kanban columns showed `Open as Kanban board`; `k` opened its board. A disposable parent board with a task linking to `Child Board` showed `Open as Kanban board` while inside the parent; `k` opened `Child Board`. With the real Pandex board open, selecting the task linking to `Popscreen Kanban` and pressing `k` opened `Popscreen Kanban` from the connected vault. A workspace Pandex card with both its own board and a linked board showed a numbered shortlist (`1 Pandex`, `2 Popscreen Kanban`). A card or task with no board target hid the row, and pressing `k` closed the menu.
- Open boards: opening the parent and child boards added both to **Saved views → Open boards** with `×` controls. Closing `Child Board` removed it and switched to `Parent Board`; closing `Parent Board` returned to All work and removed the section. Switching views did not remove open boards. Relaunch tests: with `Child Board` active, relaunch restored `Child Board` and both rows; after closing `Child Board`, relaunch restored `Parent Board` only; after closing `Parent Board`, relaunch returned to All work with no Open boards; leaving on All work kept the list but restored the workspace view. A vault-backed board ref resolves by path after an on-demand reload (store test).
- Board move with duplicate headings: on a board with two `Blocked` columns, Space → m → b opened a shortlist showing `2 Blocked` and `4 Blocked` without moving. Delete restored the full map; `4` moved the task and its indented detail to the top of the second `Blocked` column. Only the board file changed.
- Overflow: a 12-column board showed columns 10–12 on the `0` page with page-local keys 1–3 while retaining original numbers 10–12. Space → m → 0 → 3 moved the task to column 12. Space → m → c opened the shortlist on the page containing the first matching column and selecting the shown row moved to column 11.
- Payloads and projects: Space → a → t showed Text, Link and Full rendered text; File was absent because T3 has no attachment ingress. Link showed a `Source file` row; resolved wiki-linked notes are appended by name (store-level test). The project menu showed only `crow` (repository `rymawby/crow`); the local project without a repository was absent. Apps also retains the existing “Open in default editor” action.
- Obsidian app: for the disposable vault card, Space → a showed T3 Code, Obsidian and Open in default editor with keys `t`, `o` and `e`. The store test confirmed the URL is `obsidian://open?vault=My Vault&file=Notes/Alpha` and nil outside a vault. Actual launch into a registered Obsidian vault was not exercised because the disposable temporary vault is not registered in Obsidian; the installed Obsidian app does handle `obsidian://` URLs.
- T3 draft preparation: selecting Text created an unsent draft in the T3 Code `crow` project containing the raw Markdown of the disposable card, including front matter. Selecting Full rendered text created a second unsent draft containing the readable text (`Alpha card` and the link label with its target); both unsent drafts remained side by side, so the second link did not replace the first. No agent run started and no prompt was submitted.
- Stale revision: while the Move menu was open, an external edit changed the card on disk. Selecting a destination produced “The card changed or is unavailable. Reopen the command menu.” and the workspace placement did not change.
- Lock: with a fixture lock on the board file, Space → m → destination produced “This board is locked. The card was not moved.” and the board bytes were unchanged.
- Repeat and chords: a repeated `m` did not advance the menu; a normal `m` did. ⌘→ dismissed the menu and completed the normal Crow move. Space and letters typed into the focused search field did not open the menu.
- Dismissal and focus: an outside mouse click dismissed the menu and the clicked Backlog control received the click. After Escape-closing the menu, Return opened the selected card’s detail, confirming board focus restoration. Window deactivation and view/board switches also close the menu.
- Sizes and accessibility: the menu was inspected at 900×508 and 1280×800. Rows scroll and the footer stays reachable; the panel does not scroll the board. The accessibility tree exposed only applicable rows as buttons; absent actions had no dead row. Reduce Motion, Reduce Transparency and Increase Contrast were not exercised as system-setting passes; the panel uses opaque Prism colours and has no motion of its own, and its border strengthens for Increase Contrast.

### Remaining gaps

- File is omitted from the payload menu until T3 Code exposes an attachment ingress; the supported prompt link has no attachment parameter. The installed T3 Code Beta 0.1.13 `/new` parser accepts `prompt`, `repo`, `provider` and `model`; it has no attachment or project-id parameter.
- A Crow card URL needs a registered Crow URL scheme and resolver; it is not offered.
- The Obsidian location link is implemented through the authorized vault lookup but was not exercised natively in this run; the Source file link was.
- The Obsidian app row and URL construction were verified, but launching into a registered Obsidian vault was not exercised because the disposable fixture vault is not registered in Obsidian. The owner can verify with a real connected vault.
- Native UI tests were attempted with `xcodebuild … -only-testing:CrowUITests/CrowUITests/testLeaderSpaceMovesWorkspaceCardAndPreservesSource test`, but the runner hung before establishing a connection (`The test runner hung before establishing connection`). The UI test bundle compiles with `build-for-testing`; no UI-test pass is claimed.
- A full VoiceOver runtime pass and system Reduce Motion/Reduce Transparency/Increase Contrast passes remain unverified; the accessibility tree and appearance behaviour were inspected as described above.
- T3 projects are source/config-owned because no public T3 project-enumeration API is available; prompt links also cap text at 8,000 UTF-16 units. T3 itself asks before replacing a different non-empty draft.

The two disposable T3 test drafts remain unsent in the `crow` project for review; submitting them would start a run and was deliberately not done.
