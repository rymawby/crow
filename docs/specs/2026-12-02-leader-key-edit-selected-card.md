# Feature: Edit and reveal the selected card with Leader Key

Status: ready for implementation once the parent Leader Key is available

Date: 2026-12-02

Related: [Leader Key](2026-12-01-leader-key.md), [Crow product spec](../../SPEC.md) §§8–10 and 14, [safe Markdown writes](../adr/002-safe-markdown-writes.md).

## Problem and outcome

From a board with a highlighted card, use the Leader Key popup to open its existing editor or reveal its source file in Finder.

## Scope and constraints

- Add **Edit selected card…** as a Leader Key action. Use `Space e`.
- Add **Reveal source in Finder** as a Leader Key action. Use `Space r`.
- In the aggregate workspace, the card represents one Markdown file. Open its existing Markdown editor.
- In a standalone Obsidian board, the card represents a top-level task. Open the existing task editor for that card within its owning Markdown file. Linked notes remain separate.
- Keep the parent Leader Key's keyboard focus rules and the existing editor's save, cancellation, authorization, lock and revision behavior. No workspace migration or new data format is needed.

## Behavior and acceptance criteria

- Given an editable card highlighted on an eligible board, choosing **Edit selected card…** dismisses the Leader Key popup and opens the correct editor with focus. Opening the editor leaves disk contents unchanged.
- Choosing **Reveal source in Finder** dismisses the popup and brings Finder forward with the exact source file selected. For an aggregate card, use its Markdown file. For an Obsidian task, use the owning board file. Resolve the current authorized file reference before invoking Finder and report a missing or inaccessible source in Crow. A readable locked file can be revealed. This action performs no writes.
- Resolve the highlighted card using the parent Leader Key's captured context and recheck eligibility when the command executes. A vanished card, changed board revision or newly acquired lock must never open an editor for a different card. Use the parent feature’s disabled-row and feedback conventions. A locked card can still be revealed if its source is accessible.
- In a Markdown editor, filter field, sheet or native menu, the active control keeps keyboard input priority. Cancelling the Leader Key popup keeps board focus. Closing the editor uses its normal draft guard and focus restoration.
- Explicit Save updates only the intended source. For a task, preserve neighbouring tasks, headings and unrelated Markdown. Write failures and conflicts retain the draft.

## Design and decisions

Use the [parent popup design](2026-12-01-leader-key.md) and existing Crow editors. The root rows are `e  Edit selected card…` and `r  Reveal source in Finder`. Register both with the parent’s source-defined command map and verify that the implementation base has no conflicting root bindings. If the palette opens while Leader Key is active, dismiss Leader Key and route the chord to the palette.

```mermaid
flowchart LR
    A["Highlighted card"] -->|"Space"| B["Leader Key popup"]
    B -->|"Choose Reveal source in Finder"| G["Resolve and reveal the source file"]
    B -->|"Choose Edit selected card"| C{"Recheck target and eligibility"}
    C -->|"Workspace card"| D["Open Markdown editor"]
    C -->|"Obsidian task"| E["Open task editor"]
    C -->|"Unavailable"| F["Keep board context and report reason"]
```

## Test plan

- Start with failing behavior tests for routing each card type to its editor and rejecting a stale or ineligible target.
- Test Finder target resolution in both board modes, including a task whose body links to a separate note and an unavailable file. Verify exact file selection in native Finder with disposable fixtures.
- Use temporary notes and a temporary board with neighbouring tasks. Verify source bytes on open, cancellation, failed save and successful save.
- Exercise actual keyboard input on both native board surfaces. Check editor focus, dirty cancellation, a lock or external edit during the interaction, and the parent popup at minimum window size.

## Evidence and remaining work

The checkout contains separate Markdown and Kanban task editors. Reuse both editors. The `e` and `r` bindings are defaults selected during finalization and are distinct from the parent spec’s documented root keys. Implementation and native verification are pending.
