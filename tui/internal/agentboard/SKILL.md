---
name: crow-board
description: Manage Crow Kanban cards and their supporting Markdown notes. Use when working in a Crow-launched agent session, reporting agent progress, creating a card in an Obsidian Kanban board, or identifying which board card launched the session.
---

# Crow board work

Crow stores one Obsidian Kanban board as Markdown. Level-two headings are columns and top-level
tasks are cards. A linked card points to a separate Markdown note; the note is the durable work and
monitoring surface. The board and note are independent files. Never merge them, delete a linked
note when removing a card, or rewrite unrelated tasks, front matter, line endings, or externally
made changes.

## Read the launch context

Crow provides these environment variables when the corresponding context exists:

| Variable | Meaning |
| --- | --- |
| `CROW_CARD_NOTE` | Canonical supporting Markdown note for this session |
| `CROW_SESSION_KEY` | Stable session identity, normally `note:<canonical path>` |
| `CROW_CARD_KEY` | Originating card key; for a board task, `board:<board path>#<line id>` |
| `CROW_BOARD_PATH` | Board that launched the session |
| `CROW_COLUMN_KEY` | Exact launching column key in the reviewed board revision |
| `CROW_BOARD_COLUMN` | One-based launching column position in board order |
| `CROW_WORKSPACE_PATH` | Crow terminal workspace used by the CLI |
| `CROW_SESSION_ROOT` | Detached session-host state root |
| `CROW_CLI_PATH` | Current Crow executable; otherwise use `crow` from `PATH` |

Board line IDs can move after edits. Treat `CROW_CARD_KEY` and `agent_card` as the launch-origin
record, not a permanent foreign key. The board's wiki link to `CROW_CARD_NOTE` is the durable
association. Do not attach work to a different task merely because it has the same title.

Use the current board when a request says "this board" or "this Kanban." If the user names another
board, use its explicit authorized path. Never guess from a similar filename; ask when the board or
duplicate column is ambiguous.

## Agent lifecycle is agent-managed

The two agent-facing operations are `crow card status` and `crow card create`. The examples below
use `CROW_CLI_PATH` when Crow supplies it, with `crow` from `PATH` as the fallback.

Use `agent_status`, not `status`. Crow already reserves `status` for aggregate workflow values such
as `backlog`, `work`, and `archive`; changing it can move or warn on unrelated workspace cards.
Board column position and checkbox state are also separate from agent lifecycle.

The only supported `agent_status` values are:

- `input_required` — work cannot proceed without the user. Put the actual question or needed input
  in `agent_status_detail` and in the conversation.
- `working` — the agent is actively carrying out a defined task.
- `done` — the requested work and available verification are complete. Summarize the result and any
  remaining limitation; do not use this merely because the provider became idle.
- `error` — an unrecoverable failure prevented completion. Put the actionable error in
  `agent_status_detail` and in the conversation.

Set `input_required` when opening a session that still needs an initial task. Set `working` when a
task is accepted, `input_required` whenever blocked on the user, `working` again after the answer,
and exactly one terminal state (`done` or `error`) when appropriate. Keep `agent_status_detail`
current. Do not claim a status write succeeded until the command exits successfully.

Set the status with Crow's guarded CLI (flags default from the launch environment):

```sh
CROW="${CROW_CLI_PATH:-crow}"
"$CROW" card status --status working --detail "Implementing the requested change"
"$CROW" card status --status input_required --detail "Which destination column should I use?"
"$CROW" card status --status done --detail "Implemented and verified with the focused tests"
"$CROW" card status --status error --detail "Board save conflict; the external edit was preserved"
```

Use `--note`, `--board`, `--card`, `--column`, or `--session` only when overriding the launch
context intentionally. The command updates `agent_status`, `agent_status_detail`, supplied origin
fields, and `agent_updated`. It preserves ordinary `status`, unrelated YAML, the note body, and
line-ending conventions. A lock, malformed front matter, unsaved editor/agent draft, modified or
conflicted live Neovim buffer, or concurrent disk change fails closed. Resolve the reported conflict
instead of overwriting either version.

A newly created agent note starts with metadata like this:

```yaml
---
title: Investigate launch failure
origin: board
agent_status: input_required
agent_status_detail: Waiting for an initial task.
agent_board: /vault/Delivery.md
agent_card: board:/vault/Delivery.md#8
agent_column: board:/vault/Delivery.md#3
agent_session: note:/vault/Investigate launch failure.md
agent_created: "2026-12-18T12:30:00Z"
agent_updated: "2026-12-18T12:30:00Z"
---
```

`agent_session` is omitted when a headless command creates a card that has no session yet. Paths in
real metadata are literal filesystem paths, not URL-encoded examples.

## Create a linked card safely

Use the CLI instead of editing board Markdown directly:

```sh
CROW="${CROW_CLI_PATH:-crow}"
"$CROW" card create \
  --board "${CROW_BOARD_PATH:?No originating board was supplied}" \
  --column "${CROW_BOARD_COLUMN:-1}" \
  --title "Investigate launch failure" \
  --json
```

`--column` is the one-based column occurrence in current board order, including duplicate headings.
Omit `--board` only when intentionally using `CROW_BOARD_PATH`. The command:

1. Reads the marked Obsidian board and checks its current revision and lock.
2. Creates a collision-free note beside the board (`Title.md`, `Title 2.md`, and so on) with the
   metadata above and a readable Activity section.
3. Inserts one unchecked `[[Note]]` task at the top of the exact column with a revision-checked save.
4. Rolls back only the just-created, still-unchanged note if the board save fails.
5. Returns the note path, board path, card key, column key, and item/column IDs. It does not start a
   provider or claim that a session exists.

After creation, report the note and destination. To work on the new card, open it in Crow rather
than silently rekeying the current session to a different note.

## Working from a board in the Crow UI

- **Leader → New → Agent session** creates a titled linked card/note in the active or first visible
  column and then opens the persistent Neovim + agent split.
- **Command Palette → New agent session** is the same board-targeted flow.
- **Open agent session** on an existing card keeps that card as the target; an unlinked task is
  converted to a supporting note first.

Cancellation, invalid input, a lock, or a failed board write starts no provider. A filter may hide
the new card without preventing the session from targeting its note.
