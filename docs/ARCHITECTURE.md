# Crow architecture

This describes the implementation observed on 1 December 2026, not a claim that every product acceptance criterion has passed. The product contract is [SPEC.md](../SPEC.md), including its later amendments, plus any newer feature spec. Decisions and tradeoffs are indexed in [adr/README.md](adr/README.md).

## Components

Crow is a macOS 13+ SwiftUI app with AppKit integration and a Swift package (`Package.swift`). `CrowCore` owns document parsing (`Document.swift`, using Yams), workspace state (`Workspace.swift`), Markdown Kanban parsing and transformations (`Kanban.swift`), board marker detection and palette ranking (`BoardDiscovery.swift`, `Palette.swift`, `PaletteCatalog.swift`), cursor navigation, file operations, lock models, vault indexing and wiki-link resolution. `CrowApp.swift` currently contains the `CrowStore`, presentation state, views and AppKit event handling; `CrowTheme.swift` and the exported assets implement the visual direction. Keep domain rules testable outside views; extract cohesive responsibilities when a feature makes the existing app file harder to maintain.

## Data and persistence

The aggregate workspace contains individually selected Markdown files with membership IDs, bookmarks, paths, workflow placement/order, saved filters and a default board reference. `CrowStore` persists workspace JSON in Application Support/Crow by default; `CROW_WORKSPACE_PATH` overrides it for isolated development and tests. File content remains in the original files. Workspace placement does not rewrite the document's status.

Connected vaults have separate stored bookmarks and paths. The vault index discovers Markdown paths, skips hidden items and symlinks, and is used for wiki links; it does not automatically add every note as a workspace card. Resolution gives the originating vault precedence and reports ambiguous targets. Linked notes are loaded on demand; use Refresh vaults after changes to discovered paths. Removing a vault removes its workspace reference, not its files. Mixing all notes or boards from vaults into aggregate membership is not currently implemented; do not describe it as completed.

An explicitly opened Obsidian Kanban board is a separate projection: level-two headings are columns and top-level task lines are cards; indented content belongs to its parent card. IDs in this projection derive from line positions, so transformations must validate against the exact source revision. Duplicate column names are distinct. Board moves, card edits, removals and added columns write the board Markdown after explicit user actions; a linked note is a separate file. A board opened outside aggregate membership is loaded through the linked-card path and does not change workspace membership.

Recent Boards and standalone saved views are stored in workspace JSON beside aggregate filters. Recent entries carry a bookmark and path, deduplicate by resolved path, retain 20 items and are reread on open. Standalone views own an independent board reference and filter text; deleting a recent entry does not remove them. Transient standalone filters live only in `CrowStore` for the session. Board discovery, marker detection, palette ranking and the empty-query command catalog are `CrowCore` rules; command dispatch remains in the app and re-resolves its destination before calling the existing guarded operation.

## File safety and state

`FileRepository` coordinates reads and replacement writes and compares a SHA-256 revision within the coordinated write. It preserves line ending conventions for editor saves. `CrowStore` keeps editor drafts and their baselines, surfaces conflicts, manages bookmarks and checks lock state. Fixture locks are development-only (`CROW_LOCK_FIXTURE`); no live AI or Slack integration exists. Any new write path must keep lock checks, expected revision, security-scope lifetime, failure feedback and draft preservation intact.

Reads and vault indexing are asynchronous, and workspace files are periodically refreshed. UI state such as selection, cursor, board history and animations is held in the app view/store; persistent membership and filters are separate. Avoid expensive filesystem access or whole-board recomputation in rendering and animation paths; benchmark representative boards before and after performance work.

## Verification status and gaps

`swift test` and the release build have passed locally. The command palette, standalone recents/views, board filter, Add Column and Back history have behavior tests and native coverage; Obsidian plugin round-trip verification, VoiceOver/Increase Contrast and native Replace confirmation remain incomplete. The UI suite runs with ad-hoc signing; 18 of 19 tests pass, with one pre-existing drag-and-drop test failing identically on the unmodified baseline. The most recent card editing/deletion changes have not yet been exercised end-to-end in every native path. Multi-vault usage and the requested floating-focus animation/performance still need representative native verification. `README.md` records older checks and instructions; check dates and changes before relying on them. The specification's introductory historical language predates the current implementation.
