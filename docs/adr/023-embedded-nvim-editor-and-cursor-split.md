# 023 — Embedded Neovim editor and cursor-visible terminal split

Status: accepted; recorded 2026-12-16. Extends ADR 016 (PTY host) without
changing the provider boundary, staging or recovery model.

## Context

The terminal agent panel showed a read-only, ANSI-stripped draft pane beside an
ANSI-stripped provider terminal. The draft was edited only through an external
`$VISUAL`/`$EDITOR` round trip, and neither pane showed a cursor, so the
"interactive" terminal gave no typing position and the two panes were
indistinguishable by focus.

## Decision

Embed Neovim as a second `agents.Terminal` in the agent panel. It is the user's
own editor, so it is launched unsandboxed (like the external editor and the
script shell), resolves `nvim` from `PATH`, inherits the user environment, and
loads the host's existing Neovim configuration — no `--clean`, no `-u NONE`.
It opens `<staging>/edit.md`, a Crow-owned draft copy, and never receives the
original note path. It starts explicitly with `ctrl+e`, matching the script
shell's `ctrl+t`, so no process is spawned as a hidden side effect.

The editor file is separate from the provider's `<staging>/draft.md`. The
provider edits `draft.md`; Neovim edits `edit.md`; Crow keeps `runtime.draft`
as the merge result of both. Neovim's `:w` is polled on the agent tick and
merged with `agents.Merge` using the previous editor snapshot as the base, the
new `edit.md` as the proposed text and `runtime.draft` as the current text, so
a provider merge and a Neovim edit never overwrite each other and overlapping
regions become visible conflicts. Only `ctrl+s` reaches `safeio.Save` with the
captured revision and lock check.

Focus is the existing two-value `agentFocus`. The editor value means "embedded
Neovim when live, otherwise the plain draft fallback". Crow's `ctrl+` chords
stay global and are intercepted before focus routing; while Neovim owns focus,
all other keys — including Escape, Enter and Tab — forward to Neovim, so Tab
keeps its normal editor meaning (completion, indentation). `ctrl+g` toggles
focus back to the terminal; from the terminal or the plain draft fallback, Tab
still moves focus into the editor. The active pane header uses the Prism
active-lane style, and a visible cursor block is overlaid at the
`vt.SafeEmulator` cursor position on the focused pane, rendered through Lip
Gloss `Width`/`MaxWidth` so the styled cell does not disturb column alignment.
`CursorHidden` is respected so a phantom cursor is never drawn.

## Consequences

- Neovim availability is a separate probe (`AgentEditorExecutable`) from the
  provider probe, so a provider fixture does not force a real editor. When
  Neovim is missing, the panel falls back to the existing read-only draft pane
  plus the external editor, with a status note.
- Before the editor process is stopped — on `ctrl+e` toggle-off, session or
  provider switch, restart, removal or quit — Crow forces a `:w` of the exact
  Crow draft buffer, requires its per-flush acknowledgment, and merges and
  persists the result into the durable draft, so an unwritten Neovim buffer is
  never silently killed. If the acknowledgment, poll or durable persistence is
  unconfirmed, the operation fails closed: the original runtime and editor stay
  reachable in `agentRuntimes` and the agent panel, the user is told why, and
  state changes (save, switch, removal, quit) do not proceed. An exited or
  crashed editor is also not treated as a confirmed flush; `ctrl+e` restarts it
  on the Crow draft. Detaching the panel keeps it live, and its edits are polled
  and persisted through the durable draft sidecar so they survive relaunch
  without starting a provider. Removal flushes before mutating workspace/board
  state and aborts when the flush fails.
- A provider merge that changes the draft is written back into the editor file
  and reloaded (`:e!`) once the turn finishes, so the editor is not left on a
  stale base. `ctrl+s` flushes the editor first and remains the only write.
- This legacy panel's panes remain ANSI-stripped in the Crow frame (colour is
  not reproduced; the cursor and focus highlight are the visual cues). The
  persistent session host's full-screen editor and agent split supersede this
  rendering limit with full styling, hardware cursor and mouse forwarding; see
  [ADR 028](028-terminal-session-rendering-fidelity.md). Crow's reserved
  `ctrl+` chords are not forwarded to Neovim, so a few editor chords (for
  example `ctrl+v` visual block) are unavailable inside the embedded editor;
  their equivalents remain reachable through `:` commands and non-ctrl keys.
- Red/green behavior tests and the real-nvim PTY check are recorded in the
  [feature spec](../specs/2026-12-16-embedded-nvim-agent-split.md).
