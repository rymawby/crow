# ADR 021 · Use open and recent Kanban boards for Inbox transfers

Status: accepted

Date: 2026-12-15

## Context

The fixed workflow in the original Crow spec classifies imported files in the aggregate workspace. Terminal Inbox filing currently exposes that workflow alongside Kanban destinations. The Inbox needs a card wall whose actions target the actual boards the user works with.

## Decision

Terminal Inbox Copy and Move use the workspace's current, open and recent standalone Kanban boards as destination candidates, deduplicated by canonical identity. A chosen column is bound to the reviewed board revision. Existing aggregate workspace workflow data and headless filing compatibility are retained.

Copy keeps the capture active and commits a destination card. Move uses the existing Filed history transition. Both reuse guarded destination writes and emit the events for state actually committed. Repeated copy confirmation to the same source and destination must be safe across relaunch.

## Consequences

A board outside these lists becomes eligible after it is opened. Inbox transfers do not require a synthetic status or a vault-wide scan. Existing workflow placements and saved filters need no migration. The detailed keyboard, integrity and verification contract lives in the [feature spec](../specs/2026-12-15-inbox-kanban-transfers.md).
