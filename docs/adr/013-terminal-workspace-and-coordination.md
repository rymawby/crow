# 013 — Terminal workspace, drafts and cooperative coordination

Status: accepted; recorded 2026-12-14. The statement that no terminal action starts agent work is superseded by [ADR 016](016-portable-agent-pty-hosting.md).

## Context

Crow needs a cross-platform terminal front end for the daily Markdown workflow while the macOS app remains the native surface. The terminal cannot reuse macOS security-scoped bookmarks, AppKit file panels, Alfred routing or the Swift workspace JSON. Markdown remains the interoperability boundary, so both front ends must agree on projection, workflow and Obsidian Kanban semantics while writing only their own state.

## Decision

Use a standalone Go module under `tui/` with Bubble Tea v2 (`charm.land/bubbletea/v2`, `tea.KeyPressMsg`, `View.AltScreen`). Split observable domain behavior into packages for Markdown projection and board transforms, terminal workspace state, guarded writes, advisory locks and vault link resolution; keep the Bubble Tea model in `internal/ui`. Port the Swift fixture semantics rather than inventing a second parser.

Store terminal state in a versioned JSON schema (`crow.terminal.workspace.v1`) at an OS-specific default path, overridable with `CROW_WORKSPACE_PATH` for isolated fixtures. Refuse an existing file that carries the macOS workspace shape or an unknown schema, visibly and without rewriting it. Persist memberships, placement overrides, global order, last view, open boards, vault paths, the new-card folder and retained draft records. Removing membership deletes only the record; selecting source paths canonicalizes symlinks to avoid duplicate cards, and vault indexing skips hidden directories and symbolic links.

Keep the two projections separate. A workspace membership is one selected Markdown file and one card. An explicitly opened marked board is a line-addressed projection where level-two headings are columns and top-level tasks are cards; item and column IDs are valid only for one source revision. Workspace moves rewrite only workspace JSON. Board moves, block replacements, captures and removals rewrite only that board file and preserve other text, duplicate headings, nested detail lines, settings and line endings.

Edit through an isolated draft. Route `$VISUAL`/`$EDITOR` (default `vi`) as one argv argument, never through a shell. On editor exit, compare the expected SHA-256 revision while holding a per-target advisory `flock` in the system temporary directory, then atomically replace the target and preserve its permissions. On a revision mismatch, keep both versions, record the draft in the workspace, show a conflict view and require explicit reconciliation; a recovery after an external line shift finds the original board card by its captured text rather than a stale line number. Use the existing fixture-only `CROW_LOCK_FIXTURE` shape as an advisory lock source and never infer production locks from note content.

Authorize vault roots by path, index Markdown names on demand, and resolve wiki links with originating-vault precedence, reporting missing and ambiguous targets. Only explicit user actions navigate to linked notes or boards. No terminal action starts automation or agent work.

## Consequences

The terminal stores paths rather than bookmarks and inherits the host filesystem's access model; macOS sandboxed access and bookmark renewal have no terminal equivalent. `flock` coordinates cooperating Crow terminal processes only. A non-cooperating writer that changes a file after the revision check and before the rename can still win; the draft record and conflict view make the loss recoverable but cannot prevent it. Terminal workspace saves hold a workspace-path lock and compare the loaded revision. A stale session receives a restart-and-retry error. Workspace changes are not automatically merged. Files over 5 MB are not loaded, and the terminal omits native-only capture, routing, agent, automation and accessibility surfaces. External observation was added after this record; see the amendment below. Terminal focus is textual and Prism cues degrade under `NO_COLOR`; there are no animations.

Unit and integration tests use temporary Markdown files, temporary workspaces and disposable editors. The terminal suite and PTY checks exercised macOS and Linux ARM64. Plugin round-trip and accessibility checks remain outstanding. See [the terminal feature spec](../specs/2026-12-14-terminal-crow.md).

## Amendment — external observation (2026-12-14)

Crow now observes authorized workspace notes and opened or member Obsidian boards. The UI seeds a baseline synchronously at launch, then a `tea.Cmd` scans off the main goroutine on a 1 s interval (3 s above 100 watched sources). A 300 ms quiet window coalesces bursts; only settled diffs produce Added, Removed or Edited events, and those reuse the durable committed-event claim before any rule runs. The coordinator suppresses instead of guessing when a task title is duplicated, when a removed card's source column ID no longer carries the same heading, or when one column shows an ambiguous removal/addition pair. Task identity for board changes is the current source revision; column matching across revisions uses title plus duplicate-heading occurrence because IDs are source line indices.

Workspace membership additions and removals remain owned by the committed capture and filing paths; notes emit only Edited. A change whose revision already matches the displayed card or open board is treated as this process's own write. A board addition matching a filed Inbox destination item ID is treated as a CLI filing that already dispatched. External workspace changes reload without changing screen, view, Inbox tab or clean selection, and are deferred while an editor draft, agent panel or modal owns the interaction. Destination automation from an external move is deferred while an active source run blocks movement. T3 thread status is polled every five seconds in a command only when a tracked thread exists.

Consequences: there is still no filesystem event subscription, so latency and idle I/O follow the poll period. Numeric rule column bindings can stop matching after a line shift; no rebind UI exists and unsafe removals are suppressed visibly. Ambiguous identities need a future chooser. Board observation is limited to member and opened boards. See [the observation evidence](../handoffs/2026-12-14-terminal-observation-evidence.md).
