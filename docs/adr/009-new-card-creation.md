# 009 — New card creation and missing link targets

Status: accepted; recorded 2026-12-03.

## Context

The New Card feature adds cards to the aggregate workspace and to opened Obsidian Kanban boards. A quick text card may need a backing Markdown note, a Markdown-file card always creates a note, and a saved wiki link may point at a note that does not exist yet. These actions must preserve the distinction between workspace membership and board-file tasks, and must not overwrite existing files or silently resolve ambiguous links.

## Decision

- Aggregate workspace quick text creates a note in the configured capture folder, named from the first line and registered as a new membership in the target workflow column. An existing name takes the first free numeric suffix.
- Aggregate workspace Markdown-file creation uses the same folder. A collision returns the proposed suffixed name to the composer; the user must accept it or revise the title before any file is created.
- Opened Obsidian boards receive a top-level task inserted immediately after the exact destination heading. Quick text stays in the board file. Markdown-file creation creates the note at the owning vault root, or the capture folder for a standalone board outside a vault, and writes a `[[note]]` task.
- Missing wiki links are preserved on save. Explicit link activation creates an empty target at the authorized creation root, creating parent folders and rejecting absolute paths or paths escaping the root through symlinks. Opening the containing card or viewing it passively creates nothing.
- Board writes keep the coordinated revision check and lock check. Note creation uses an exclusive atomic create and never overwrites. If the note is saved but the board or membership update fails, the composer reports the saved path and retries with that same note.

## Consequences

The board model and workspace membership remain separate sources of truth. Retry must not duplicate a note or card, and dismissing a partially completed creation leaves the saved note on disk. Cross-machine sync of capture folders, workspaces and board references remains future work.
