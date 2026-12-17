# Feature: Inbox dashboard card boards

Status: implemented and verified with macOS terminal fixtures

Date: 2026-12-18

Related: [Inbox dashboard](2026-12-17-inbox-dashboard.md)

## Problem and outcome

Working, Needs attention and Recent boards should read as three boards in the Active Inbox. Each should have its own heading and a grid of cards with the same visual treatment as captured cards.

## Scope and constraints

This is a Crow Terminal presentation change. Reuse Prism card surfaces, selection styling and the Inbox breakpoints. Existing session state, capture actions, board history, Enter behavior and the Filed tab retain their behavior.

## Behavior and acceptance criteria

- Captures, Working, Needs attention and Recent boards each begin a new grid row. The existing Inbox breakpoints give one, two or three cards across. Empty sections show their heading and a short message.
- A session card shows its title and activity status, with a distinct symbol and text for each state. Provider and project appear when known. A recent-board card shows its title and containing folder, in the existing most-recent-first order.
- Selected cards are recognizable without color. Cards with long titles, locations and wide characters fit their cells without wrapping into neighboring cards.
- Left and Right move within a row. Up and Down move between rows and sections, keeping the nearest available column. Scrolling and resizing keep the focused card visible. Session focus follows its identity across live status changes.
- Enter reattaches to the selected session or opens the selected board. The Active and Filed tab shortcuts and existing activation rules continue to work.

## Test plan

Add a failing visual behavior test before changing rendering. Verify multi-column grouping, one-column layout, status and location text, keyboard focus, section boundaries and activation. Run real terminal fixtures at 120×30 and 32×14, inspect the rendered screens, and run the serial Go suite and vet from `tui/` with an isolated environment.

## Evidence and remaining work

- The new grouping test failed with the previous full-width rows and passed with the shared card grid.
- Independent macOS PTY checks rendered the actual terminal binary with an isolated fixture at 120×30, 80×30 and 32×14. They checked Prism surfaces, three-, two- and one-column placement, wide characters, keyboard movement, focus during resize, and opening a recent board. Existing monochrome PTY tests cover session reattachment, live activity transitions and recovery across Crow windows.
- The full serial Go suite passed with `CROW_SESSION_ROOT` and `CROW_WORKSPACE_PATH` unset. `go vet ./...` and `go build ./...` passed. Verification used fixture providers on macOS.
