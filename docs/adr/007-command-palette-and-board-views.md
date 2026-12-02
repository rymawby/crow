# 006 — Command palette, standalone recents and board views

Status: accepted; recorded 2026-12-02.

## Context

The command palette searches four different destination types and can mutate standalone Obsidian boards. Recents must span files that were never added to aggregate workspace membership, survive relaunch, and remain recoverable when files move. Standalone saved views also need to outlive the Recent Boards retention limit.

## Decision

- Build palette rows from typed candidates in `CrowCore` (`PaletteCandidate`, `PaletteSearch`, `PaletteCatalog`). Ranking, duplicate-name detail, enabled-row selection and empty-query command order are domain rules, not view code.
- Keep command dispatch in the app because commands call existing Crow operations with their own draft, lock and revision checks. A palette action re-resolves its target and rejects stale destinations.
- Store Recent Boards and standalone saved views in workspace JSON as bookmarks plus paths. Recent storage deduplicates by resolved path, caps at 20 and moves reopened boards to the top. A standalone view owns its own board reference so removing a recent entry cannot break it.
- Load boards opened outside aggregate membership through the existing linked-card/membership path. Aggregate membership is unchanged. Linked boards are reread on every open so palette and Recents do not show a stale projection.
- Discover standalone boards from connected vault indexes, individual memberships and Recent Boards. Only top-level `kanban-plugin: board` or `basic` frontmatter qualifies. Discovery runs asynchronously and publishes incrementally.
- Keep transient standalone filters in memory, keyed by resolved board path, until the app quits. Saved standalone views persist their text but never write the board file.
- Board creation uses the upstream zero-column template and exclusive creation for new targets. Replacing an existing target requires a native Replace confirmation and a revision-checked coordinated write.

## Consequences

The palette can open files Crow has never imported, so linked read/write paths must retain bookmark and security-scope handling. Discovery reads all indexed Markdown paths on demand and may be incomplete while vault indexing runs; the palette shows progress and remains usable. Standalone filters do not survive relaunch by design. Saved views can become unavailable with their board and expose Locate… recovery instead of silently disappearing.
