# Feature: Automation bindings by column name

Status: implemented

Date: 2026-12-18

Related: [Column automations](2026-12-04-column-automations.md), [linked-note automation](2026-12-17-linked-note-column-automation.md).

## Problem and outcome

Adding cards shifts later headings' line numbers. A board automation must follow its uniquely named column without manual rebinding when unrelated lines change.

## Scope and constraints

Use the board path and exact configured heading name as identity for automation rules in the Go terminal runtime. Preserve existing board files and rules. Existing named rules must continue working without edits. A legacy rule without a name cannot safely infer identity after its selector moves; require explicit binding. Duplicate headings remain valid board content but are ambiguous automation targets and must not execute. Do not modify real notes in tests.

## Behavior and acceptance criteria

- Given one matching heading on the configured board, added, edited and removed events match that heading even after preceding lines, cards or columns shift its line number, including external changes and reruns.
- A missing or renamed heading, duplicate matching headings, inaccessible board or unidentifiable legacy binding pauses the rule with actionable feedback and never targets another column. Unrelated rules remain eligible.
- Rule configuration and acknowledgment remain intact; no automatic rule-file writes are needed. Existing workspace and Inbox rules remain unchanged.
- Same-name columns on different boards are distinct. New bindings record the name; do not require a numeric line identifier for identity.

## Design and decisions

Column names are unique identifiers only within one board. A new rule uses `column: 'board:/absolute/path/Board.md'` and `columnName: Backlog`. Existing named rules with numeric selectors follow the recorded heading. See [ADR 032](../adr/032-name-based-automation-bindings.md). Crow handles committed in-app changes and observes eligible changes made by an external editor.

## Test plan

Write failing behavior tests before implementation for shifts, multiple event paths, same names across boards, missing names, duplicates, renames and legacy rules. Use temporary vaults and workspaces. Run all Go tests and verify the affected terminal interaction using isolated fixtures. Record any blocked checks.

## Evidence and remaining work

The terminal matching test failed on a shifted unique heading before the implementation. Independent review also reproduced a removal lost during an external edit that shifted its heading. The observation regression now verifies the removal still carries the unique source heading. Fixture tests cover legacy and canonical selectors, heading ambiguity, separate boards, dispatch and rerun, and the rule assignment and review flows.
