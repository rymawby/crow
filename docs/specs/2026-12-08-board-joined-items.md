# Feature: Joined items on board cards

Status: implemented 8 December 2026; native board-width and interaction checks belong to the parent's integrated QA pass.

Date: 2026-12-08

Related: [Leader Key agent sessions](2026-12-02-leader-key-agent-sessions.md)

## Problem and outcome

A card should show its pending context directly on the board so the user can see what they already joined before opening an agent session.

## Scope and constraints

Use the existing session, card and join models. Keep Markdown source writes behind explicit Save and the existing revision and lock checks. This contract supersedes the related session spec where behavior differs.

## Behavior and acceptance criteria

- On workspace and explicitly opened Obsidian Kanban board cards, show a compact Joined row with the display names of pending prompts and files in join order. Distinguish prompts from files without relying on color. Hide the row for empty stacks.
- Fit the row within normal board card widths. If names exceed the available space, indicate overflow with a count and expose the full ordered list through accessible text and a tooltip or equivalent detail affordance.
- Resolve each row using the same card or task identity as Join and Open agent session. Two tasks that target the same note follow the existing join-target semantics, while unrelated tasks and cards stay independent. Opening a board as a workspace document uses its own document joins.
- Refresh on join, remove, clear, successful consumption and T3 restore. Include duplicate joins, preserve order across relaunch and keep a restored batch ahead of newer items. Session-only references and consumed items awaiting restore are excluded.
- Reuse workspace state. Adding or drawing the row requires no note or board-file writes and no migration.

## Design and decisions

The native Prism design handoff was retired with the native app ([ADR 032](../adr/032-retire-native-macos-app.md)); preserve the existing terminal-appropriate Prism styling in the Go implementation for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Test visible and accessible row contents on workspace, plain-task and wiki-linked-task cards using temporary files. Exercise join, overflow, persistence, Clear and consumption/restore at board widths. Verify neighboring cards and source bytes.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Implementation and evidence are recorded below; native verification remains with the parent's integrated QA.

## Implementation and evidence

### Red

[`Tests/CrowCoreTests/JoinedRowTests.swift`](../../Tests/CrowCoreTests/JoinedRowTests.swift) was
written before the implementation. `swift test` failed to compile with
`cannot find 'JoinedRowPresentation' in scope`, recording the missing row model.

### Green

- [`Sources/CrowCore/JoinedRowPresentation.swift`](../../Sources/CrowCore/JoinedRowPresentation.swift)
  keeps join order, distinguishes prompts from files, hides empty stacks, estimates what fits in a
  board card width, reports `+N` for hidden entries and builds one accessible/tooltip summary from
  the complete stack. Tests cover order, duplicate joins, overflow, relaunch round-tripping, restore
  ordering, join/remove/clear/consume refresh, and independence of a board document's joins from two
  task joins.
- [`Sources/CrowApp/JoinedRowView.swift`](../../Sources/CrowApp/JoinedRowView.swift) renders the row
  with a quote or document symbol per item kind, a visible overflow count, and the full ordered list
  in the tooltip and accessibility label.
- [`Sources/CrowApp/CrowApp.swift`](../../Sources/CrowApp/CrowApp.swift) draws the row on workspace
  cards (`cardID` joins) and on opened Obsidian Kanban task cards (`cardID` + task `itemID` joins),
  matching Join and Open agent session identity. The row is a pure view over persisted workspace
  state and performs no note or board-file writes.

### Commands and results

- `swift test --filter JoinedRowTests` — 7 tests, 0 failures.
- `swift test` — 228 tests, 0 failures.
- `scripts/build-app.sh` — produced `build/Crow.app`.

### Not verified in this worktree

Native visual checks at actual board/card widths, accessibility inspection, tooltip presentation and
click-through of join, remove, Clear, successful consumption and T3 restore were not exercised here;
the parent's integrated native QA owns them. Refresh after those mutations is covered at the
workspace-model level, not by a native render.

