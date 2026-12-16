# ADR 026: Cross-file board card transfers with a durable move journal

Status: accepted

Date: 2026-12-16

Related: [ADR 002](002-safe-markdown-writes.md), [ADR 013](013-terminal-workspace-and-coordination.md), [ADR 021](021-inbox-kanban-transfer-destinations.md).

## Context

Standalone Obsidian Kanban tasks can move back to Inbox or to a column on another board. A board-to-board move changes two independent Markdown files; a board-to-Inbox move changes one board file and the terminal workspace JSON. Neither pair is atomic. A crash, lock change or external edit between writes must not duplicate a card, delete the wrong task, overwrite newer content or report an unconfirmed move as complete. Inbox also needs to reconstruct a later Inbox-to-board move without losing checkbox state, indentation, links or line endings.

## Decision

The terminal workspace stores a durable `pendingBoardTransfers` journal. Before the first file write, Crow records the exact reviewed source and destination revisions, the planned resulting revisions/hashes, the source line position and exact task block hash, the exact line counts removed from the source and inserted into the destination, and the destination column occurrence/item position or planned Inbox item identity. Source tasks are identified by revision, line position and block hash, never by title matching; duplicate tasks and headings stay distinct.

Writes are ordered and revalidated:

1. The journal is saved to workspace JSON before any board or Inbox destination write.
2. Both source and destination revisions, task identity and advisory locks are checked immediately before the destination write. Preflight also rejects a move while another board transfer or pending Inbox transfer touches either board, and rejects shifted positions carrying task-scoped agent state or retained board drafts.
3. Board-to-board moves write the complete task block at the top of the selected destination column while preserving unrelated destination bytes. Immediately after that destination commit, completed automation runs on the shifted destination cards/columns are remapped and the `destinationStateMigrated` marker is saved; active runs block instead. Board-to-Inbox moves add the planned Inbox item and mark it committed in the same workspace save that retains the journal. Legacy Inbox-to-workflow/board repair methods still clear uncommitted Inbox transfer journals.
4. Both locations, exact revisions and locks are checked again before source removal. Source removal deletes only the recorded task block at its exact position.
5. Finalization revalidates the tool's state preconditions, moves selected plain task state to the destination, remaps completed automation runs on shifted source cards/columns using the recorded removed line count, then clears the journal in the same workspace save. The destination is never rolled back if source removal fails; that state is reported as an incomplete move and remains journaled for retry/relaunch.
6. Existing Inbox-to-board Copy/Move transfers journal the exact inserted line count in their pending record and remap completed destination automation runs on commit or recovery before clearing the pending record; active runs and shifted agent state/drafts block with the destination unchanged.

Reconciliation classifies each side from exact revisions/hashes: an uncommitted move whose source and destination are still at their reviewed revisions clears its journal without board writes; a committed destination with an intact source removes the exact recorded source block; a completed source removal with a committed destination finalizes the record. Any revision outside the recorded reviewed/planned pair, missing file, mismatched task identity or newly conflicting shifted state keeps the journal and requires explicit review. No ambiguous file is overwritten.

Board-to-Inbox captures store a structured `taskSource` (checkbox prefix/state, first-line title, continuation lines with exact indentation and line endings). The Inbox derives readable title/body fields without raw checkbox syntax. Legacy captures without `taskSource` keep the existing board-task text path. Inbox-to-board insertion uses the structured block when present and preserves its bytes.

Linked-note tasks keep their note identity and session state untouched. Plain task-scoped state is checked before moving: active agent processes, drafts, active automation runs, shifted agent state or drafts on other cards, and pending-transfer conflicts block with an actionable explanation; shifted completed automation history is remapped to the cards' new line identities with stable run ids. Safe board-to-board selected-card state (joins, session history, restore albums and completed automation history) migrates only in the finalization save after source removal. The existing active-run guard applies to both Move to Inbox and Move to board and to Inbox-to-board Copy/Move. Destination-added automation events fire after the destination commit; source-removed events fire after source removal. Stable transfer-derived event revisions let the workspace claim ledger suppress duplicate dispatches during reconciliation.

## Consequences

Interrupted transfers recover without duplicate insertion or deletion and preserve externally edited files for explicit review. Board card and column ids are line positions: removing a source block and inserting a destination block renumbers later cards and headings on both boards. Completed automation run history is remapped to the new card/column ids with its run ids preserved; shifted cards carrying agent state, retained board drafts or active automation, and live agent processes on shifted cards, block before any write rather than moving state onto a different task. Ambiguous or incomplete records stay in workspace JSON until retried or reviewed. There is no separate destructive rollback action. The detailed behavior and verification evidence live in the [feature spec](../specs/2026-12-16-board-card-transfers.md).
