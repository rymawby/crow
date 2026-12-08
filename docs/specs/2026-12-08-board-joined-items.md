# Feature: Joined items on board cards

Status: draft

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

Reuse the [Prism handoff](../../exports/crow-macos-design/README.md) for visual changes. Verify existing persisted workspaces with fixture copies.

## Test plan

Test visible and accessible row contents on workspace, plain-task and wiki-linked-task cards using temporary files. Exercise join, overflow, persistence, Clear and consumption/restore at board widths. Verify neighboring cards and source bytes.

Start test-first and record the observed failure before implementing. Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH` and staging directory for every native scenario.

## Evidence and remaining work

Acceptance criteria are specified. Implementation and verification are pending.
