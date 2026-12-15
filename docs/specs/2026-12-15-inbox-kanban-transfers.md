# Feature: Terminal Inbox card wall and Kanban transfers

Status: implemented in the terminal app and verified with Go behavior tests and real PTY fixtures at wide and narrow widths

Date: 2026-12-15

Related: [Product spec](../../SPEC.md), [Inbox](2026-12-04-inbox.md), [command palette and recents](2026-12-02-command-palette.md), and [ADR 021](../adr/021-inbox-kanban-transfer-destinations.md).

## Problem and outcome

Inbox is a holding area for captures. From its card wall, choose Copy, select an open or recent Kanban board, and pick one of that board's columns. This keeps the Inbox card available while a copy enters the chosen board.

## Scope and constraints

- Terminal Inbox Active and Filed views each use a responsive card wall without workflow columns. Keep newest-first order, pending capture recovery, detail, origin, Linkage and attachment access.
- Reuse the terminal leader popup. The aggregate workspace's fixed workflow and persisted placement remain compatibility surfaces for legacy state, domain tests and CLI filing only; the [Inbox-default and board-layout amendment](2026-12-15-terminal-inbox-default-and-board-layout.md) and [ADR 022](../adr/022-terminal-inbox-default-and-aggregate-board-retirement.md) retire that fixed board from normal terminal startup, keyboard, palette and menu navigation.
- Transfer destinations come exclusively from the workspace's current/open and recent standalone Kanban boards. Vault discovery belongs to the ordinary Open Board command.
- Keep original Markdown, selected files, and durable attachments intact. Use existing authorization, revision and lock checks for every destination write.

## Behavior and acceptance criteria

- Arrow keys and Vim direction keys move focus spatially. At narrow widths the wall becomes a single stack. Enter opens card detail. Space opens the shared bottom-right leader panel. Active/Filed tab switching, Escape and contextual actions remain reachable from the keyboard.
- On an active capture, **Copy to board** and **Move to board** use the same destination chooser. Show the current board first when eligible, then the workspace's open boards in their stored order, then recent boards newest first. Deduplicate by canonical file identity, including when a board appears in both groups.
- A missing, unmarked, inaccessible, or locked destination cannot receive a write. Explain an unavailable selection or empty result and point to Open Board. Include empty and filter-hidden columns of eligible boards in source order. Duplicate headings display their ordinal or occurrence and select the exact column at the reviewed board revision.
- Copy inserts one card at the top of the chosen column, preserving the capture representation used by existing board filing, including source and attachment references. The capture stays Active, no Filed row or Inbox Removed event is created, and Destination Added is eligible only after a committed write. Repeating a confirmed copy to the same destination does not duplicate the task. Copying to a different board or column remains possible.
- Move uses the same board choices and existing filing semantics. A successful move removes the capture from Active, records Filed history, and makes Destination Added and Inbox Removed eligible after commit. Existing terminal workflow-status destinations do not appear in the Inbox transfer chooser.
- Cancel at any stage writes nothing. A board revision or lock change before commit leaves the capture intact and asks the user to choose again or retry. A failed or interrupted transfer retains enough state to report its actual outcome and avoid duplicate writes on retry.

## Design and decisions

Use the same Prism-derived terminal card rendering and leader interaction as other Crow screens. Open and recent boards are the user's destination list. The list adds no new global workflow configuration or independent discovery index. See [ADR 021](../adr/021-inbox-kanban-transfer-destinations.md).

## Test plan

- Observe failing Go behavior tests for the wall and leader, open/recent-only destinations and canonical deduplication, exact duplicate-column copy, retained Active state, repeat-safe copy, and move history.
- Cover empty recents, cancel, newly unavailable/locked/changed destinations, partial failure, and event boundaries. Verify reopened fixtures preserve capture metadata and unchanged source bytes.
- Use disposable workspace and Markdown files for terminal checks at wide and narrow sizes. Record visible layout, keyboard navigation, both transfer paths and the written destination bytes.

## Evidence and remaining work

### Observed evidence (2026-12-15)

- Red/green: new Go behavior tests were added first for the filing layer (`internal/filing/copy_test.go`) and the terminal UI (`internal/ui/inbox_transfer_test.go`) and observed failing before implementation (missing copy/reconciliation APIs and metadata, then the chooser/card-wall assertions). The final `cd tui && go test ./... -count=1`, `go vet ./...`, and `go test -race ./internal/filing ./internal/ui ./internal/host -count=1` passed. One unrelated live-agent PTY test flaked once while packages ran in parallel and passed on immediate rerun and the following full-suite run.
- Behavior coverage: responsive spatial card wall and shared Space leader; Active/Filed and pending capture recovery; open/recent-only destination ordering, canonical symlink deduplication, empty and unavailable destinations pointing to Open Board; exact duplicate-column/empty/filter-hidden column selection; copy representation including body, source link, attachment reference and origin; copy retaining Active state, no Filed history/Inbox Removed, repeat-safe copy across relaunch, and copy to another column; move removing Active and recording Filed history; cancel, stale board revision, late advisory lock, and event boundaries (copy Added only; move Added plus Inbox Removed only after commit); journaled pending copy/move recovery and uncommitted retry without duplicate board writes; existing note bytes preserved when copying a note-backed capture.
- Real PTY fixtures: `cd tui && go test ./cmd/crow -run TestInboxKanbanTransfersInARealPTYAtWideAndNarrowWidths -v` drove the compiled terminal binary against disposable workspaces and Markdown files at 120×30 and 32×14. It observed the card wall with two cards side by side at wide width and as a single stack at narrow width, the bottom-right leader (`Copy to board`, `Move to board`, `Esc close`), the shared Current/Recent chooser and column chooser, copy writing the exact source/attachment/origin task at the top of `Done`, repeat copy reporting `Already copied` without rewriting the board, move inserting at the top of `To do` and recording `Board · To do` Filed history, and unchanged attachment and unrelated-board bytes after reopening the workspace JSON.
- Limits: OS-level permission denial was not exercised interactively; missing, unmarked, locked and unreadable candidates are covered by fixture/read-error tests. Interrupted transfers were verified by constructing journaled workspace/board states and workspace CAS failure rather than killing a process mid-write. This slice changes the Go terminal app only; the SwiftUI native Inbox, live Alfred hand-off, OS URL routing, VoiceOver and reduced-motion checks were not exercised, no production workspace or notes were used, and no commits, pushes, installs or PRs were made.

Independent verification exercised the card wall and transfer shortcuts at 120×30 and 32×14 on Linux ARM64 and AMD64. Regression tests reproduced an ambiguous interrupted move being treated as filed and an observer redispatching a committed copy. Crow now keeps a pending transfer for review when the board matches neither known revision, and the observer recognizes a copy receipt only for its exact item and revision.
