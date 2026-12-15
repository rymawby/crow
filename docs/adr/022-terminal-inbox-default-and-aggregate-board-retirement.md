# ADR 022 · Inbox default, aggregate board retirement and standalone board width

Status: accepted

Date: 2026-12-15

Supersedes the terminal startup and navigation interpretation in [ADR 013](013-terminal-workspace-and-coordination.md) and [ADR 021](021-inbox-kanban-transfer-destinations.md) where they imply the fixed aggregate workflow board remains the terminal home or normal view. ADR 013's workspace schema/coordination and ADR 021's open/recent transfer destinations remain valid.

## Context

The terminal Crow implementation mapped the native aggregate workspace (`All work` with fixed Triage/Backlog/Work/Done/Archive columns) into a default screen. The user's correction identifies this as an unwanted synthetic status board: the terminal's real surfaces are Inbox captures and explicitly opened standalone Obsidian Kanban boards. In addition, the board renderer capped visible columns using the five fixed workflow lanes and capped columns at 44 cells, leaving wide marked boards stuck with five sparse columns.

Removing the screen outright would break legacy workspace JSON, headless filing/automation compatibility and domain behavior that still depends on workspace memberships and placements. The correction therefore retires the aggregate board from public runtime navigation while retaining it as a compatibility/domain surface.

## Decision

1. The terminal starts in Inbox unless an explicit marked Kanban board path or a valid resumable `currentBoardPath` applies. Unavailable or unmarked resumable board state falls back to Inbox with a visible notice.
2. Backing out of or closing the last standalone board returns to Inbox, or to the screen that opened the board when it was another real screen. Root Inbox/Linkage screens never fall back to the aggregate workspace.
3. Normal public keyboard, palette and menu routes do not enter the aggregate fixed board: no view-cycle or view entries, no aggregate saved-filter navigation entries, and Board/action/leader labels return to Inbox or the originating screen. Legacy `ScreenWorkspace`, workspace placement/filter functions, schema fields and headless filing/automation code remain internally available and are not deleted or migrated destructively.
4. Notes and boards stay reachable through ordinary discovery and detail: workspace member notes appear as palette Note results and open in note detail/editor with lock checks; marked boards remain openable explicitly, through palette discovery/open/recent entries, leader Open boards, recent locate/remove and board detail/link paths.
5. Standalone board layout computes visible columns from actual terminal width, a 22-cell readable minimum and 2-cell gaps, capped by the board's own column count. When all columns fit, remaining width (including remainder cells) is distributed across columns rather than capping width at 44. Zero-column and one-column boards are handled safely. Resizing preserves the focused column and visible horizontal window. Lane lines are measured and padded by terminal display cells, handling wide characters without crossing lane or widget boundaries.

## Consequences

- Existing terminal workspaces remain readable and writable; legacy memberships, overrides, saved filters, `lastView`, open/recent boards, drafts, Inbox/Linkage and automation records are preserved. They are simply not projected as the app's home screen.
- Users who want the old aggregate board can still reach note details and boards through discovery, and headless CLI filing continues to maintain workspace memberships for compatibility. The synthetic fixed board is no longer a normal UI destination.
- Wide boards use more of the terminal: 8–10 column boards can show 6–10 columns on sufficiently wide terminals, while narrow terminals keep one readable column and horizontal navigation.
- Tests must distinguish public runtime routes from retained internal/domain compatibility. Public startup/escape/close/palette tests assert Inbox/board behavior; legacy domain tests may exercise the internal workspace model explicitly.
- The detailed behavior contract and evidence live in the [feature spec](../specs/2026-12-15-terminal-inbox-default-and-board-layout.md).
