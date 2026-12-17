# 028 — Full-fidelity terminal session rendering and pane input forwarding

Status: accepted; recorded 2026-12-17. Extends ADR 016/023/027 without changing
session lifetimes, staging or file-safety boundaries.

## Context

The persistent session host already renders real Neovim and provider PTYs
through `vt.SafeEmulator`, which preserves SGR styles and explicit backgrounds.
Crow's UI then stripped ANSI from every session line, overwrote a cursor rune by
rune, ignored child mouse modes and sized panes smaller than the frame. A user
with their configured Neovim (LazyVim) lost syntax colours, highlights,
backgrounds and cursor shape, and could not use mouse reporting that the editor
had enabled. The earlier specs listed ANSI colour fidelity and mouse as out of
scope; that limitation is now superseded for persistent session modes.

## Decision

Keep `vt.SafeEmulator` as the single terminal parser in the session host and
carry its rendered styled lines through an allowlist sanitizer (SGR and OSC 8
only) into ANSI-aware width fitting and the frame. Render from emulator cells
with explicit OSC 10/11 default colours applied to unstyled cells, and rewrite
ED 2 (`CSI 2 J`) into save/home/ED 0/restore inside the read stream so
background-colour erase preserves the active SGR background across Neovim's
full-screen redraw. Crow's own Markdown-derived text keeps the existing
control-stripping sanitizer. Session body lines are not plain-text stripped;
pane bands and the split separator use the same column geometry as pane rows.

Expose the child cursor's shape and blink state in snapshots and draw it through
Bubble Tea's hardware cursor (`View.Cursor`) at the active pane cell instead of
overlaying a glyph into the cell. Hidden cursors and unfocused panes draw no
cursor; the cell's content and styles remain untouched.

Track child mouse-reporting modes (X10, normal, highlight, button-event, any)
in `agents.Terminal` through emulator mode callbacks. The session protocol adds
`mouse` and `paste` requests and per-pane mouse-active snapshot fields. Crow
enables outer cell-motion mouse capture only when a visible live pane requested
mouse reporting, maps pointer coordinates to pane-local cells, switches split
focus on press in the other pane, captures drag/release to the pressed pane and
lets the host encode X10/SGR events according to the child emulator's active
mode. Paste goes through the host emulator so bracketed paste markers follow
the focused child's mode.

The layout function computes exact pane origins, columns and rows from the frame
header count (including status messages) and body height. The same geometry is
used for rendering, PTY resize requests, cursor placement and mouse hit-testing
in full-screen, wide split and stacked split layouts. Snapshots therefore retain
style, cursor and mouse state when a TUI reconnects to a still-live host.
Snapshot polling is versioned against local session requests so a late poll
started before a focus/resize/input request cannot overwrite the newer pane
focus or send a following keystroke to the wrong pane.

## Consequences

- Styled terminal cells, explicit backgrounds (including background-painted
  blanks), attributes, safe hyperlinks and cursor shape/visibility survive
  full-screen, split, resize and detach/relaunch reconnect.
- Mouse click/drag/release/wheel and modifiers reach children that enable mouse
  reporting; children that do not enable it keep local terminal selection
  because Crow does not capture the mouse. Unsupported emulator encodings
  (urxvt/SGR-pixel/UTF-8 mouse) and outer hover motion remain limitations.
- Rendering fidelity is bounded by the outer terminal's colour capability as
  detected by Bubble Tea/x-ansi (for example `COLORTERM=truecolor`); on a
  256-colour outer profile, 24-bit child colours are quantised by the outer
  renderer rather than dropped. Cursor colour configuration and graphical
  protocols remain out of scope.
- The legacy isolated-draft agent panel keeps its existing ANSI-stripped
  rendering; only the persistent session editor/agent panes adopt this
  pipeline.
- Mouse/paste requests never write notes; existing session write, reset,
  conflict and host-lifetime rules are unchanged. Evidence and the real
  configured-Neovim verification are recorded in
  [the feature spec](../specs/2026-12-17-terminal-session-fidelity.md).
