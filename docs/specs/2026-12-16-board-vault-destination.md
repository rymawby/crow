# Feature: Choose a vault destination for new boards

Status: implemented; interactive terminal verification pending

Date: 2026-12-16

Related: [Command palette](2026-12-02-command-palette.md), [terminal Crow](2026-12-14-terminal-crow.md), [ADR 007](../adr/007-command-palette-and-board-views.md).

## Problem and outcome

A relative board filename currently resolves against Crow's process directory. New boards should instead be created in the connected Obsidian vault, with a vault and folder choice when appropriate.

## Scope and constraints

Only new terminal board creation changes. Existing boards are not moved or rewritten. No relative filename may resolve against the process directory. Do not follow symlink folders outside a vault or overwrite existing files without the existing confirmation.

## Behavior and acceptance criteria

When one vault is connected, choose its destination; when multiple are connected, present vault choices followed by their folders. Include the vault root. No connected vault produces actionable guidance to connect one. The user enters a filename; cancellation makes no changes. Validate the destination remains inside the selected vault and recheck it before creation. Open a successfully created marked board and preserve existing collision safeguards.

## Design and decisions

Vault and folder selections precede filename entry; never infer a destination from the working directory. The existing new-board template and guarded replacement remain in use.

## Test plan

Use disposable vaults and isolated workspaces. Test one/multiple/no vaults, folder selection, cancellation, collisions and path escape, and exercise the keyboard flow in a real terminal at normal and narrow widths.

## Evidence and remaining work

The initial `TestNewBoardDefaultsToConnectedVault` failed because the old path prompt opened directly. After implementation, `go test ./... -count=1`, the focused board creation tests, and `go vet ./...` passed. Disposable workspace tests cover one and multiple vaults, nested folder choice, path traversal rejection, no-vault guidance, symlink exclusion, and existing-file confirmation. A separate interactive terminal pass at normal and narrow widths remains outstanding. Previously created boards are not moved automatically.
