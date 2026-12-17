# 027 — Detached session host, direct-note Neovim and Inbox-owned notes

Status: accepted; recorded 2026-12-17. Extends ADR 016/023 on terminal hosting.
Supersedes the staging-draft-only constraint for the default interactive editor/agent path;
the legacy isolated-draft implementation remains available for injected test fixtures.

## Context

The terminal app previously hosted agent terminals inside the Bubble Tea model, edited an
isolated staging draft and required explicit Save to write the original note. That cannot keep
Neovim and an agent CLI alive when the TUI closes, cannot restore processes after reconnect, and
makes Neovim and the agent share a proxy draft rather than the card's Markdown work product. The
product brief now requires real persistent Neovim/agent processes, double-leader full-screen
editing, side-by-side split, resettable independent processes, Inbox notes created immediately,
and recoverable moves/copies/link rewrites.

## Decision

Add `internal/sessions`: a detached background host process (`crow host serve`) that owns real
PTY processes through `agents.Terminal` and serves a local Unix socket protocol. The TUI connects
as a client; closing Crow disconnects without stopping the host. Host metadata persists separately
from workspace JSON; on host death sessions are marked interrupted and require explicit fresh
start. Neovim opens the real note with the host user configuration and a short `--listen` socket
used for conflict inspection. The agent runs in the note's project folder from
`project-folders.json` (or the note folder) while keeping provider permission defaults.

Sessions are keyed by canonical note path. The TUI renders host snapshots, forwards input/resize
and exposes configurable pane/board/split keys. Reliable OSC 7501 state reports drive per-session
activity; no report yields a neutral active state.

Inbox captures create a Crow-owned Markdown note immediately (or a visible retryable error item
when creation fails). Moving a Crow-owned note to a board journals and executes a reversible
multi-file transaction: destination write, vault-wide link rewrite with fresh revision checks,
board update, source removal, workspace finalize. Existing vault notes are never moved by a card
move, and copies only add a board task pointing at the original note.

## Consequences

- Sessions survive TUI navigation and relaunch, not host or machine death; unsaved in-memory
  editor buffers cannot be recovered after host death, and this is shown and never claimed.
- Unix sockets live in the system temp directory with short hashed names to respect path limits.
  Host logs/state live in `<workspace dir>/sessions` (or `CROW_SESSION_ROOT`).
- Conflict detection requires a running Neovim with `--listen`; the host compares disk revisions
  and Neovim buffer text through `nvim --server --remote-expr`. Both versions are preserved as
  snapshots before presenting resolution choices.
- The new host does not add sandbox flags that broaden provider approvals; existing legacy adapter
  behavior and tests remain scoped to injected starters.
- Link rewrite limited to configured vaults and supported wiki/Markdown link forms; inaccessible
  roots stop instead of being skipped. Cross-file writes are recoverable through the Inbox pending
  journal rather than claimed atomic.
- Rendering fidelity, hardware cursor shape/visibility, pane-accurate resize/mouse forwarding and
  bracketed paste for session panes are extended by [ADR 028](028-terminal-session-rendering-fidelity.md).
