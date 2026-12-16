# Handoff · Embedded Neovim and board-cue review fixes (2026-12-16)

Follow-up to the embedded Neovim editor and board-cue slice
(`docs/specs/2026-12-16-embedded-nvim-agent-split.md`,
`docs/specs/2026-12-16-board-agent-cues.md`). This fixes review blockers with
failing tests first, without reverting the earlier work. The third-pass section
below corrects overstatements in the first two passes.

## What changed, precisely

- **Unwritten buffer on `ctrl+e`/teardown.** `flushAgentNvim` asks Neovim to
  write its buffer and waits for a per-flush sidecar acknowledgment — a real
  signal, not an mtime guess — before merging the buffer into the durable draft
  and stopping Neovim (`ctrl+e` toggle-off, session switch, quit). An
  unconfirmed write fails closed: save and the provider-merge refresh are
  skipped. (First/second pass caveat: this initially only stopped the editor
  process from stopping; `stopAgentHost` ignored the failure and deleted the
  runtime — see the third pass below. Removal was initially a discard and is
  now also flush + fail-closed.)
- **Stale `ctrl+s` save.** `saveAgentDraft` flushes the editor first and refuses
  to save when the buffer write is not confirmed, so a save never writes a draft
  that is stale relative to the embedded editor.
- **Tab interception.** Tab now reaches Neovim while the editor owns focus
  (completion, indentation); `ctrl+g` still toggles focus, and Tab still moves
  focus into the editor from the terminal or the plain draft fallback.
- **Provider changes not reflected in the editor.** When a provider turn
  finishes and its merge changes the draft, `refreshAgentNvim` writes the merged
  draft back into the editor file and reloads Neovim (`:e!`), flushing the
  editor's own unsaved edits first; an unconfirmed flush skips both the
  overwrite and the reload.
- **Status honesty.** The `running` status now clears when the provider reports
  idle (OSC `\x1b]7501;state=idle`, emitted by both Codex and OpenCode) rather
  than only on process exit, so the board spinner ends when a turn finishes. A
  distinct `finished` status is set only on a clean process exit; an idle record
  that never ran renders as `idle` (hollow dot), never as a completed turn.

## Commands and evidence

```text
cd tui
gofmt -l .                              # no output
go vet ./...                            # pass
go test ./... -count=1                  # all 24 packages pass (go list ./... count)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
go test ./internal/ui/ -run TestEmbeddedNvimEditsInARealPTY -count=1 -v   # real nvim, still passes
```

New/updated behavior tests (temporary notes/workspaces, fake and real-PTY
starters; no real notes):

- `internal/agents/host_test.go`: `TestPTYHostFinishesARunOnOSCStateIdle` runs a
  real PTY fixture that emits `\x1b]7501;state=idle` after a submit and verifies
  `BeginRun`/`FinishRun` (and that an idle report without a run is a no-op).
- `internal/ui/agent_nvim_test.go`:
  `TestAgentTabReachesNvimWhenFocused`, `TestAgentSaveFlushesUnwrittenNvimBuffer`,
  `TestAgentTeardownFlushesUnwrittenNvimBuffer`,
  `TestAgentProviderMergeRefreshesTheEditor`,
  `TestAgentRemovalStopsNvimWithoutFlushing`.
- `internal/ui/board_agent_cues_test.go`:
  `TestAgentTurnFinishClearsRunningStatus`, plus the updated
  `agentCardState` finished-vs-idle mapping.

The host detection was chosen after observing the real CLIs on this machine
with a raw PTY probe: `codex 0.176.0` emits `\x1b]7501;state=idle:app=codex`
and `opencode v2.4.4` emits `\x1b]7501;state=idle:app=opencode` (plus
`state=working` while a turn runs and `state=clear:id=…` as it winds down) when
they return to their input prompt. The matcher treats `state=idle` and
`state=clear` as stable prefixes, so the trailing `:app=`/`:id=` payload does
not defeat detection. The `state=blocked` sequence is kept defensively but was
not observed in this probe.

## Third review pass: fail-closed lifecycle, exact ack, poll/persistence errors

An independent review found the previous pass still lost an unsaved Neovim
buffer: `stopAgentHost` ignored `stopAgentNvim`'s false return, then callers
deleted the runtime, switched sessions or exited, making the live editor
unreachable. The sync acknowledgment was also derived from Neovim's current
buffer path rather than Crow's exact `edit.md` path, and poll/persistence errors
were ignored.

What changed (tests written and observed failing first):

- `stopAgentHost` now returns whether the editor was flushed and stopped, and
  stops the provider only after that succeeds. All lifecycle callers fail closed
  and keep the original runtime in `agentRuntimes`/the agent panel while
  reporting the reason: `ctrl+e` toggle-off and save, new session, session-record
  switch, provider switch, restart, workspace membership removal, board card
  removal, quit (including confirm-quit and quit when the provider exited but
  Neovim is still live). Removal now flushes and fails closed before mutating
  the workspace/board instead of discarding the buffer without flushing.
- An exited/crashed Neovim process is no longer treated as a successful flush
  (`flushAgentNvim` returns false). Save/teardown/switch/quit keep the runtime
  reachable and inform the user; `ctrl+e` explicitly restarts Neovim on the Crow
  draft.
- `nvimSyncCommand` now requires the current buffer path to resolve to Crow's
  exact `<staging>/edit.md` and writes `OK`/`FAIL` to the exact expected sidecar
  path, so another current buffer/file is never written or acknowledged.
- `pollAgentNvim` now returns read errors and durable-draft persistence errors;
  a merge that cannot be persisted is rolled back so a retry still fails until
  persistence works. `flushAgentNvim` returns false on those failures.

Third-pass evidence (observed on this checkout, macOS ARM64, nvim 0.12.5):

```text
cd tui
gofmt -l .                     # no output
go vet ./...                   # pass
go test ./... -count=1         # pass (all packages)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
go test ./internal/ui/ -run TestEmbeddedNvim -count=1 -v   # pass
```

New/updated tests:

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
- `internal/ui/agent_nvim_test.go`: `TestAgentRemovalFlushesNvimBeforeStopping`
  (replaces the old no-flush removal expectation).
- `internal/ui/agent_nvim_lifecycle_pty_test.go` (real `nvim` in a real PTY):
  `TestEmbeddedNvimSessionSwitchFlushesInARealPTY`,
  `TestEmbeddedNvimQuitFlushesInARealPTY`,
  `TestEmbeddedNvimQuitFailsClosedOnReadonlyInARealPTY`,
  `TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY`,
  `TestEmbeddedNvimExitedEditorFailsClosedInARealPTY`.
- `TestEmbeddedNvimEditsInARealPTY` now keeps Neovim alive until explicit Save;
  saving after a dead/exited editor is intentionally fail-closed until `ctrl+e`
  restarts it.

## Verification-environment fix: real-PTY TERM isolation (2026-12-16)

Independent verification failed
`TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY` with "real nvim never
rendered 'Other body.'". Diagnosed by running the same command under different
`TERM` values: it reproduces deterministically with `TERM=dumb` and
`TERM=vt100`, while it passes with `TERM=xterm-256color`. Under those minimal
terminfo settings Neovim's TUI output is not cursor-addressed in the way
`vt.SafeEmulator` reconstructs, so the `:e` command line and file contents
interleave and `Other body.` never appears in `Render()`. The sync behavior was
not failing; the real-Neovim PTY fixture inherited the verifier's `TERM` and
assumed a capable terminal. Both real-editor fixture setup helpers now pin
`TERM=xterm-256color` alongside their isolated XDG config. Acceptance
assertions were unchanged.

Observed after the fixture fix:

```text
cd tui
env TERM=dumb go test ./internal/ui -run '^TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY$' -count=1 -v   # pass
env TERM=vt100 go test ./internal/ui -run '^TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY$' -count=1 -v  # pass
env TERM=xterm-256color go test ./internal/ui -run '^TestEmbeddedNvimSyncDoesNotWriteAnotherBufferInARealPTY$' -count=1 -v   # pass
env TERM=dumb go test ./internal/ui -run TestEmbeddedNvim -count=1 -v   # all real-nvim PTY tests pass
gofmt -l .                     # no output
go vet ./...                   # pass
go test ./... -count=1         # pass (all packages)
go test -race ./internal/ui/ ./internal/agents/ -count=1   # pass
```

## Limits and remaining gaps

- Embedded Neovim inherits the host environment as specified, including `TERM`.
  The real-PTY tests pin `TERM=xterm-256color`; a host launched with a minimal
  `TERM` such as `dumb` or `vt100` may still see degraded Neovim TUI rendering
  in Crow's emulator even though the flush/sync safety behavior is unchanged.
- A provider that never emits the OSC idle report still shows "working" until
  its process exits; this is a stated limitation, not a claim that streaming is
  ongoing. Only Codex and OpenCode adapters are exercised live; Claude Code
  remains unverified on this machine.
- `refreshAgentNvim` reloads the editor with `:e!`, which resets Neovim's cursor
  to the top of the file; the merged text is correct but the cursor position is
  not preserved across the reload.
- An exited/crashed Neovim process cannot have unflushed in-memory buffer bytes
  recovered by Crow; Crow fails closed (does not delete/overwrite) and the user
  restarts Neovim with `ctrl+e` on the Crow draft. A normal `:q` is also treated
  as exited until restarted, even if the buffer was saved earlier.
- Real-PTY coverage exercises the scoped editor lifecycle plus read-only,
  wrong-buffer, session-switch and quit paths; a real `:qa!` exit is
  covered by `TestEmbeddedNvimExitedEditorFailsClosedInARealPTY`; hard
  kill/signal crash injection is covered with the fake process starter, not a
  separate real crash-injection PTY test.
- `flushAgentNvim` forces the write through a single Neovim command that records
  its own outcome in a per-flush ack sidecar (`edit.md.sync-<nonce>`), and waits
  up to 2 s for that ack. The ack is a real success/failure signal, not an mtime
  guess; on error, read-only/write failure or timeout the flush returns false
  and the caller fails closed (no save, no kill, no overwrite, no reload). The
  forced-write command itself still assumes Neovim reaches normal/command-line
  mode, so a modal plugin prompt that swallows the keystrokes simply times out
  and fails closed rather than being trusted.
- Both panes remain ANSI-stripped; the cursor overlay indexes runes, not
  display cells.
