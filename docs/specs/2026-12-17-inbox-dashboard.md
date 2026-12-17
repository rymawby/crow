# Feature: Inbox dashboard

Status: implemented and verified in a macOS ARM64 terminal fixture

Date: 2026-12-17

Related: [Inbox board jump](2026-12-15-terminal-inbox-board-jump.md), [persistent agent sessions](2026-12-17-neovim-agent-inbox-notes.md)

## Problem and outcome

From the Crow Terminal Inbox, see which cards have agents running, find sessions that need attention or recently completed, and return to recently opened boards.

## Scope and constraints

- The Active Inbox shows three additional sections below captures: **Working**, **Needs attention**, and **Recent boards**. The Filed tab continues to show capture history. The board jump still offers search.
- Use existing Crow session and recent-board records. Opening the dashboard requires no Markdown writes or provider launches.

## Behavior and acceptance criteria

- Working shows live agents reporting work and live agents without an activity signal, with distinct status labels. Needs attention shows sessions waiting for input, errors, interruptions, conflicts and completions from the last 24 hours. Editor-only sessions are included for unresolved conflicts. A session appears in at most one activity section.
- Activity updates while the Inbox is open, including when another Crow client starts the first agent for that workspace. If the connection drops, the dashboard clears stale activity and picks up a replacement host. When a selected session moves between sections, focus follows its session identity.
- Arrows and hjkl navigate captures, sessions and recent boards. Enter on a session opens its existing panes and history without restarting a process. Enter on a recent board uses the normal board-opening flow and reports unavailable files in the Inbox.
- Recent boards use the existing persisted most-recent-first order. Capture actions operate on capture rows only.

## Design and decisions

Completion recency is based on the agent activity timestamp. The [card boards amendment](2026-12-18-inbox-dashboard-card-boards.md) replaces the original compact rows with separate responsive card grids.

## Test plan

- Exercise status transitions, completion expiry, selection retention, board navigation and returning to the same background session with temporary files and an isolated workspace.
- Verify the terminal at normal and narrow sizes.

## Evidence and remaining work

- The first dashboard test failed on the missing Working section before implementation.
- The terminal suite passed with `go test -p 1 ./... -count=1`. The existing embedded Neovim session-switch test failed once during a parallel run, then passed three focused reruns and the serial suite. `go vet ./...` passed.
- A real 120×30 and 32×14 PTY exercised waiting, working and completed states, focus retention, UI relaunch with the provider still running, reattachment without a second launch, and opening a recent board. Tests use real Neovim and a fixture provider. Live provider behavior and Linux remain unverified for this feature.
- Separate Crow clients in 120×30 PTYs cover agent discovery, host loss and reconnection without a manual reload. A passive polling test checks that a state file created after startup does not launch a host or provider.
