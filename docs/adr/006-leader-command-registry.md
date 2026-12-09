# 006 — Source-registered leader commands

Status: accepted and implemented, 2026-12-02. T3 Code file attachments and a Crow card URL remain unavailable; see [the leader-key spec](../specs/2026-12-01-leader-key.md).

Crow's leader commands are Swift declarations validated for sibling key collisions and duplicate action IDs. The same resolved declarations supply the rows and the dispatch keys, so a visible binding cannot diverge from an executable one. A session captures the card, board and revision context and revalidates it before invoking an existing operation. Workspace moves change workspace placement; Obsidian moves retain the coordinated revision and lock checks in [ADR 002](002-safe-markdown-writes.md) and the model distinction in [ADR 003](003-board-models.md).

## Where the feature lives

- `Sources/CrowCore/LeaderRegistry.swift` — `LeaderNode`, validated `LeaderRegistry`, and `LeaderSession` for nested static groups.
- `Sources/CrowCore/LeaderDestinations.swift` — stable original numbering, page-local shortcuts, initial-letter shortlists, and back/paging history.
- `Sources/CrowCore/LeaderPayload.swift` — payload and link choices, rendered-text extraction, project rows.
- `Sources/CrowCore/KanbanBoardCommand.swift` — availability for opening a workspace card as a Kanban board.
- `Sources/CrowCore/T3DraftLink.swift` — the non-submitting `t3code://new` draft link and repository validation.
- `Sources/CrowCore/T3ProjectCatalog.swift` — source/config-owned T3 project list.
- `Sources/CrowCore/LeaderCardActions.swift` — edit-target and action-failure types for the card commands.
- `Sources/CrowApp/CrowApp.swift` — `LeaderUIState` builds the context tree and `ContentView.handleLeader` dispatches it; `BoardKeyboard` owns leader key routing and `LeaderClickMonitor` handles outside clicks.

## Adding a group, action or app

Add a `.group` or `.action` to `LeaderUIState.registry` (root) or `LeaderUIState.appNodes` (apps) with a unique one-character key and a stable action ID. Add a branch in `ContentView.handleLeader`; for a dynamic menu build a `LeaderRow` array from the same data the dispatcher uses. Add a behavior test in `Tests/CrowCoreTests/LeaderKeyTests.swift`, or a native test when the behavior depends on AppKit or the window. Call an existing Crow operation rather than writing files directly, and revalidate the captured revision/origin immediately before dispatch.

Menus are context-filtered: an action appears only when the focused card can run it now. A row that is not meaningful in this context is omitted, and a parent group is omitted when it has no applicable rows. A command that is meaningful but temporarily unavailable is shown disabled with its reason, and selecting it never dispatches. The built-in `k` action (“Open as Kanban board”) resolves the focused card’s Kanban target: its own board for a workspace card with level-two columns, otherwise linked boards from the note or board task. It excludes the current board, shows a numbered shortlist when several targets exist, and is omitted when none exist. `openBoardTarget` revalidates the origin before setting the root board. Opening is read-only; the source file is not rewritten. Add an availability predicate for each new command and test both the visible and hidden cases.

Bookmarks are not permanent file identity. An atomic save or external replace can mark a membership bookmark stale; Crow renews it against the same authorized path after its own writes and when a Leader target is resolved, so a stale bookmark does not surface as a missing file. A path mismatch still fails closed, and the revision and lock checks remain in force.

Implicit reference activation is not the `k` command. Clicking a wiki link or opening it with Return targets a normal focused card/editor. It enters board mode only when the target file carries the Obsidian `kanban-plugin` marker. Level-two headings alone are enough for the explicit `k` projection, but they must never silently redirect an ordinary note (for example a specification with `##` sections) into board mode. Linked reads keep their bookmark, revision and lock checks; a transient read failure leaves an error card that the next activation retries.

Root `e` (“Edit selected card…”) opens the workspace note’s Markdown editor or the selected Obsidian task’s editor. Root `r` (“Reveal source in Finder”) selects the workspace note or the owning board file. Both capture the card/board/revision context, recheck the current authorized file reference, and reuse the existing editor or Finder action. A locked or unavailable source disables editing with a reason; a readable locked file can still be revealed. `CrowStore.refreshLocks()` re-reads the development provider at dispatch so a lock acquired while the menu was open blocks the editor. `leaderEditTarget` rejects stale revisions and vanished tasks; `leaderSourceFile` rejects a missing or unreadable file before Finder is invoked.

Every board opened through a card, `k`, a wiki link, board history or the default board is added to the **Open boards** list in the sidebar. The list and active board are persisted in the workspace JSON as stable file-path references (`OpenBoardRef`), so workspace cards and vault-linked boards both survive relaunch; vault boards reload on demand. The list survives view switches and provides explicit `×` close controls; closing the current board falls back to the last remaining board or the workspace. On first launch after this change the list is seeded from the existing default board; after that, closing a board prevents it from reopening automatically.

The Obsidian app is another context-filtered adapter: `obsidianAppURL(cardID:)` resolves the owning vault (a connected vault or an enclosing `.obsidian` directory) and builds `obsidian://open?vault=<vault name>&file=<relative note path>`. The row is omitted when the card is outside a vault or Obsidian cannot handle the URL. For a board task it opens the owning board. Under Apps, `e` opens the card in the default editor; `o` is reserved for Obsidian. Root `e` is the task/note editor described above.

## T3 Code draft ingress

The supported non-submitting entry point is T3 Code's prompt link: `t3code://new?prompt=…&repo=owner/name`. T3 creates an unsent draft, never a run. The link accepts at most 8,000 UTF-16 units; it has no attachment parameter and no project-id parameter, so Crow targets a project by repository identity only. Crow reads the project list from `~/Library/Application Support/Crow/t3-projects.json` or `CROW_T3_PROJECTS_PATH`; entries without `owner/name` are shown unavailable. T3 displays its own confirmation before replacing a different non-empty draft.

The File payload is therefore unavailable, while Text, Link and Full rendered text can be inserted as draft text. Crow does not offer a Crow card link because the app has no registered URL scheme; a workspace source-file link and, when available, a source URL or Obsidian location are offered by the existing authorized resolver. `T3ProjectCatalog` is the supported configuration seam for the first release; dynamically enumerating T3 projects would require a public T3 API that is not present.
