# Agent-created note cannot open as a normal card

Status: diagnosed and fixed 9 December 2026. One native UI check remains blocked by a
concurrent running instance; see Evidence.

A user created and completed a spec using Crow Agent mode. The resulting Markdown opens in Obsidian and can be opened as a Kanban board in Crow, but opening it as a normal card failed with “The source file is missing or inaccessible.” The affected note is `/Users/rymawby/Projects/Obsidian/rymawby/Credit Card Categorisation.md`; it is referenced from `/Users/rymawby/Projects/Obsidian/rymawby/kanban/rymawby Kanban.md` and `/Users/rymawby/Projects/Obsidian/rymawby/kanban/Pandex.md`. The precise interaction and root cause are not yet established; investigate both board-linked and workspace-card opening and agent-session lifecycle rather than assuming file absence or a particular cause.

Expected: an accessible authorized Markdown note opens as a normal focused card/editor from its references, including after an Agent session, without a spurious missing-file error. Explicit Kanban opening remains available and preserves its separate board semantics. Truly missing, inaccessible, ambiguous or changed files retain accurate recovery and safety behavior. References from multiple boards should resolve correctly without duplicating or modifying the source.

Follow AGENTS.md: read SPEC.md including amendments, architecture and relevant feature specs; reproduce and write a meaningful failing behavior test before the smallest fix. Use disposable notes, boards and isolated `CROW_WORKSPACE_PATH`; never modify the user's notes. Preserve security scopes, lock and revision checks, drafts, unrelated text and line endings. Run relevant tests and build, and exercise the affected native paths with temporary fixtures if possible. Record red/green evidence, diagnosis, verification and any blocked native checks. Update documentation if behavior or architecture requires it.

## Diagnosis

Three defects combined in the reported path. The exact quoted error was
reproduced and fixed.

1. **An atomic save staled a vault-linked note's bookmark.** Crow's
   `saveAgentDraft` wrote with `FileRepository.save`, which uses an atomic
   replace. The note can be a vault-linked card rather than a workspace member;
   its membership bookmark was created when the note was loaded and was not
   renewed after the write. The replacement changed the file identity, so the
   bookmark resolved with `bookmarkDataIsStale == true`. `resolvedSourceURL` in
   `CrowApp.swift` treated any stale bookmark as `LeaderActionError.unavailable`,
   which is exactly “The source file is missing or inaccessible.” A second Agent
   save in the same session was also rejected by the same `!stale` check.
   `refresh()` renews workspace members' bookmarks, but linked cards are not in
   `workspace.files`, so nothing renewed this one. Relaunching produced a fresh
   bookmark, which matches why the note still opened from its boards later.

2. **Reference activation misclassified ordinary notes as boards.** The two
   implicit link paths in `CrowApp.swift` (`openLinkedURL` and the wiki-link
   button in `wikiLine`) used `!KanbanBoard(markdown:).columns.isEmpty` to decide
   whether to open board mode. A specification note with `## Purpose`,
   `## Open questions` and similar headings therefore looked like a board even
   though it has no Obsidian `kanban-plugin` marker. Clicking the note from a
   board opened it in board mode instead of opening the note card/editor. The
   persisted workspace corroborates this: `~/Library/Application Support/Crow/workspace.json`
   (read only, not modified) lists `Credit Card Categorisation.md` in `openBoards`
   with no `cardID`, which is how a vault-linked card is recorded after being
   routed through board mode. The note is not a workspace member, so this entry
   could only come from that implicit route. `KanbanMarker.isBoard` is the
   product rule for a real Obsidian board (`discoverBoards`, Recents, palette).

   Explicit `Space k` intentionally keeps its existing heading-based contract
   (`docs/adr/006-leader-command-registry.md` and
   `2026-12-01-leader-key.md`): a workspace card with level-two headings can be
   opened as a board, and a board task can offer a linked headings file as a
   board target. That behavior is unchanged.

3. **A failed linked-note read became permanent.** `ensureVaultNote` skipped any
   URL already present in `linkedCards`, including the placeholder card created
   after a read failure. Once a note was briefly unreadable, every later
   activation returned the stale error and never retried. A generation change
   also left the URL in `vaultReads`, blocking future loads. Both are fixed: an
   error card may be retried, and `vaultReads` is always cleared before the
   generation check.

The reproduction follows the reported lifecycle: load a vault-only spec, save an
Agent draft through Crow, then use Leader edit or reveal on that same note in the
same session. It threw `LeaderActionError.unavailable` until the bookmark was
renewed.

## Fix

- `renewBookmark(for:cardID:)` rewrites a stale membership bookmark in place,
  preserving the card identity. `resolvedSourceURL` renews a stale bookmark
  whose resolved path still matches the card's authorized URL instead of
  rejecting it. Normal saves (`save`, `saveAgentDraft`) renew the bookmark after
  an atomic write, so later edits in the session continue to work.
  `saveAgentDraft` no longer rejects a stale bookmark whose path still matches;
  the revision check and path match remain the safety boundary.
- `CrowStore.presentsLinkedCardAsBoard(_:)` decides implicit activation from
  `KanbanMarker.isBoard`. `openLinkedURL` and `wikiLine` use it. A real board
  file still opens in board mode; an ordinary note or spec opens as a focused
  card, and `edit: true` still opens its editor.
- `ensureVaultNote` retries a linked note whose previous load failed and clears
  `vaultReads` on every completion, including cancelled generations.
- Lock checks, revision checks, external-edit conflicts and drafts are unchanged.
  Opening and these tests do not change sources.

## Evidence

Fixture-only work: temporary vaults, boards and notes with an isolated
`CROW_WORKSPACE_PATH`; the real note, boards and workspace were read only, never
written.

Red:

- `LeaderCardActionTests.testVaultOnlyNoteLinkedFromTwoBoardsStaysANormalCardAfterAgentSaveAndRelaunch`
  failed after the Agent save with `caught error: "unavailable"` at
  `CrowApp.swift`'s `resolvedSourceURL` (`LeaderActionError.unavailable`) — the
  exact reported message. This is the key reproduction.
- `LeaderCardActionTests.testLinkedPlainNotePresentsAsNormalCardWhileExplicitBoardTargetsRemain`
  failed against the old predicate: a note with `##` headings was reported as a
  board (`XCTAssertFalse` failed) and the explicit target list included
  `Credit Card Categorisation`.
- `LeaderCardActionTests.testFailedLinkedNoteReadCanBeRetriedAfterTheFileReturns`
  failed against the old cache: after the note returned, `linkedCards[note]`
  still had `snapshot == nil`.

Green:

- All three tests above pass after the fix.
- `LeaderCardActionTests.testAtomicExternalReplacementKeepsLinkedNoteRevealableAndEditable`
  atomically replaces a loaded linked note and verifies reveal and edit still
  resolve the same authorized path with source bytes intact.
- `LeaderCardActionTests.testVaultOnlyNoteLinkedFromTwoBoardsStaysANormalCardAfterAgentSaveAndRelaunch`
  writes an Agent draft through the linked note's authorized bookmark, resolves
  edit and reveal again in the same session, relaunches the store from the same
  workspace JSON, and resolves both boards again. Source bytes for both boards
  are unchanged; the note contains exactly the saved Agent text.
- `swift test`: 256 tests, 0 failures (17 in `LeaderCardActionTests`).
- `scripts/build-app.sh`: built `build/Crow.app`.
- Native UI test `CrowLinkedNoteOpenUITests.testBoardReferenceOpensNormalNoteAndExplicitBoardStillWorks`
  was added (import a vault board, open it explicitly, click the spec reference,
  expect the focused card, then re-open it explicitly with `Space k`). Its run
  was blocked: a real Crow instance is running (`/Applications/Crow.app`, started
  earlier), and the launched test instance reported its window as `Disabled`
  because activation went to the already-running same-bundle app. An existing UI
  test (`testCommandPaletteOpensAndRunsViewCommand`) passed in the same session,
  so the runner itself works; the collision is environmental. Run the test in a
  clean session (or with the other instance quit) to record native green.

## Remaining limitations

- The native click-path test is added but not green in this session for the
  environmental reason above.
- A vault-linked card's membership UUID is still generated per load, so Agent
  session history keyed by that UUID does not survive relaunch for vault-only
  notes. This is separate from opening the note and is not changed here.
