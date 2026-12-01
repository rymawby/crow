# 003 — Workspace cards and Obsidian board cards

Status: accepted; recorded 2026-12-01.

## Context

The original aggregate model maps a file to a card; a later product request requires opening an Obsidian Kanban Markdown file as a board with its tasks rendered as cards.

## Decision

Keep both interpretations explicit. The aggregate workspace represents selected files; an opened Markdown Kanban board projects level-two headings and top-level tasks within that one file. Nested tasks remain card content. Columns can share a title, and line-based identities are valid only for a particular revision.

## Consequences

Board edits affect only the owning Markdown file and must validate the revision. Links point to separate files; deleting a board card must not delete a linked target. The later board behavior qualifies earlier v1 exclusions; see SPEC.md amendments.
