# 002 — Safe coordinated Markdown writes

Status: accepted; recorded 2026-12-01.

## Context

Notes can change outside Crow while a draft or board operation is in progress. Unchecked writes could destroy those changes.

## Decision

Use coordinated file access and compare the expected SHA-256 content revision within the write before atomic replacement. Preserve drafts on conflict, check lock state and retain the appropriate security scope. Preserve unrelated source content and line endings. Board operations are explicit user actions; they modify the board file, not referenced notes.

## Consequences

A stale operation must fail visibly rather than overwrite newer content. Test conflict races, locks, encoding and file preservation using disposable fixtures. A successful core test alone does not establish native conflict UX.
