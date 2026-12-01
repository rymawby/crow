# Feature · Leader key

Status: ready for implementation. T3 draft ingress is a discovery and verification item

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
| `Space a` | Show apps that can receive content from the highlighted card | Start with source-registered destinations, including T3 Code |
| `Space a t` | Start a T3 Code handoff for the highlighted card | Let the user choose Text, File, Link, or Full rendered text and a T3 project, then prepare a new draft for review and manual submission |

### Move

Number columns from 1 in the full board order. Include empty and filtered-out destinations. Omit the current column without renumbering. Identify destinations by the board model’s identity, and distinguish duplicate headings by their displayed numbers.

- The first page covers columns 1–9 using their original digits. Press `0` for **More columns** when another page exists. Each later page covers the next nine column numbers and uses page-local shortcuts `1`–`9`, labeled separately from the original numbers. For example, `Space m 0 3` selects column 12 if it is available.
- Match the first letter case-insensitively across all eligible destinations, including later pages. A unique initial selects directly. A shared initial opens a shortlist in board order with original column numbers. For example, `Space m b` can show **2 Backlog** and **5 Blocked**, and `5` selects Blocked. Use the same numbered page ranges for shortlists, skipping empty pages. A number selects only a row shown on the current page.
- Capture a stable map for the sequence. If refreshing the board invalidates the origin or chosen destination, cancel and tell the user to reopen the menu. Never reassign keys mid-sequence.
- The final key or row selection commits once through the existing safe move path and places the card at the top. It stays in the current view. If the destination is filtered out, announce the successful move and reconcile focus to a remaining visible card or the board. When visible, follow the moved card using Crow’s normal focus and minimal scrolling behavior. Report a failed move through the existing error path.

### Apps

Crow currently supports opening a source file in its default editor. The T3 Code adapter must let the user select a payload and project, then prepare a new T3 draft for review and manual submission. Choosing an app or payload does not submit a prompt or start an agent run. Choose the payload first, then the project. Verify the supported T3 draft entry point before building the adapter.

| Payload choice | Meaning | Scope |
| --- | --- | --- |
| Text | Raw Markdown of the workspace note or selected task, including its indented content | Use the selected card as the content boundary |
| File | Attach a Markdown file | Attach the source Markdown for a workspace card. For an Obsidian task, offer each applicable variant explicitly, including a task-only Markdown export, a linked note, and the entire owning board |
| Link | Insert a link that opens the card or its source | Offer each applicable link explicitly, including a Crow card link, an Obsidian location link, and the original source URL |
| Full rendered text | Insert the readable text Crow displays when the card is opened | Include the visible text of embeds already rendered inside the opened card. Preserve ordinary links without expanding their targets |

Offer a link only when it can resolve to the labeled target. A link to the owning board may be offered with that label when a stable task link is unavailable. Use the existing authorized link resolver. If several linked notes are eligible, show their names and let the user choose one. Show an unavailable reason when a requested payload cannot be produced. Keep exported attachments alive until the receiver has ingested them. Preserve all original notes.

Cancel before creating a draft if the card’s revision or authorization no longer supports the chosen payload. Report missing T3, unavailable projects, or failed draft preparation without starting a run. A draft must visibly contain the chosen payload in the chosen project. Verify this against a disposable card. This feature extends the original integration scope with user-initiated draft preparation. Production locks and automated agent execution stay outside the feature.

App adapters and their default keys and labels live in Swift source for the first release. Register them through the same command registry as other built-in actions.

## Behavior and acceptance criteria

| Given | When | Then |
| --- | --- | --- |
| An eligible card is highlighted on a supported surface | The user taps Space | The bottom-right popup shows the root key map |
| The popup is on any level with a matching group | The user presses its key | The same popup shows the group's entries |
| The popup is on any level with a matching available action | The user presses its key | Crow invokes the associated action once |
| The popup is open | The user presses an unmatched sequence key | The popup closes. Consume the key so an existing board shortcut cannot also act |
| A text field, Markdown editor, sheet or native menu owns input | The user presses Space | The active control handles the key normally |
| A submenu is open | The user presses Escape or Delete (⌫) | Escape closes every level; Delete returns to the parent. At root, Delete closes |
| The user pauses or holds down a key | A delay or key-repeat event occurs | The popup stays open until deliberate input or dismissal; repeats never dispatch or advance a sequence |
| The popup is open | The user presses Space again or clicks outside | Close the popup. An outside click continues to its normal target |
| The popup is open | The user clicks a row or navigates with Up/Down and presses Return | Follow the same branch or action as the row’s shortcut |
| The card or board context becomes invalid during a sequence | The user finishes the sequence | No command runs against a replacement selection; stale writes remain blocked by the existing operation |
| A command needs confirmation or an editor | The user chooses it | Dismiss the popup before handing control to the existing UI, with its normal cancel, focus and error behavior |

Native menus, sheets and text entry take priority over leader input. While open, the popup claims supported sequence and navigation keys before the board. Command, Control and Option chords dismiss and pass through to normal macOS or Crow routing. Shifted letters match case-insensitively using the active keyboard layout. Closing without dispatch restores the origin focus if valid, unless another control or window has taken focus. Window deactivation, board switches and stale origin context end the sequence. Show disabled rows with a reason when the command is meaningful in the current context but unavailable. Selecting a disabled row never runs an action.

## Design and decisions

### Popup layout

Use the supplied LazyVim screenshot as a reference for placement, density, aligned key labels, visible submenu rows and a small dismissal footer. Use Crow's [approved Prism handoff](../../exports/crow-macos-design/README.md) and [tokens](../../exports/crow-macos-design/Tokens/prism.json) for the native panel. The wireframe shows illustrative keys and commands.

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
    Check --> Rejected[Cancel or show why unavailable]
```

The extension contract for this release is source-registered Swift modules. Record the architecture decision in an ADR during implementation.

## Test plan

- Begin with failing behavior tests for root activation, nested matching, single dispatch, unmatched-key cancellation, candidate collisions, and stale-context rejection. Add cases for the agreed grammar and column alias policy. Observe the intended failure before implementing each behavior.
- Exercise both card models. Test duplicate heading names and a board file modified between opening the popup and invoking a mutation. Check that locked or stale mutations preserve source bytes, and that workspace placement changes leave source bytes intact.
- Run native tests and manual checks using temporary Markdown files and vaults with an isolated `CROW_WORKSPACE_PATH`. Verify opening, branching, acting, cancelling, restoring board focus and normal typing. Exercise sheets, menus, rapid sequences, key repeat, window switching and external refresh.
- Verify numbered and first-letter moves against duplicate initials, duplicate headings, filtered views and overflow. Verify that the final destination selection immediately invokes the existing move operation once in each board mode. Check that column 12 retains its number in More columns and that pressing `1` at the first level commits without waiting for a second digit. Verify that opening a shared-initial shortlist performs no move and selecting an original number targets the intended column. For Apps, use a fake receiver to check payload boundaries, rendered embeds versus ordinary links, one dispatch, cancel without submission, and unavailable-app behavior, then exercise the agreed T3 Code flow with a disposable card.
- Inspect the native popup at regular and small window sizes, including overflow, VoiceOver and accessibility appearance settings. Check that opening it does not unexpectedly scroll the board or wait on disk I/O.

## Evidence and remaining work

Product interview complete. The implementation and native checks are pending. Establish the supported T3 Code draft ingress before committing to a transport. If no supported route can prepare the selected payload in a draft, report that specific dependency and the independently verified work. A submitted thread or a clipboard-only transfer does not satisfy draft acceptance.
