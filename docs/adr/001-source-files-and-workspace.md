# 001 — Separate source files and workspace state

Status: accepted; recorded 2026-12-01.

## Context

Users aggregate independent Markdown documents and need persistent presentation state without rewriting their notes during ordinary workspace organization.

## Decision

Each selected file is one aggregate workspace card. Keep file references, membership IDs, workflow placement, filters, ordering, default board and vault references in local workspace JSON. Keep document content in its original file. Removing workspace membership does not delete the file.

## Consequences

Workspace placement can differ from document metadata. Workspace storage and bookmark recovery need compatibility and migration tests. Aggregation never means physically merging files.
