# Feature: Agent board skill, lifecycle metadata and board-level sessions

Status: implemented with macOS terminal domain and PTY verification; authenticated providers and a dedicated palette PTY remain unverified

Date: 2026-12-18

Related: [Product spec](../../SPEC.md), [New Card](2026-12-03-add-kanban-card.md),
[agent sessions](2026-12-02-leader-key-agent-sessions.md),
[persistent Neovim/agent sessions and Inbox notes](2026-12-17-neovim-agent-inbox-notes.md),
[linked-note front matter safety](2026-12-17-linked-note-column-automation.md), and
[safe Markdown writes](../adr/002-safe-markdown-writes.md).

## Problem and outcome

An agent launched by Crow needs durable, actionable knowledge of the board workflow, not just a
note path. It must be able to report progress on the card's supporting Markdown note, identify the
board task that launched the session, and create another linked card in the intended Kanban board.
A user must also be able to start a new agent session at board level and have Crow create the card
and supporting note before the provider starts.

## Scope and constraints

- In scope: a versioned agent skill in the repository; launch-time board/card/session context;
  agent lifecycle metadata; safe headless card creation and status commands; leader and command
  palette entry points for a board-level new agent session; collision, cancellation and write
  failure behavior.
- Out of scope: autonomous status inference, a production lock/lease provider, remote boards,
  changing existing aggregate workflow semantics, and native SwiftUI agent UI changes.
- Existing behavior and compatibility: `status` remains the established aggregate workflow field
  (`triage`, `backlog`, `work`, `done`, `archive`). Agent lifecycle uses `agent_status` and must
  never overwrite `status` or unrelated metadata. Existing note-path session keys remain stable.
  Board task keys record launch origin but are line-based and are refreshed on later status reports.
- Source files and safety: only explicit board-level session creation or agent CLI commands write
  files. Note creation is exclusive and collision-suffixed. Board writes use the reviewed revision
  and lock checks. A failed board insertion removes only the just-created, still-unchanged note.
  Status updates preserve the body, unrelated front matter and line-ending conventions, recheck
  locks/drafts/live Neovim state, and use revision-checked saves.

## Behavior and acceptance criteria

### Agent skill and launch identity

- Given the Crow repository, an agent can discover the `crow-board` skill under `.agents/skills`.
  The same instructions are embedded into provider launch context, so operation does not depend on
  the user's project containing this repository.
- Given a session opened from a board task, the provider receives the canonical note path, board
  path, originating card key, column identity and stable session key through environment variables
  and an initial context prompt. A non-board session has empty board context rather than a guessed
  board.
- The skill tells the agent to set `agent_status: working` while acting, `input_required` when user
  input is needed, `done` only after the requested work is complete, and `error` with an actionable
  detail after an unrecoverable error. The terminal's OSC activity cues remain independent; Crow
  does not infer or rewrite lifecycle metadata from process output.

### New board-level agent session

- Given an unlocked open board, **Leader → New → Agent session** and **Command Palette → New agent
  session** ask for one title and target the active or first visible column. Zero-column boards use
  the existing Add Column continuation; an all-hidden board uses the existing exact column chooser.
- Given a valid title, Crow exclusively creates a supporting note beside the board and inserts one
  unchecked wiki-linked task at the top of the exact destination column before opening the split
  Neovim/agent session. A filename collision uses ` 2`, ` 3`, and so on without overwriting.
- The new note contains `title`, `origin: board`, `agent_status: input_required`, the launch board,
  card and column keys, session key when known, and creation/update timestamps. It has a readable
  title and initial activity body. Existing workflow `status` is not invented.
- Given cancellation of the title/destination composer or an invalid/empty title, no provider starts
  and no card or note is created. A later project-folder/provider error starts no provider but does
  not delete the already committed card or note.
- Given a stale board revision, lock, or save failure, no provider starts, the board is unchanged,
  and the newly created note is rolled back when it is still unchanged. Existing notes and cards
  remain untouched.
- Given successful creation, the new card is selected when visible and the opened session targets
  the new note even if the active filter hides the card.

### Agent-managed cards and status

- `crow card create --board PATH --column N --title TITLE [--json]` creates the same kind of linked
  note/card without starting a provider. `--column` is a one-based occurrence in current board
  order, including duplicate headings. Board/card flags default from the launch environment where
  applicable.
- `crow card status --status STATUS [--note PATH] [--detail TEXT] [--json]` updates only
  `agent_status`, optional `agent_status_detail`, launch-origin fields supplied by the environment,
  and `agent_updated`. Note, board, card and session flags default from `CROW_CARD_NOTE`,
  `CROW_BOARD_PATH`, `CROW_CARD_KEY`, and `CROW_SESSION_KEY`.
- The only accepted lifecycle values are `input_required`, `working`, `done`, and `error`.
- Given CRLF, custom YAML, an existing workflow `status`, and body text, a status update preserves
  all unrelated bytes and line-ending conventions. Given malformed front matter, a lock, an unsaved
  editor/agent draft, a live modified/conflicted Neovim buffer, or a concurrent disk edit, it fails
  without overwriting either version.

## Design and decisions

The supporting note is the durable monitoring surface; the board task remains a small unchecked
link to it. The stable session key remains `note:<canonical path>`, while `agent_card` records
`board:<canonical board path>#<line id>` at launch. Because board line ids can move, this is an
origin snapshot, not a permanent foreign key; the note link is the durable association and each
status report can refresh the launch fields from its current environment.

The provider receives the skill directly as initial context. The repository copy follows the
standard `.agents/skills/crow-board/SKILL.md` discovery layout and points at the embedded canonical
skill file so the two cannot drift.

## Test plan

- Red tests first: agent note creation/front matter/collision/rollback, status validation and byte
  preservation, provider environment/prompt identity, headless CLI defaults and safety, and
  leader/palette creation followed by session opening.
- Fixtures: `t.TempDir()` boards, notes and workspaces only; no real notes or saved workspace.
  Inject process starters and executable probes so tests do not start real providers.
- Integration: compiled CLI create/status round trips on disposable LF and CRLF boards; conflict,
  lock and modified-Neovim refusal through the existing host boundaries.
- Interactive verification: real PTY with a fake provider and real/fake Neovim as appropriate;
  exercise leader and palette creation, cancellation, duplicate columns, filtered creation and a
  small terminal. Report anything not exercised rather than treating unit tests as native proof.

## Evidence and remaining work

### Test-first and automated evidence (2026-12-18)

- Red runs were observed before implementation: `internal/agentboard` had undefined create/status
  APIs; the session launch test lacked `BoardPath`/`ColumnKey`; both card CLI tests failed with
  `unknown command "card"`; and all three board-level UI tests could not open `new-agent-card`.
  Those targeted tests subsequently passed. No red claim is made for the later PTY-only test.
- `go test ./... -count=1` passed for every terminal package, including existing PTY suites.
  `go vet ./...`, `go build ./...`, and `gofmt -l .` (no output) also passed.
- Domain coverage includes exact duplicate-column insertion, filename collision preservation,
  initial lifecycle/origin metadata, no invented workflow `status`, an injected external board edit
  during creation with note rollback, CRLF/custom-YAML/body preservation, invalid statuses, and an
  injected concurrent note edit. CLI coverage includes launch-environment defaults, JSON identity,
  invalid statuses and board/note locks. UI coverage includes leader and palette entry, filtered
  creation in the second duplicate column, cancellation and stale-board refusal.
- A compiled-binary smoke fixture ran `crow card create --column 2 --json` and then `crow card
  status` using only `CROW_*` defaults. It created the linked card/note in Doing and persisted
  `agent_status: working`, its detail and launch-origin fields. The temporary fixture was removed.

### Real terminal evidence

`TestBoardLevelAgentCreationAndStatusInARealPTY` passed on macOS ARM64 at 82×24 using a disposable
board/workspace, real Neovim and a PATH-installed fake Codex CLI. Through the actual leader path it
created **Track terminal work**, opened the split, exposed the board/card/column/session/skill
environment, and the fake agent successfully ran the compiled `crow card status` command to set
`input_required` with **Ready for a task**. The board retained its existing card and gained the
unchecked wiki link. The session was detached and the UI exited normally.

The first PTY run exposed that `card` was missing from the executable's top-level headless
dispatcher, so the status command opened another TUI and the provider errored. Adding `card` to
`cmd/crow/main.go` fixed it; the same PTY then passed, and the complete suite was rerun green.

### Remaining verification limits

- No authenticated Codex, OpenCode or Claude turn was run; provider arguments/environment and the
  guarded status operation were verified with the fake provider and existing provider suites.
- The leader creation path has real-PTY evidence. Palette creation, duplicate headings, filtering,
  cancellation and stale revisions have model-level evidence but were not separately automated in
  the new PTY. Existing general palette PTYs passed in the full suite.
- No Obsidian plugin round trip or SwiftUI-native UI change was performed. This feature is scoped to
  Crow Terminal. Agent lifecycle metadata is not projected as a new board column or checkbox state.
