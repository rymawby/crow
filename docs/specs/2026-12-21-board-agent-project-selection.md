# Feature: Board-determined project for new agent intake

Status: in progress

Date: 2026-12-21

Related: [Agent-led card intake](2026-12-21-agent-led-card-session-intake.md), [persistent sessions and project folders](2026-12-17-neovim-agent-inbox-notes.md), [ADR 027](../adr/027-persistent-session-host-and-inbox-notes.md), [ADR 034](../adr/034-provisional-intake-and-completion.md), [product spec](../../SPEC.md).

## Problem and outcome

When a user starts work with **New card with agent**, the active board determines the project and provider working directory before the session starts. The provider must work in the project checkout rather than assuming that the Obsidian vault folder containing the board is a repository. The linked note should retain the board's project so reopening the session uses the same project mapping.

## Scope and constraints

- In scope: board project resolution for new conversational agent intake, mapping errors, durable project propagation to the session and created card note, conflict and cancellation behavior, tests and documentation.
- Out of scope: automatically discovering repositories by name, guessing a project from a board title or unrelated cards, changing other existing agent-session flows, or changing provider permissions.
- Existing project mapping `project-folders.json` continues to map a known project name to a working directory. Board source files are independent, and must never be rewritten merely to start a session. Note and board writes remain revision-checked and lock-aware. Existing sessions retain their recorded working directories.

## Behavior and acceptance criteria

- Given an open standalone board with a nonempty `project` field in its own front matter and a valid existing mapping in `project-folders.json`, when the user starts **New card with agent**, the provider launches in that project's mapped directory and receives the project identity. The initial natural-language request remains intact and is delivered once.
- The created card note carries the same `project` field and `agent_session` identity. The session host, card creation journal and guarded creation must preserve that identity across retry and association; a project mismatch fails closed rather than recording or launching against another project.
- A named project with a missing or invalid mapping must not silently run in the vault folder or another repository. Preserve the request, display an actionable error and allow retry after the mapping is corrected. Cancellation starts no provider and writes no card or note.
- If the board has no project metadata, retain current behavior of using the board's containing folder with no invented project; this is a compatibility fallback, not an assertion that it is a repository. A malformed or invalid project field must not be silently interpreted as an absent project and must fail closed.
- Re-read the board and resolve its project on submission, not merely when the prompt was opened. If the board changes during composition, do not use stale project context; preserve input and ask the user to retry after review. Once a provider starts, do not silently change its working directory or project; existing sessions and unrelated notes remain untouched.
- Verify board/project identity in intake operations before note creation; do not let a caller override the project from another board or a stale launch environment. Do not overwrite unrelated front matter or externally made changes.

## Design and decisions

Use the board's explicit `project` front matter as the existing durable board-to-project association, and the existing machine-local `project-folders.json` for the checkout. This is a conservative implementation assumption: when no association exists, preserve the current no-project fallback. Do not infer a project from a matching board filename, project catalog or task title. This extends [ADR 034](../adr/034-provisional-intake-and-completion.md), whose board-folder default remains only for boards without a project.

## Test plan

- Red tests before implementation for mapped project launch, missing/invalid mapping, stale board revision and project propagation through the real host/CLI/journal to created note; verify no provider or card on rejected input.
- Fixtures: isolated `t.TempDir` boards, project folders and workspace; set `CROW_WORKSPACE_PATH`, `CROW_PROJECT_FOLDERS_PATH` and session root to temporary paths. Never use real notes.
- Run focused and full Go tests, race checks, vet and build. Exercise the terminal in a real PTY at normal and narrow sizes using a fake provider and a disposable board/project folder; verify launch working directory and resulting note metadata. Report actual-provider and platform limitations.

## Evidence and remaining work

No implementation or verification claimed yet.
