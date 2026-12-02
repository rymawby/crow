# Feature: Edit and reveal the selected card with Leader Key

Status: implemented and verified in native workspace and Obsidian board modes, 2 December 2026. The native UI-test runner still hung before connecting; see Evidence.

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

Implemented on the parent Leader Key from PR #2. Root `e` and `r` are registered in `LeaderUIState.registry`; `CrowStore.leaderEditTarget`, `leaderSourceFile` and the injectable `revealInFinder` step resolve the captured card and recheck lock, authorization, revision and the exact file. Disabled rows carry a reason and never dispatch.

Automated evidence:

- `Tests/CrowCoreTests/LeaderCardActionTests.swift` covers the root bindings, workspace-note and board-task edit targets, stale revisions, vanished tasks, unavailable sources, newly acquired locks, disabled rows, and exact reveal targets in both modes.
- `swift test` passes 87 tests with 0 failures, including the existing leader, editor, conflict and lock coverage.
- `scripts/build-app.sh` produces `build/Crow.app`.

Native evidence with disposable Markdown fixtures and an isolated `CROW_WORKSPACE_PATH`:

- `Space e` on a workspace card opened the Markdown editor with keyboard focus in its text area; the source hash did not change. The dirty-close guard offered Keep editing / Discard draft / Save changes, and an explicit save changed only that fixture.
- `Space e` on a board task opened the existing task editor with the task text focused. Saving changed only that task line and preserved headings, indentation and neighbouring tasks. An external edit made during the draft blocked the save and retained the draft.
- `Space r` selected the exact workspace note, and the owning board file for a board task, in Finder. A task containing `[[linked]]` still revealed the board rather than the linked note. A locked but readable file was revealed.
- A locked source showed `Edit selected card…` disabled with “Locked by Agent.” and did not open an editor. A lock acquired after the popup opened was caught at dispatch. Reveal remained available.
- A missing note produced “The source file is missing or inaccessible.” for reveal and no editor for edit. A board changed externally after the popup opened produced “The card changed. Reopen the command menu.” and no editor.
- At an 800×600 window the popup kept all root rows and the dismissal/selection footer visible and readable.

Remaining verification gaps:

- Native UI tests remain blocked by the session environment, not by this feature. An untouched parent test fails identically. The unsigned runner is killed before connecting; an ad-hoc-signed rebuild reaches “Timed out while enabling automation mode.” The added `testLeaderEditsWorkspaceCardWithoutChangingSource` and `testLeaderEditsBoardTaskWithoutChangingBoard` were therefore not executed; the same user paths were checked manually instead.
- The separate Command Palette session owns ⌘⇧P and the palette; this branch does not change that routing or the palette.
- A full VoiceOver and system appearance-setting pass for the new rows was not repeated.
