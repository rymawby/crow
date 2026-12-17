# Feature · Embedded Neovim agent split with a focused, cursor-visible terminal

Status: implemented with scoped checks on macOS ARM64; known verification limits and
remaining editor-lifecycle constraints are recorded below

Date: 2026-12-16

Related: [Product spec](../../SPEC.md), [terminal feature spec](2026-12-14-terminal-crow.md), [ADR 013](../adr/013-terminal-workspace-and-coordination.md), [ADR 016](../adr/016-portable-agent-pty-hosting.md), [ADR 017](../adr/017-durable-agent-draft-recovery.md), [ADR 019](../adr/019-provider-selection-and-session-history.md), [the agent isolation boundary](2026-12-14-terminal-agent-isolation-evidence.md).

## Problem and outcome

The terminal agent panel today splits a read-only, ANSI-stripped draft pane beside an ANSI-stripped provider terminal. The draft is edited only through an external `$VISUAL`/`$EDITOR` round trip (`e`), and neither pane shows a cursor, so the "interactive" terminal gives the user no visible typing position and the two panes are indistinguishable by focus.

This feature turns the agent panel into an integrated split: an embedded Neovim instance — using the host machine's existing Neovim configuration — edits the Crow draft live, beside a visually improved provider terminal that shows a visible cursor and a clear focus indicator.

Who needs it: a user who wants to edit the note Markdown in their own configured editor without leaving the agent session, while still watching and driving the provider terminal in the same screen.

## Scope and constraints

- In scope:
  - Embed Neovim in the agent panel as a real PTY process. It loads the host's existing Neovim configuration (no `--clean`, no `-u NONE`), resolves `nvim` from `PATH`, inherits the user environment, and opens a Crow-owned draft file inside the staging directory.
  - Poll Neovim's edits back into the Crow unsaved draft (`runtime.draft`) through the existing line-hunk merge so Neovim edits and provider edits coexist without wholesale overwriting. A save to the original note remains the explicit `ctrl+s` revision- and lock-checked write.
  - Visually improve the provider terminal: render a visible cursor block at the emulator's cursor position when the pane has focus, and highlight the focused pane.
  - Keyboard focus switching between the terminal and the editor, resizing both PTYs, narrow-width stacking, and a safe missing-nvim fallback.
- Out of scope:
  - Vim/vi as embedded editors (the fallback remains the existing external `$VISUAL`/`$EDITOR` path). Neovim is the only embedded editor.
  - Mouse interaction inside either pane, syntax-color fidelity in the terminal pane (both panes remain ANSI-stripped in the Crow frame; the editor and terminal are usable and cursor-marked, not colour-reproduced). **Superseded for the persistent session host's full-screen editor and agent split by the [terminal session fidelity amendment](2026-12-17-terminal-session-fidelity.md); this legacy isolated-draft panel remains ANSI-stripped.**
  - Starting Neovim under the provider sandbox boundary. Neovim is the user's own editor; it runs unsandboxed like the existing external editor and the script shell, and edits only the Crow-owned staging draft file.
- Existing behavior and compatibility:
  - The provider terminal, the provider picker, session history, durable draft recovery, direct/review merge modes, joins and the explicit-save path are unchanged. Neovim is an additional editor for the draft, not a replacement for the provider.
  - When Neovim is unavailable, the panel falls back to today's read-only draft pane plus the external editor (`e`), with a status note.
- Source files, permissions, privacy and destructive-action constraints:
  - Neovim edits only `<staging>/edit.md`. It never receives the original note path as an argument, and the original note and joined references are never opened, read or written by the embedded editor. Only `ctrl+s` reaches `safeio.Save` with the captured revision and lock check.
  - Unsaved Neovim edits survive detach and relaunch through the existing durable draft sidecar, exactly as provider edits do.

## Behavior and acceptance criteria

- Given Neovim is installed and an agent panel is open, when the panel opens, then an embedded Neovim opens the Crow draft in the staging directory using the host configuration, and the provider terminal remains live beside it.
- Given Neovim has focus, when the user types, moves and `:w`rites in Neovim, then the draft pane reflects the edits and `runtime.draft` is updated (polled) without writing the source note. A later `ctrl+s` writes the note through the revision/lock check.
- Given the provider writes its staging `draft.md`, when Neovim has also edited the draft, then the provider's hunks merge into the Neovim-edited draft and overlapping regions become visible conflicts, never a silent overwrite.
- Given Neovim is not installed, when the panel opens, then the editor pane falls back to the existing read-only draft view plus `e` external editing, and a status note explains the fallback.
- Given the terminal pane has focus, when the user types, then a visible cursor block marks the emulator's cursor position and the terminal pane is visually highlighted as focused. Tab moves focus into the editor from the terminal; while Neovim owns focus, Tab reaches Neovim for normal editing and `ctrl+g` moves focus back to the terminal. The highlight and cursor follow.
- Given a narrow terminal, when the panel renders, then the two panes stack vertically without truncating the focused pane's controls and without a crash.
- Given the window resizes, then both the Neovim and provider PTYs are resized to their panes; given Neovim exits, then the panel reports it and `ctrl+e` restarts it without disturbing the provider.
- Given the user detaches the panel, then the live editor/provider keeps running and polling; given a teardown path stops it (`ctrl+e` toggle-off, switch, restart, removal, quit), Neovim is flushed first or teardown fails closed. Unsaved edits remain in the durable draft, and reopening recovers them without starting a provider.
- Given a Neovim save is unconfirmed (write failure, timeout, wrong current buffer, poll read error, or draft persistence failure), then save, `ctrl+e` close, session switch, provider switch, restart, removal and quit all fail closed: the original runtime and editor stay reachable in the agent panel, the user is told why, and no source note is written. Given Neovim exited unexpectedly, the same lifecycle operations fail closed and report it; `ctrl+e` explicitly restarts Neovim on the Crow draft.

## Design and decisions

- Neovim runs in a second `agents.Terminal` with `ReadyImmediately` (a full-screen editor has no provider bracketed-paste readiness marker). It is launched unsandboxed, like the script shell and the external editor, with `Dir` set to the staging directory and the draft file path as the single argument. The original note and joined files stay outside the editor's reach.
- The editor file `<staging>/edit.md` is separate from the provider's `<staging>/draft.md`. Neovim edits `edit.md`; the provider edits `draft.md`; Crow keeps `runtime.draft` as the merge result of both, so the two writers never share a buffer.
- Neovim edits are polled on the existing agent tick and merged with `agents.Merge` using `nvimLast` as the base, the new `edit.md` as the proposed text and `runtime.draft` as the current text. This applies the user's incremental edits on top of any provider merge and keeps overlapping regions as conflicts, mirroring the provider merge direction.
- Focus is a two-value `agentFocus`: terminal or editor. The editor value means "embedded Neovim when live, otherwise the plain draft fallback". Crow's `ctrl+` chords (`ctrl+s` save, `ctrl+z` undo, `ctrl+d` discard, `ctrl+\` close, `ctrl+e` editor, `ctrl+g` focus, and the existing provider/join/review chords) stay global and are intercepted before focus routing; all other keys, including Escape, Enter and Tab, forward to Neovim while the editor owns focus.
- Before Neovim is stopped — `ctrl+e` toggle-off, session/provider switch, restart, removal or quit — Crow asks Neovim to write its buffer and waits for a per-flush sidecar acknowledgment before merging the result into the durable draft, so an unwritten buffer is never silently killed. The command first requires the current buffer path to resolve to Crow's `<staging>/edit.md` and writes its `OK`/`FAIL` sidecar to that exact path, so switching Neovim to another buffer fails closed instead of writing or acknowledging the wrong file. The flush returns success only after the acknowledged edit is polled into the draft and persisted to the durable sidecar; read errors and persistence failures roll the merge back and fail closed. Every lifecycle caller checks the result: save is blocked, and teardown/switch/restart/removal/quit keep the original runtime reachable and inform the user instead of deleting it. `ctrl+s` flushes first with the same rule. A crashed or exited editor is not treated as a confirmed flush; the runtime is kept, the user is told, and `ctrl+e` restarts Neovim on the draft.
- When a provider turn finishes and its merge changes the draft, Crow writes the merged draft back into the editor file and reloads Neovim (`:e!`), so the editor is not left on a stale base; the editor's own unsaved edits are flushed first, and an unconfirmed flush skips both the overwrite and the reload.
- The cursor is read from the `vt.SafeEmulator` (`CursorPosition`, `CursorHidden`) and overlaid on the focused pane as a reverse block. Lip Gloss `Width`/`MaxWidth` wrap each pane to an exact cell width so the styled cursor does not disturb column alignment; the active pane header uses the existing Prism active-lane style.
- A new ADR is recorded for the embedded editor and cursor rendering decision.

## Test plan

- Red tests to write first (failing for the intended reason):
  - `agents.NvimAvailable` reports false for a missing probe and true for `nvim`; `NvimLaunch` opens exactly the given path with no `--clean`/`-u NONE` and no submit argument.
  - `Terminal.Cursor` reports the emulator cursor position and hidden flag for a live process, and not-ok when idle.
  - The agent panel starts an embedded editor (fake starter) for the draft when nvim is available, falls back to the plain draft when not, polls an editor-file change into `runtime.draft` (through the merge), and keeps the source note untouched until `ctrl+s`.
  - Provider edits and Neovim edits merge without losing either; overlapping edits produce a conflict.
  - Focus routing forwards keys to Neovim while the editor owns focus and keeps Crow's `ctrl+` chords; Escape does not close the panel while Neovim owns focus.
  - Rendering overlays a cursor block on the focused pane and highlights the active pane; narrow width stacks the panes; resizing resizes both PTYs.
- Fixture data and isolation: temporary notes and workspace JSON via `CROW_WORKSPACE_PATH`, fake `agents.Starter`/`agents.Process` for deterministic unit tests, and a real-PTY helper process for the host tests. No real notes are read or written.
- Integration and native UI scenarios: run the real binary from a PTY with a disposable note and workspace; open the agent panel with a shell-fixture provider, exercise terminal focus and the visible cursor; run real Neovim with the host configuration in the split and confirm `:w` polls into the draft and `ctrl+s` writes the note. Repeat at a narrow width.
- Performance, accessibility, visual and regression checks: confirm no regression to the existing 300+ tests; measure Neovim startup impact informally and document; confirm `NO_COLOR` still renders a textual cursor/focus cue.

## Evidence and remaining work

### Red/green evidence (observed 2026-12-16)

The `agents` additions (`NvimAvailable`, `NvimLaunch`, `Terminal.Cursor`) and
the UI behavior were written against failing assertions: the editor probe
returns false for a nil probe, `NvimLaunch` carries no `--clean`/`-u NONE`, and
`Terminal.Cursor` reports nothing for an idle terminal. The UI tests first
failed on the merge expectation (an overlapping provider/Neovim edit is a
conflict, not a silent double-apply), which was corrected to assert the
conflict path.

### Green verification (observed 2026-12-16)

```text
cd tui
gofmt -l .                     # no output
go vet ./...                   # pass
go test ./... -count=1         # all 24 packages pass (go list ./... count)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
```

New coverage (temporary notes/workspaces, fake and real-PTY starters):

- `internal/agents/editor_test.go`: the nvim probe and launch flags.
- `internal/agents/cursor_test.go`: `Terminal.Cursor` exposes the live emulator
  position and refuses to fabricate one for an idle terminal.
- `internal/ui/agent_nvim_test.go`: missing-nvim fallback, editor edits polled
  into `runtime.draft` without touching the source until `ctrl+s`, focus
  forwarding (Escape does not close the panel), provider/Neovim merge
  coexistence, overlapping edits becoming a conflict, the visible cursor on the
  focused terminal, and narrow-width stacking.
- `internal/ui/agent_nvim_pty_test.go` (`TestEmbeddedNvimEditsInARealPTY`):
  a real `nvim` 0.12.5 process in a real PTY was initially driven (`i` insert,
  `:w`, `:q`); its `:w` was polled into the Crow draft and `ctrl+s` wrote only
  the selected note. After the third pass made an exited editor fail closed,
  this test keeps Neovim open until `ctrl+s`; exited-editor behavior is covered
  by `TestEmbeddedNvimExitedEditorFailsClosedInARealPTY`. The test isolates XDG
  config and skips when nvim is missing.

### Limits and outstanding work

- ~~Both panes remain ANSI-stripped in the Crow frame; syntax colour is not
  reproduced.~~ Superseded for persistent session panes by the
  [terminal session fidelity amendment](2026-12-17-terminal-session-fidelity.md);
  this legacy panel still uses the ANSI-stripped glyph cursor and active-pane
  highlight.
- The legacy terminal cursor overlay indexes runes, not display cells, so a
  cursor over a wide grapheme is approximate.
- Crow's reserved `ctrl+` chords are not forwarded to Neovim, so chords such as
  `ctrl+v` (visual block) and `ctrl+o` (jump back) are unavailable inside the
  embedded editor; their equivalents remain via `:` commands and non-ctrl keys.
- Neovim is opt-in (`ctrl+e`), matching the script shell's `ctrl+t`; it is not
  auto-started on panel open. Detaching the panel keeps Neovim alive (its edits
  keep polling), while session teardown stops it after flushing the buffer.
- Only Neovim is embedded; `vim`/`vi` remain reachable through the external
  `$VISUAL`/`$EDITOR` fallback.

### Review fixes (2026-12-16)

Three review passes fixed the editor lifecycle and synchronization blockers, each
with failing tests first:

- **First pass:** `ctrl+e` toggle-off and teardown force a write and merge before
  stopping (`TestAgentTeardownFlushesUnwrittenNvimBuffer`); `ctrl+s` flushes
  first (`TestAgentSaveFlushesUnwrittenNvimBuffer`); Tab reaches Neovim while it
  owns focus (`TestAgentTabReachesNvimWhenFocused`); provider merges refresh the
  editor (`TestAgentProviderMergeRefreshesTheEditor`); OSC `state=idle` ends a
  turn (`TestPTYHostFinishesARunOnOSCStateIdle`).
- **Second pass:** the unreliable raw `ESC :w` + mtime flush was replaced with an
  acknowledged Neovim command and per-flush nonce sidecar; save, toggle and
  refresh fail closed on an unconfirmed flush; fragmented OSC/readiness
  sequences are reassembled by `sequenceMatcher` in `agents/host.go`.
- **Third pass (lifecycle and acknowledgment correctness):** `stopAgentHost`
  previously discarded the boolean from `stopAgentNvim` and callers deleted the
  runtime, switched sessions or exited, making a live editor unreachable. Now
  every lifecycle path — `ctrl+e` toggle-off, `ctrl+s` save, session switch
  (`showAgentRecord`, new session, provider switch), restart, workspace/board
  removal, quit (including when the provider exited but Neovim is still live)
  and an exited/crashed editor — fails closed when the editor write is not
  confirmed, keeping the original runtime reachable in `agentRuntimes` and the
  agent panel and reporting the reason in status/message/editor note. Removal
  now flushes and fails closed before mutating the workspace/board rather than
  discarding without flushing (the earlier discard behavior was superseded by
  the latest explicit decision). The sync command now checks the current buffer
  resolves to the exact `<staging>/edit.md` path and writes its ack to the exact
  expected sidecar path, so another current buffer is never written or
  acknowledged. `pollAgentNvim` now returns read and durable-persistence errors
  (rolling back the merge for retry) and `flushAgentNvim` fails closed instead
  of treating them as success. Exited Neovim processes are no longer treated as
  a successful flush.

### Evidence (observed 2026-12-16 on this checkout, macOS ARM64, nvim 0.12.5)

Commands actually run after the third-pass fixes:

```text
cd tui
gofmt -l .                     # no output
go vet ./...                   # pass
go test ./... -count=1         # pass (all packages)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
go test ./internal/ui/ -run TestEmbeddedNvim -count=1 -v   # real nvim PTY tests pass
```

New third-pass tests, first observed failing for the intended reason and then
passing after the fixes (temporary notes/workspaces only; fake and real PTY
starters):

- `internal/ui/agent_nvim_lifecycle_test.go`:
  `TestAgentQuitFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentQuitWithLiveNvimAfterProviderExitedFailsClosed`,
  `TestAgentQuitFlushesLiveNvimAfterProviderExited`,
  `TestAgentNewSessionFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentShowAgentRecordFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentRestartFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentRemoveMembershipFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentRemoveBoardCardFailsClosedWhenNvimSyncUnconfirmed`,
  `TestAgentExitedNvimFailsClosedForSaveAndLifecycle`,
  `TestAgentFlushFailsClosedWhenPollCannotReadEditorFile`,
  `TestAgentFlushFailsClosedWhenDraftPersistenceFails`.
- `internal/ui/agent_nvim_test.go` updated removal expectation:
  `TestAgentRemovalFlushesNvimBeforeStopping`.
- `internal/ui/agent_nvim_lifecycle_pty_test.go` (real `nvim` 0.12.5 in a real
  PTY): `TestEmbeddedNvimSessionSwitchFlushesInARealPTY`,
  `TestEmbeddedNvimQuitFlushesInARealPTY`,
  `TestEmbeddedNvimQuitFailsClosedOnReadonlyInARealPTY`,
  `TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY`,
  `TestEmbeddedNvimExitedEditorFailsClosedInARealPTY`.
- Existing real-PTY tests `TestEmbeddedNvimEditsInARealPTY`,
  `TestEmbeddedNvimFlushConfirmsBufferWriteInARealPTY` and
  `TestEmbeddedNvimFlushFailsClosedOnReadonlyInARealPTY` still pass; the
  `:w` edit test now leaves Neovim open for the explicit Save because an exited
  editor is intentionally fail-closed.

### Real-PTY TERM isolation fix (2026-12-16)

Independent verification failed
`TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY` ("real nvim never
rendered 'Other body.'"). Reproduced versus `TERM`: the failure was deterministic
with `TERM=dumb` and `TERM=vt100` and passed with `TERM=xterm-256color`; the
inherited minimal terminfo causes Neovim TUI output that `vt.SafeEmulator` cannot
reconstruct, not a sync failure. Both real-nvim PTY fixture helpers now pin
`TERM=xterm-256color` (in addition to isolated XDG config); the sync and
fail-closed assertions are unchanged. Re-ran the focused test under `dumb`,
`vt100` and `xterm-256color`, all real-nvim PTY tests under `TERM=dumb`,
`gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, and
`go test -race ./internal/ui/ ./internal/agents/ -count=1`: all pass.

### Partial ack sidecar race fix (2026-12-17)

Running concurrent full Go suites exposed intermittent real-PTY failures:
`TestEmbeddedNvimSessionSwitchFlushesInARealPTY` reported "session switch did
not start a replacement session", quit reported the same flush failure, and
`TestEmbeddedNvimFlushConfirmsBufferWriteInARealPTY` failed to save. The error
message ("Neovim could not write its buffer. The draft was kept unsaved.")
carried no Neovim error detail, showing the ack content was read as empty or
partial. Root cause: the flusher polled the ack sidecar as soon as its path
existed, while Neovim's `writefile()` had created/truncated the file before its
bytes were fully written; the empty partial read was treated as a completed
`FAIL` instead of an in-progress acknowledgment.

`TestAgentFlushWaitsForCompleteNvimAcknowledgement` deterministically created
an empty ack path then completed `OK\n` after a delay and initially failed with
the same message. The flusher now accepts only a complete newline-terminated
`OK`/`FAIL` line and keeps waiting until the deadline otherwise; the Neovim
sync command also writes the sidecar through a nonce-specific temporary file
and `rename()` so the final path appears atomically. Acceptance assertions in
the real-PTY tests were unchanged (failure diagnostics now include status and
editor note). Re-ran four concurrent processes of the real-PTY session-switch,
quit and flush-confirm tests for three rounds: all passed; `go test ./...
-count=1`, `go vet ./...`, `gofmt -l .`, and targeted `-race` checks passed.

### Limits and outstanding work

- Embedded Neovim inherits the host environment (including `TERM`) as specified;
  the real-PTY tests pin `TERM=xterm-256color`. A host running with a minimal
  `TERM` such as `dumb` or `vt100` may see degraded embedded-editor TUI rendering
  in Crow's emulator, while sync/flush fail-closed behavior remains unchanged.
- ~~Both panes remain ANSI-stripped in the Crow frame; syntax colour is not
  reproduced.~~ Superseded for persistent session panes by the
  [terminal session fidelity amendment](2026-12-17-terminal-session-fidelity.md);
  the legacy panel keeps the glyph cursor and active-pane highlight.
- The legacy terminal cursor overlay indexes runes, not display cells, so a
  cursor over a wide grapheme is approximate.
- Crow's reserved `ctrl+` chords are not forwarded to Neovim, so chords such as
  `ctrl+v` (visual block) and `ctrl+o` (jump back) are unavailable inside the
  embedded editor; their equivalents remain via `:` commands and non-ctrl keys.
- Neovim is opt-in (`ctrl+e`); it is not auto-started on panel open.
- Only Neovim is embedded; `vim`/`vi` remain reachable through the external
  `$VISUAL`/`$EDITOR` fallback.
- An exited/crashed Neovim process with unconfirmed or unsaved in-memory buffer
  contents cannot have those in-memory bytes recovered by Crow; fail-closed
  prevents silent deletion or overwrite and the user must restart with `ctrl+e`
  (reopening the Crow draft) before saving, switching, removing or quitting. A
  clean `:q` also counts as exited until `ctrl+e` restarts it, even if the buffer
  was written earlier.
- The sync command is a single Neovim command line; if a modal plugin prompt
  swallows the keystrokes, flush times out and fails closed rather than trusting
  an mtime or stale ack.
- Real-PTY verification covers the scoped editor lifecycle and wrong-buffer,
  read-only, switch and quit cases on this macOS host; a real Neovim `:qa!` exit is covered in
  `TestEmbeddedNvimExitedEditorFailsClosedInARealPTY`; hard kill/signal crash
  injection is covered with the fake process starter, not a separate real
  crash-injection PTY harness. Provider live probes from the second pass remain
  as recorded there (`codex 0.176.0`, `opencode v2.4.4`) and were not repeated
  for this third pass.
