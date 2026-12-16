# Handoff · Embedded Neovim agent split + board agent cues (2026-12-16)

Two terminal features landed together: an embedded Neovim editor in the agent
panel (with a cursor-visible, focus-highlighted terminal), and board-card agent
status cues plus checkbox-less titles.

## Commands and evidence

```text
cd tui
gofmt -l .                              # no output
go vet ./...                            # pass
go test ./... -count=1                  # all 24 packages pass (go list ./... count)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
go test ./internal/ui/ -run TestEmbeddedNvimEditsInARealPTY -count=1 -v   # real nvim 0.12.5 in a real PTY
```

- `internal/agents/editor.go` + `editor_test.go`: `NvimAvailable`, `NvimLaunch`.
- `internal/agents/host.go` + `cursor_test.go`: `Terminal.Cursor` exposes the
  emulator cursor for the visible-cursor overlay.
- `internal/ui/agent.go`: the nvim runtime (`ctrl+e`), focus routing, `pollAgentNvim`
  merge, and the cursor/focus-aware `renderAgent`.
- `internal/ui/render.go`: `prismCursor`, `fitBlock`, `overlayCursorCell`, and the
  `[ ]`-removed board card title.
- `internal/ui/agent_nvim_test.go` / `agent_nvim_pty_test.go` / `board_agent_cues_test.go`:
  behavior and real-PTY coverage.

## What changed, precisely

- Agent panel: `ctrl+e` starts embedded Neovim on `<staging>/edit.md` (host
  config, unsandboxed); its `:w` is merged into the Crow draft; `ctrl+s` remains
  the only write. Missing nvim falls back to the plain draft + external editor.
  Tab/`ctrl+g` switches focus; Escape goes to Neovim while it owns focus.
- The terminal and editor panes show a visible cursor block on the focused pane
  and an active-lane highlight; the panes stack at narrow widths.
- Board cards: a spinner animates for a submitted turn with a live process, a
  check marks a clean finish, a warning marks attention-needed, and titles no
  longer show a literal `[ ]` (checked tasks keep a `✓`).

## Unresolved issues / limits

- Both panes remain ANSI-stripped (no syntax colour); the cursor is a plain
  glyph under `NO_COLOR`.
- The spinner reflects a submitted turn whose process is alive, not proof of
  streaming output (no provider completion signal exists).
- A handful of `ctrl+` chords (`ctrl+v`, `ctrl+o`) are reserved by Crow and not
  forwarded to Neovim.
- Combined provider/Neovim conflicts are displayed best-effort; both texts are
  always preserved (in the draft or the conflict record).
