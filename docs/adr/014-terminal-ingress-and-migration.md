# 014 — Portable terminal ingress, capture receipts and native migration

Date: 2026-12-14

Status: accepted; the macOS SwiftUI-free AppKit URL shim described below was removed by [ADR 033](033-retire-native-macos-app.md) on 2026-12-18. Portable ingress, the Linux desktop entry and migration decisions remain in force.

Related: [013 — Terminal workspace, drafts and cooperative coordination](013-terminal-workspace-and-coordination.md), [010 — URL capture, Inbox, column automations and Linkage](010-url-capture-inbox-automations.md), [011 — Alfred capture, staged text and durable attachments](011-alfred-capture-and-attachments.md).

## Context

Captures must arrive while the terminal UI is closed, from Alfred, an OS URL handler, or another script. The native Swift workspace remains a read-only migration source. The portable runtime must preserve the existing `crow://add-card`, staged Alfred hand-off, Inbox, Linkage UUID and attachment contracts without making the native JSON writable terminal state.

## Decision

- The portable `crow` CLI owns ingress. `capture`, `capture-url` and `handle-url` do not start Bubble Tea and work with the TUI closed.
- One terminal workspace JSON is the durable destination. A load-modify-save cycle runs while holding the existing per-workspace `flock`, so cooperating CLI and TUI processes cannot overwrite each other. The UI keeps its revision-checked save for interactive edits.
- `crow://add-card` parsing, staged-manifest validation and durable attachment import live in `internal/capture`; the CLI, TUI and ingress service share them.
- Request IDs and staged-token receipts persist in the workspace. Incomplete captures are stored as pending records with their supplied values; they create no Inbox row until a title (and capture folder when needed) exists. Interrupted reservations remain visible and releasable.
- Native Crow workspaces and Linkage stores are imported only from an explicit path. The source file is never written. A copied native workspace maps paths, IDs, Inbox records, receipts, Linkage UUIDs, loops and hotkeys; bookmark-only or missing records are reported instead of being dropped silently.
- Staging and attachment roots are shared, app-owned directories. `CROW_CAPTURE_STAGING` and `CROW_CAPTURE_ATTACHMENTS` override them. A staged token directory is removed only after a successful commit or a resolved duplicate.
- OS routing stays at the edge. A SwiftUI-free AppKit shim forwards `crow://` and `linkage://` to `crow handle-url`; a Linux desktop entry does the same. Registration is never automatic.
- Workspace filing and Obsidian filing share `internal/filing`. A board write is revision-guarded and is rolled back if the Inbox record cannot be saved. Filing never deletes a source note or attachment.

## Consequences

- Portable processes serialize through one lock; a non-cooperating writer can still win the final race, and the terminal reports a conflict instead of overwriting.
- Foundation security-scoped bookmarks cannot be resolved by the portable runtime itself; stored paths are used and unresolved bookmark records stay visible. Linkage global hotkeys, frontmost-app capture plugins and clipboard actions remain native-only in this decision; [ADR 015](015-portable-linkage-actions-and-adapters.md) supersedes that part with portable actions and explicit platform adapters.
- Post-commit automation dispatch, saved filters and embedded agent sessions remain separate tracks; this decision does not claim those behaviors for the portable ingress.
- Installed applications must choose the shim/desktop handler explicitly. Development does not register URL schemes or modify production preferences.
