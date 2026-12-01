# 004 — Multiple vaults and wiki resolution

Status: current implementation; recorded 2026-12-01.

## Context

Obsidian links should resolve across user-selected vaults and individually selected files without physically merging notes.

## Decision

Persist vault roots and bookmarks separately from file memberships. Index Markdown paths for lookup, prefer the source vault and treat unresolved duplicate matches as ambiguous. Load linked notes on demand; exclude hidden paths and symlinks from discovery. Refresh the index on user request after path changes.

## Consequences

Adding a vault currently supplies link targets; it does not automatically add its notes to the aggregate workspace. The wider request to mix vaults still requires product/implementation and native verification work. Vault removal never deletes notes. Large indexes and resolution must remain responsive and respect access scopes.
