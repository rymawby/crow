# Feature: Full-fidelity terminal rendering for persistent Neovim and agent sessions

Status: implemented and verified on macOS ARM64 (nvim 0.12.5, host LazyVim
configuration exercised; limitations recorded below)

Date: 2026-12-17

Related: [Product spec](../../../SPEC.md), [terminal Crow](2026-12-14-terminal-crow.md),
[persistent sessions and Inbox notes](2026-12-17-neovim-agent-inbox-notes.md),
[ADR 016](../adr/016-portable-agent-pty-hosting.md),
[ADR 023](../adr/023-embedded-nvim-editor-and-cursor-split.md),
[ADR 027](../adr/027-persistent-session-host-and-inbox-notes.md).

## Problem and outcome

The terminal session host already runs real Neovim and provider PTYs in a
capable virtual terminal, but Crow's rendered frame throws that fidelity away.
`sanitize`/`frame` strip every ANSI sequence from session lines, the pane and
cursor helpers assume plain text, and mouse input is never forwarded. A user
editing with their configured Neovim (for example LazyVim) sees syntax colours,
highlights, backgrounds and cursor shape lost inside Crow, and cannot use the
mouse even when their editor enables mouse reporting.

The outcome is that full-screen Neovim and the Neovim + agent split render the
same colours, attributes, explicit backgrounds, visible styled content and
cursor as a normal terminal, remain faithful after resize and reconnect, and
forward mouse input to a pane whose child enabled mouse reporting, without
weakening the existing session lifecycle, file-safety boundaries or sanitizing
of untrusted Markdown/application text.

## Scope and constraints

- In scope:
  - Preserve SGR foreground/background/underline colours, bold/faint/italic/
    underline/reverse/strike attributes, explicit cell backgrounds (including
    background-painted blank cells), and safe OSC 8 hyperlinks from the session
    emulator through the host snapshot, Crow frame, full-screen editor and
    agent split (wide and stacked layouts).
  - Render the focused pane's cursor using the outer terminal's real cursor at
    the pane cell, preserving shape (block/bar/underline), blink setting and
    visibility (hidden cursor draws nothing; inactive pane draws no cursor), so
    the cell's own glyph and styles remain intact.
  - Enable and forward mouse press/release/drag/wheel with modifiers and
    coordinates relative to the correct pane while a child terminal has mouse
    reporting enabled; switch pane focus on a mouse press in the other pane;
    disable outer mouse capture when neither live pane requested it.
  - Resize Neovim and agent PTYs to the exact rendered pane cell dimensions in
    full-screen, wide split and stacked split, including when header/status
    lines change; preserve styles/background after resize.
  - Keep live session rendering, cursor and mouse mode intact across TUI
    detach/relaunch reconnect through the persistent session host.
  - Preserve existing keyboard input, bracketed paste semantics (wrap pasted
    text when the focused child enabled bracketed paste), session resets,
    history, conflict handling and host lifetimes.
  - Supersede the earlier ANSI-stripping and mouse-out-of-scope statements in
    the 2026-12-17 persistent-session and 2026-12-16 embedded-split specs.
- Out of scope:
  - Reimplementing a full terminal emulator in the UI layer; the host's
    `vt.SafeEmulator` remains the parser and snapshot source.
  - Pixel-graphics protocols, sixel/kitty images, audio/notification OSC,
    clipboard OSC, or arbitrary cursor colour configuration beyond cursor
    shape/blink/visibility/position.
  - Changing provider sandboxing, note ownership, save semantics, or session
    lifecycle rules.
- Existing behavior and compatibility:
  - Existing board/Inbox/palette/detail rendering continues to sanitize
    untrusted Markdown-derived text; only emulator-generated session cell
    lines and trusted Prism pane bands skip plain-text stripping, and pane
    lines still pass an allowlist sanitizer that keeps only SGR/OSC 8.
  - Existing session host protocol remains compatible by additive optional
    fields/requests; old sessions still decode.
  - The legacy isolated-draft agent panel remains functional; session focus is
    on the persistent session modes (`editor-full` and `split`).
- Source files, permissions, privacy and destructive-action constraints:
  - No new files are written by rendering/mouse/resize behavior. Tests use
    temporary notes, vaults and `CROW_WORKSPACE_PATH`/`CROW_SESSION_ROOT`
    fixtures only; real notes and real Neovim config are never modified.
  - Mouse/input only reaches the live child of the selected session pane.
  - Sanitization strips non-SGR/OSC-8 escape sequences, C0/C1 controls and bidi
    controls from session pane lines.

## Behavior and acceptance criteria

- Given a live session pane whose child emits coloured text and background
  cells, when Crow renders full-screen Neovim or the agent split, then the
  rendered cells preserve the child's foreground, background and attributes
  (including blank cells painted with background) and pane bands align with
  pane columns; the content remains free of disallowed control sequences.
- Given a live focused session pane whose emulator cursor is visible, when Crow
  renders, then the outer terminal cursor is shown at the pane cell with the
  child's shape/blink and the pane's cell content/style is not overwritten;
  hidden cursor or unfocused pane shows no cursor in that pane.
- Given a child enables mouse reporting and Crow is in session mode supporting
  mouse, when the user clicks, drags, releases or wheels in a pane, then Crow
  enables the outer terminal mouse mode and forwards the equivalent mouse
  event with pane-local coordinates and modifiers to that child; clicking the
  other pane focuses it and forwards there. If no live child enabled mouse
  reporting, Crow does not capture the mouse.
- Given the terminal window is resized in full-screen, wide split or narrow
  stacked split, when Crow renders, then both PTYs and emulators are resized to
  the exact pane columns/rows attached to the frame, with styles/background
  preserved and the cursor mapped to its new screen cell.
- Given a running session is detached and Crow is relaunched, when the user
  reattaches the session, then styling/background, cursor and mouse readiness
  are restored from the still-live host without restarting the editor/agent.
- Given bracketed paste and the focused child has enabled bracketed paste, when
  the user pastes, then the child receives bracketed-paste wrapped content;
  when the child has not enabled it, content is sent raw.

## Design and decisions

- Host `agents.Terminal` renders snapshot lines through the emulator's cell
  screen (`Draw` into a screen buffer) so explicit OSC 10/11 default
  foreground/background colours apply to cells without their own SGR colours.
  Its input loop also rewrites `CSI 2 J` (erase display) to save-cursor, home,
  `CSI 0 J`, restore-cursor so background-colour erase preserves the current
  SGR background across Neovim's full-screen redraw (the emulator's raw ED 2
  clear resets cells to default background; observed with LazyVim/tokyonight).
  Extend the terminal to expose cursor shape/blink state, track mouse-reporting
  modes via emulator mode callbacks, and send mouse and paste input through the
  emulator's mode-aware input path.
- Session protocol adds additive cursor shape/blink and mouse-active snapshot
  fields plus `mouse` and `paste` requests. The host validates/encodes mouse
  event types into SGR/X10 according to the child emulator's active mode and
  writes them to the child PTY. Mouse/paste never alter note files.
- The UI layout computes exact pane origins, columns and rows from the frame
  header count and available body height; the same layout drives rendering,
  resize requests, cursor placement and mouse hit-testing. Wide split bands
  use the same separator width as pane rows.
- Crow's renderer uses ANSI-aware width/truncate/pad operations on session
  lines and keeps session body styles in `frame`. Pane lines pass a
  style-preserving sanitizer (SGR/OSC 8 allowlist). The focused cursor is set
  through Bubble Tea's `View.Cursor` (hardware cursor) with shape/blink from
  the host snapshot; the legacy glyph overlay is left for the legacy panel.
- Bubble Tea `View.MouseMode` is cell-motion while in an interactive session
  with mouse-active live pane(s). Mouse messages are translated to host
  requests; press in the unfocused split pane requests focus first, and drag/
  release stay captured to the pressed pane.
- Pastes in session mode go through the host `paste` operation so bracketed
  paste follows the child terminal mode.

## Test plan

- Red tests to write first:
  - UI session tests: full-screen ANSI/background preservation, split
    independent styles and aligned bands, cursor position/shape/hidden via
    `View.Cursor`, mouse mode and click/drag/release/wheel forwarding/focus,
    exact resize dimensions across modes and reconnect fidelity.
  - Host session tests: styled snapshot lines/cursor shape, mouse request
    encoding gated by child modes, bracketed paste request.
  - Agents tests: emulator render styles, cursor state, mouse-enabled tracking,
    mode-aware mouse/paste sends.
  - Real-PTY integration with the compiled `crow` binary and real configured
    Neovim: colours/background/cursor/mouse/resize/reconnect, full-screen and
    split, using isolated `CROW_WORKSPACE_PATH`/temp notes.
  - Display sanitizer tests: SGR/OSC 8 preserved, other ESC/control/bidi
    stripped.
- Fixture data and isolation: `t.TempDir` notes/boards/vaults, isolated
  `CROW_WORKSPACE_PATH`, `CROW_SESSION_ROOT`, temp Neovim config for hermetic
  tests; an opt-in run against the host's existing Neovim configuration with a
  disposable note records manual evidence.
- Regression checks: full `go test ./...`, race for touched packages, existing
  real-PTY session lifecycle tests, `gofmt`, `go vet`.

## Evidence and remaining work

### Red-first evidence (observed 2026-12-17)

Tests were added before implementation and failed for the intended reasons:

- `go test ./internal/ui -run 'TestSession(FullScreen|Split|Layout)'` failed to
  build because the host snapshot lacked the mouse-active and cursor
  shape/blink fields (`EditorMouse`, `AgentMouse` undefined).
- `go test ./internal/display -run TestSanitizeStyled` failed to build
  (`SanitizeStyledLine` undefined).
- `go test ./internal/agents -run 'TestTerminalRenderPreserves|TestTerminalTracksMouse|TestTerminalSendPaste'`
  failed to build (`CursorState`, `MouseEnabled`, `SendMouse`, `SendPaste`
  undefined); `go test ./internal/sessions -run 'TestSnapshotPreserves|TestMouseRequest|TestPasteUses'`
  failed to build (`Cursor.Shape`, `EditorMouse`, `MouseInput`, `Request.Mouse`
  undefined).
- `go test ./cmd/crow -run TestRealNeovimFullScreenSessionFidelityInARealPTY`
  compiled and failed at the rendering assertion before the UI fix:
  `cell 4,9 fg = 0,0,0, want 208,224,240` and `bg = 0,0,0, want 16,32,48`,
  with no `#ff9900` line-number colour present: the real Neovim styles were
  stripped from Crow's frame.

### Green verification (observed 2026-12-17, macOS ARM64, Go 1.26, nvim 0.12.5)

```text
cd tui
gofmt -l .                         # no output
go vet ./...                       # pass
go test ./... -count=1             # all packages pass
go test -race ./internal/ui ./internal/sessions ./internal/agents ./internal/display -count=1   # pass
go test ./cmd/crow -run 'TestRealNeovim(FullScreenSessionFidelity|AgentSplitFidelity)' -count=1 -v  # pass
CROW_TEST_REAL_NVIM_CONFIG=1 go test ./cmd/crow -run TestRealConfiguredNeovimSessionFidelityInARealPTY -count=1 -v  # pass
```

New behavior coverage (temporary notes/boards/workspaces or `t.TempDir`
fixtures only; no real notes written):

- `internal/ui/session_fidelity_test.go`: full-screen styled cells, bold and
  background-painted blank cells, full-width exact pane layout including status
  header, detach/relaunch reconnect preserving styles/cursor; split independent
  editor/agent styles and background-painted cells, aligned split separator and
  agent band, focus-dependent hardware cursor position/shape/blink and hidden
  cursor suppression; outer mouse mode gated by child mouse modes, click focus
  switch and SGR press/motion/release/wheel encoding, header-click ignore;
  wide/narrow exact PTY resize dimensions and frame line count.
- `internal/sessions/fidelity_test.go`: snapshot styled lines/background and
  cursor shape/blink; mouse request encoding with modifiers/motion/release/wheel
  gated by child modes (disabled child writes nothing); bracketed paste follows
  child mode and raw paste when disabled.
- `internal/agents/fidelity_test.go`: emulator render preserves truecolor SGR,
  background spaces and cursor state/hidden; explicit OSC 11 default background
  is applied to unstyled cells; EL/ED 2 background erase keeps the current SGR
  background (including split ED 2 sequences); mouse mode tracking and
  X10/SGR-mode-aware mouse encoding; bracketed/raw paste sends.
- Real configured Neovim initially exposed an emulator gap after the first UI
  pass: Neovim's full redraw sets Normal background, sends `CSI H`, `CSI 2 J`
  and relies on background-color erase for trailing cells; the emulator's ED 2
  dropped that background, leaving LazyVim paragraph lines with default
  trailing cells. The `backgroundEraseRewriter` fix above was verified with
  `TestTerminalRenderEraseDisplayKeepsCurrentBackground` and repeated
  configured-Neovim runs (right-edge background `34,36,54` on the token line).
- `internal/display/styled_test.go`: SGR and safe OSC 8 preserved while OSC 52,
  CSI erase, BEL, NUL and bidi controls are stripped.
- `cmd/crow/session_fidelity_pty_test.go`:
  `TestPTYEnvironmentIsolatesFixturesFromAmbientColorSettings` pins the fixture
  environment: colored PTY runs strip ambient `NO_COLOR`/`CLICOLOR*` and set
  `TERM=xterm-256color`, `COLORTERM=truecolor`; NO_COLOR fixtures set
  `NO_COLOR=1` without `COLORTERM`. macOS PTY harness drives the built
  `crow` binary with outer terminal emulation:
  - Isolated-config real Neovim full-screen: exact `#d0e0f0` on `#102030` body
    cells, `#102030` background to the right edge, `#ff9900` line numbers,
    steady bar cursor, mouse click moves Neovim/Crow cursor to clicked cell,
    resize to 100x26 reports `100:18` from Neovim's `vim.o.columns/lines` with
    styles/background/cursor intact, unsaved edit remains on screen (not disk)
    and survives detach/relaunch with styles/cursor.
  - Isolated-config real Neovim + fake colored agent split: editor and agent
    cells retain independent truecolor foreground/background at wide split
    origins (agent x=63), click in the editor pane switches focus and moves the
    bar cursor, resize to 100x24 reports `50:16` from Neovim (one header row is
    the board status message) with both panes styled and resized, relaunch
    reconnect keeps both panes' colors and does not restart the agent.
- Real configured Neovim (host `~/.config/nvim`, LazyVim/tokyonight with host
  plugins, disposable note/board/workspace, `COLORTERM=truecolor`,
  `TERM=xterm-256color`, temporary `XDG_STATE_HOME`; run with
  `CROW_TEST_REAL_NVIM_CONFIG=1`):
  - Observed log: `body fg=200,211,245 bg=34,36,54 right-bg=34,36,54 colours=9
    cursor-style=0 blink=false pos=6,7` (tokyonight `#c8d3f5` on `#222436`
    across the full pane width, nine distinct foreground colours).
  - Mouse click reached cell `10,9`; the clicked line kept `fg=200,211,245`
    and switched to CursorLine `bg=47,51,77` with right edge `47,51,77`.
  - Resize to 100x26 kept the clicked line colors and right-edge background;
    cursor stayed visible. Detach/relaunch reconnect kept the same styling and
    cursor.

### Follow-up verification fixes (observed 2026-12-17)

Independent verification ran under an ambient noninteractive environment with
`NO_COLOR=1` and `TERM=dumb`:

- Reproduced red before the fix: `NO_COLOR=1 go test ./cmd/crow -run 'TestRealNeovim(FullScreenSessionFidelity|AgentSplitFidelity)'`
  failed with `cell 4,9 fg = 0,0,0, want 208,224,240` / `bg = 0,0,0` and
  `cell 63,7 fg = 0,0,0, want 30,200,60`; the configured-Neovim opt-in failed
  `configured Neovim did not paint full-row background` showing Neovim's
  attribute-only output (raw escapes in the diagnostic). Root cause: the
  colored PTY helpers inherited the verifier's `NO_COLOR=1`, so both Crow's
  color profile and child Neovim suppressed color. The helpers now explicitly
  filter controlled variables (`TERM`, `COLORTERM`, `NO_COLOR`, `CLICOLOR*`)
  and set them per fixture; `TestPTYEnvironmentIsolatesFixturesFromAmbientColorSettings`
  covers this. This is test-fixture isolation, not a weakening of color
  assertions; a user who intentionally sets `NO_COLOR=1` still makes Neovim
  suppress its own color.
- Reproduced red for the intermittent lost first character after reconnect:
  added `TestStaleSessionPollDoesNotOverwriteNewerPaneFocus`, which failed with
  `stale session poll reverted pane focus to "agent"` before the fix. Root
  cause: an asynchronous snapshot poll started before a local focus request
  could return after it and overwrite the newer `Focus: AGENT` snapshot with
  the old `Focus: EDITOR` state; the first key of `again\r` could then be sent
  to the editor (insert mode) while the rest reached the agent (`gain`). The
  UI now versions snapshots on every local request and ignores poll responses
  from an older version (`Model.sessionSnapshotVersion`), scheduling the next
  poll instead.
- Resize PTY assertions were synchronized through the isolated Neovim config's
  `VimResized` ruler marker (`RZ100x18`, `RZ50x16`) and an exact resized agent
  origin (`x=53`), so the test waits for Crow's redrawn frame after the PTY
  size file changes instead of accepting a pre-resize frame.

Final verification after these fixes (macOS ARM64, nvim 0.12.5):

```text
NO_COLOR=1 TERM=dumb go test ./... -count=1                                  # all packages pass
env -i PATH="$PATH" HOME="$HOME" TERM=dumb NO_COLOR=1 go test ./cmd/crow -run 'TestRealNeovim(FullScreenSessionFidelity|AgentSplitFidelity)' -count=5  # pass
env -i PATH="$PATH" HOME="$HOME" TERM=dumb NO_COLOR=1 CROW_TEST_REAL_NVIM_CONFIG=1 go test ./cmd/crow -run '^TestRealConfiguredNeovimSessionFidelityInARealPTY$' -count=2 -v  # pass
go test ./... -count=1                                                        # all packages pass
go test -race ./internal/ui ./internal/sessions ./internal/agents ./internal/display -count=1  # pass
```

### Limitations and remaining work

- Outer-terminal colour capability is respected through Bubble Tea/x-ansi's
  profile detection. With `TERM=xterm-256color` and no `COLORTERM=truecolor`,
  24-bit child colours are quantised to the 256-colour palette by the outer
  renderer (observed `#d0e0f0`/`#102030` becoming 215,215,255/0,0,95) rather
  than dropped; truecolor-capable terminal environments preserve exact values.
- Cursor shape (block/bar/underline), blink, visibility and pane cell position
  are preserved. Cursor colour (OSC 12) is not propagated. Explicit child OSC
  10/11 terminal default foreground/background colours are applied to cells
  without their own SGR colours; when the child sets no explicit default, such
  cells use the outer terminal's default. Graphical protocols (sixel/kitty
  images, APC passthrough) and unsupported mouse encodings (urxvt, SGR-pixel,
  UTF-8) remain out of scope.
- Outer mouse capture uses cell-motion mode: click, release, drag and wheel are
  forwarded, while hover-only motion (child mode 1003 without a button) is not
  captured. Neovim default/host-configured mouse reporting and fake-agent
  fixture events were exercised; live authenticated Codex/OpenCode mouse
  behavior was not.
- Real PTY integration covers wide split and full-screen resize; the stacked
  narrow split layout is covered by UI behavior tests with exact PTY resize
  records rather than a separate real-Neovim PTY run.
- The legacy isolated-draft agent panel remains ANSI-stripped and glyph-cursor
  based; only persistent session full-screen/split modes use this pipeline.
  Wide-grapheme cursor placement depends on both emulators' grapheme width
  handling and was not separately exercised with a wide-character fixture.
