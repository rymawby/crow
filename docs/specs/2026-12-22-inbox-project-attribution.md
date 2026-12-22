# Feature: Inbox project attribution

Status: implemented and verified with macOS terminal fixtures

Date: 2026-12-22

Related: [Product spec §§5, 13 and 16](../../SPEC.md), [Inbox dashboard](2026-12-17-inbox-dashboard.md), [Inbox dashboard card boards](2026-12-18-inbox-dashboard-card-boards.md), [agent-led card intake](2026-12-21-agent-led-card-session-intake.md), [architecture](../ARCHITECTURE.md)

## Problem and outcome

People scanning the Inbox need to know which project a ticket belongs to. Existing session cards show a stored project only when one is present, although a board-launched session can also retain its originating board. Older tickets may have no project in their note. Captures and session cards are separate kinds of Inbox item; captures do not currently display a linked note's project.

## Scope and constraints

- Show reliable project or board context in Active Inbox capture and agent-session cards, including existing records, without requiring migration or edits to each note. Show the same context in capture detail where applicable.
- This is display attribution only. Do not change the note, board, workspace, session records, project-folder selection, agent working directory, filtering or workflow. Do not use an inferred value as an explicit project elsewhere.
- Source Markdown remains authoritative. Only read the linked note and recorded originating board available to that item, within existing authorization boundaries; do not scan vaults, guess from titles, folders or tags, or attach another item with a matching title. An origin board is launch history, not necessarily current membership. Never use a stale board line ID as a durable link.
- This is a narrow Inbox display amendment to SPEC.md §§5 and 13: absent note metadata remains unassigned as a project; a board's explicit project may be displayed as attributed context, not persisted or treated as note metadata. A board name is not a project.
- No changes to Inbox filing, capture ingestion, board movement, host/provider lifecycle or recent-board cards.

## Behavior and acceptance criteria

- For an agent session or linked capture, use the linked note's non-empty valid string `project` first, displayed as `Project: <name>`. If absent, and the item has an unambiguous recorded originating board with a readable valid non-empty string `project`, display `Board project: <name>`. This is attribution, not an assignment. An explicit note project wins even when different from the board project.
- If neither project is available but a recorded originating board is known, display `Board: <board name>` rather than labelling its name a project. Derive its readable name from the recorded path, including when the board is unavailable. If no origin board is known, display `No project`. A capture with no known originating board must not borrow the current/recent board or a copy destination. A session's `BoardPath` is origin context. A note's `agent_board` field is untrusted history, never a path grant: it may be used only when a recorded board is absent and the named path exactly matches an explicitly authorized workspace board path; otherwise fail closed to `No project` without reading the named path. Conflicting board references are not guessed: prefer the session's recorded origin and do not read or use a different board's project.
- A session's stored project can be a historical snapshot; it must not override a currently readable explicit note project or stand in for a removed note project. For legacy sessions whose note cannot be read, do not present a stale stored project as current; fall back to board context or `No project`.
- Missing, unreadable, malformed or invalid note/board metadata must not crash, block navigation or fabricate a project. A blank, null, non-string, duplicate or malformed `project` is not an explicit project. Do not silently use a different matching note or board. Pending capture recovery remains usable.
- Project/board context is visibly labelled and remains legible without color. Provenance comes before the value (`Project:` for a note project, `Board project:` for an inferred board project, `Board:` for a board name) so truncation cannot make an inferred board project look like a note project. Prioritize it so it is not routinely truncated behind provider, capture timestamp or other metadata; clamp safely to terminal cell width and preserve selection, status, focus, activation, scrolling and section layout. At narrow widths truncation may occur without wrapping into adjacent cards.
- Capture detail presents the same resolved project/board context as its tile. Session reattachment and capture detail actions continue to work. Changes to note or board metadata become visible during normal observation/refresh without restarting Crow; when read failure occurs, do not keep presenting stale information as current.
- Rendering or refreshing must not launch providers, mutate source files or synchronously read multiple sources on the UI goroutine or cause uncontrolled repeated filesystem reads on each tick. Attribution refresh runs off the UI goroutine, coalesces in-flight work, loads newly observed sources only, and bounds periodic full re-reads to a minimum interval while explicit refresh/detail opens remain immediate. Keep the UI responsive with many items; use existing observation/refresh patterns and bounded work.

## Design and decisions

The user's agreed precedence is explicit note project, explicit originating-board project (with provenance), then board name, otherwise no project. Display labels distinguish inferred context from a note's own project: `Project:` and `Board project:` put the provenance before the value so narrow truncation preserves the distinction. Existing saved host projects and board line keys are not authoritative project associations. A note's `agent_board` is untrusted history and may only resolve through a recorded or workspace-authorized board path, never as an independent read grant. Where capture and session records do not contain a trustworthy board association, only the note project is available; no backfill is implied.

## Test plan

- Test first: write focused failing behavior tests for note project precedence, missing-project board attribution, board-name and no-project fallbacks, capture tile and detail, legacy session snapshots, conflicting origins, metadata changes, malformed/duplicate/non-string metadata, unreadable/missing sources and no unrelated reads/writes. Observe the failures before implementation.
- Use only disposable Markdown notes, boards and vaults under temporary directories, with an isolated `CROW_WORKSPACE_PATH` and session root. Verify source bytes and workspace/session state remain unchanged by display and refresh.
- Test normal and narrow widths, Unicode, truncation, `NO_COLOR`, focus, navigation, status and reattachment regression. Exercise the actual terminal in a real PTY with temporary fixtures at normal and narrow widths, resize, and inspect Active capture, Working/Needs attention and capture detail paths. Report anything blocked instead of treating unit tests as interactive proof.
- Run focused tests, `cd tui && go test ./... -count=1`, `go vet ./...` and a build; measure or explicitly state limits of responsiveness evidence with representative multiple-item fixtures.

## Evidence and remaining work

- DeepSeek v4.1 Flash implemented this in a dedicated worktree; initial focused behavior tests were observed failing before implementation. Review prompted additional red/green coverage for untrusted board paths, visible attribution provenance and asynchronous bounded refresh.
- The full `go test ./... -count=1`, `go test -race ./... -count=1`, `go vet ./...`, and `go build ./...` passed on macOS using disposable fixtures.
- Real-PTY tests exercised the compiled terminal at 120×30 and 32×14 with resize, keyboard navigation, capture detail, changed note and board metadata, `NO_COLOR`, and a fake Pi provider through the actual host for waiting, working and completed sessions. The session scenario requires Neovim. Live external providers and Linux were not exercised.
- Read-count tests establish a five-second minimum interval for periodic full attribution refreshes and off-UI-thread batch reads. A timed large-fixture responsiveness benchmark was not performed; opening capture detail still reads one attribution source synchronously.
