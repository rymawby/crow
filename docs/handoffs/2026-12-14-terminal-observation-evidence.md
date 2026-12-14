# Terminal external observation and background refresh — evidence

Status: external note and board observation, debounced event derivation, safe
projection refresh, launch baseline, deferred destination automation and a
non-blocking periodic T3 status poll are implemented and tested. No production
workspace, live external agent, live script or live T3 project was used.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[product spec §§8–9](../../SPEC.md),
[column automations](../specs/2026-12-04-column-automations.md),
[Inbox](../specs/2026-12-04-inbox.md),
[URL capture](../specs/2026-12-04-add-card-url-scheme.md),
[manual T3 handoff](../specs/2026-12-14-manual-t3-handoff.md),
[ADR 013](../adr/013-terminal-workspace-and-coordination.md), and
[terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/observation`](../../tui/internal/observation/observation.go) —
  a pure coordinator for the launch baseline, debounce, settled diffs,
  deterministic change identities and explicit suppression. It never executes
  a rule or writes a file.
- [`tui/internal/host/observation.go`](../../tui/internal/host/observation.go) —
  one workspace scan into note/board targets, observation-to-committed-event
  mapping, claim-before-dispatch reuse, cross-process filing recognition and
  destination deferral.
- [`tui/internal/ui/observation.go`](../../tui/internal/ui/observation.go) —
  periodic scan command, baseline adoption, projection refresh, own-write
  suppression, deferred workspace reload and dispatch messages.
- Narrow hooks in
  [`model.go`](../../tui/internal/ui/model.go),
  [`board.go`](../../tui/internal/ui/board.go),
  [`detail.go`](../../tui/internal/ui/detail.go),
  [`inbox.go`](../../tui/internal/ui/inbox.go),
  [`automation.go`](../../tui/internal/ui/automation.go) and
  [`t3.go`](../../tui/internal/ui/t3.go). Agent, provider and platform files
  were not edited by this track.

## Behavior

### Baseline and debounce

The coordinator is seeded synchronously in `ui.New` before the first screen is
interactive. The first observation of every source is a baseline: changes made
while Crow was closed are never replayed. A later scan reports a source only
after its content revision has been quiet for 300 ms. Repeated observations of
the same revision produce no second change. A watched source that becomes
unreadable (or a board that loses its marker) triggers one projection refresh,
keeps its baseline for retry and does not become a mass removal. Closing a
board drops its baseline so reopening it establishes a fresh one. Parsing and
file reads happen in a `tea.Cmd` goroutine; only the settled diff and view
refresh run on the UI goroutine.

### Derived events

| Source | Added | Removed | Edited |
| --- | --- | --- | --- |
| Workspace membership note | Not emitted; the committed capture/filing path owns membership changes | Not emitted; a missing or deleted file stays a visible `Missing` card | One event keyed by the stable membership ID when the content revision changes |
| Opened or member Obsidian board | A unique task title appears | A unique task title disappears or moves out, when the source column's ID and title still resolve | A unique task keeps its title and column but changes details or checked state |

A move across columns emits source `Removed` and destination `Added` in that
order; the Added change records `MoveFrom` for deferral. Column identity is
matched across revisions by title plus duplicate-heading occurrence, because
Obsidian column and item IDs are source line indices.

Suppression is deliberate and visible:

- Duplicate task titles suppress every changed identity for that title.
- A removal whose source column ID no longer carries the same heading is
  suppressed instead of being bound to a shifted line.
- A removal paired with an addition in the same column is treated as an
  ambiguous rename/replacement and both are suppressed.
- A source that cannot be read is omitted, never turned into a mass removal.
  Atomic replacement is picked up at its final revision by the quiet window.

Each change uses the post-change file revision for the existing durable
`ClaimEvent` identity. Rules whose acknowledgment is pending produce recorded
`Skipped` runs, never execution.

### Own writes and cross-process commits

After a guarded note save, board save/move/removal, board-card edit or board
filing, the UI records the exact snapshot it displayed. The next observation of
that revision is not external. A change whose revision equals an agent
session's current saved revision for the same path is also treated as an agent
apply, without editing `agent.go`. Ownership is deliberately not inferred from
the displayed card or board snapshot: pressing `r` after an external edit must
not erase that pending automation dispatch.

A board `Added` that matches a filed Inbox row for the same board and
destination item ID is recognized as a committed Crow filing and is not
dispatched again. This is the cross-process counterpart to own-write
suppression for a CLI filing whose TUI was open.

### Deferred destination automation and refresh

If an external move produces a destination `Added` while an active automation
or manual run still blocks the source card, dispatch is deferred. Once that
task is completed, the existing Space **Run automation** rows resolve the
current rule, project, model and script for a manual trigger; nothing is
replayed automatically.

A durable workspace change from another process is reloaded without changing
the active screen, view, Inbox tab, selected card, selected Inbox row or an
open conflict/draft view. It is deferred while a modal interaction, external
draft editor or live agent panel owns the state, then retried on a later tick.
An arriving Inbox item sets a quiet `Inbox · N new capture(s) arrived.` message
and appears in the active Inbox list without `r`.

A T3 status tick runs every five seconds. It polls only when an active tracked
thread exists, executes the CLI in a command rather than on the UI goroutine,
reloads changed run status while preserving the view, and reports settled or
newly unknown threads quietly. Routine unreachable polls stay silent.
`RefreshThreads` now skips the workspace write when no run status actually
changed; otherwise a no-op poll rewrote the workspace every five seconds and
made the next UI save look stale to the revision-checked save path.

## Test-first red evidence (observed)

The observation domain tests were written against an empty coordinator first.
The observed failures were assertions, not only missing symbols:

```text
cd tui && go test ./internal/observation -count=1
--- FAIL: TestFirstObservationEstablishesABaselineWithoutReplayingEdits
    observation_test.go:57: the first observation was not reported as a baseline
--- FAIL: TestBurstIsDebouncedAndAnUnchangedRevisionIsNotRepeated
    observation_test.go:100: settled changes = []observation.Change(nil), want one edit at the final revision
--- FAIL: TestBoardChangesDeriveAddedRemovedAndEditedWithoutLineShiftNoise
    observation_test.go:123: removed Alpha = map[string]observation.Change{}
--- FAIL: TestBoardMoveEmitsSourceRemovedThenDestinationAdded
    observation_test.go:151: changes = []observation.Change(nil), want a removed and an added event
--- FAIL: TestDuplicateTaskTitlesAreSuppressedInsteadOfGuessed
    observation_test.go:180: suppressed = []observation.Suppressed(nil), want an ambiguity reason
--- FAIL: TestRemovalIsSuppressedWhenItsSourceColumnIdentityShifted
    observation_test.go:216: suppressed = []observation.Suppressed(nil), want the unsafe removal reported
--- FAIL: TestWorkspaceRevisionChangeIsReportedOnce
    observation_test.go:238: outcome = observation.Outcome{...}, want a workspace change
```

Host observation tests then failed for the missing scan and dispatch API before
implementation. UI tests failed for the missing scan/apply/tick and injection
fields before implementation. The real-PTY test subsequently exposed two true
product defects: a capture arriving before the first periodic baseline was
folded into the baseline, and the board ownership check ran after its own
refresh and discarded a genuine external change. Both were reproduced by the
failing tests, fixed, and re-run.

## Green verification (observed 2026-12-14)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages pass
go test ./... -count=1 -v                   # 490 run entries, 471 top-level PASS, 0 FAIL
go test -race ./... -count=1                # all packages pass
GOOS=darwin GOARCH=arm64 go build -o /tmp/crow-observation-darwin-arm64 ./cmd/crow
GOOS=linux GOARCH=arm64 go build -o /tmp/crow-observation-linux-arm64 ./cmd/crow
GOOS=linux GOARCH=amd64 go build -o /tmp/crow-observation-linux-amd64 ./cmd/crow
```

Coverage added:

- [`observation_test.go`](../../tui/internal/observation/observation_test.go):
  launch baseline, quiet-window bursts, a final revision rather than an
  intermediate one, note identity across a path relocation, board
  added/removed/edited with line-shift noise, ordered move pairs, duplicate
  title suppression, shifted-column removal suppression, same-column
  replacement and title-only rename suppression, a column heading rename,
  ordered duplicate headings, own-board baseline, dropping a closed board's
  baseline, retaining a temporarily unreadable board's baseline, one refresh
  when a source becomes unavailable then a retry from its baseline, and
  one-shot workspace revision reporting.
- [`host/observation_test.go`](../../tui/internal/host/observation_test.go):
  note/board scan identity and metadata, missing source omission, unacknowledged
  edits recorded as skipped without execution, exact acknowledgment then one
  execution, duplicate revision suppression, destination deferral under an
  active source run, committed filing recognition, and a no-op T3 poll leaving
  the workspace bytes unchanged.
- [`ui/observation_test.go`](../../tui/internal/ui/observation_test.go):
  external capture appears without `r`; retry with an external editor open
  fail-closed; an external note edit refreshes a clean projection while keeping
  a retained draft and focus; manual `r` does not consume a pending external
  dispatch; an agent-owned revision is not external; an external board edit
  refreshes the open board even while the Inbox is showing; duplicate-column
  selection survives a refresh; an external board edit dispatches once and a
  duplicate revision does not dispatch again; Crow's own move is not
  re-observed; an ambiguous duplicate title is reported without execution; and
  a T3 poll preserves the active screen.
- [`cmd/crow/observation_pty_test.go`](../../tui/cmd/crow/observation_pty_test.go):
  a real PTY child process running the actual terminal UI against an isolated
  workspace, while a separate process performs a headless `crow capture` and an
  external note write.

### Real PTY observation (macOS ARM64)

The macOS ARM64 test binary started the real TUI through `creack/pty` at
120×30 with `NO_COLOR=1`. It rendered a disposable note, then a separate
headless capture created `Live capture` in the same workspace. Without sending
`r`, the status line changed to `Inbox · 1 new capture(s) arrived.`, and
pressing `i` showed `Live capture` in the Inbox. Returning to the workspace and
writing `# Alpha edited` externally refreshed the focused card to `Alpha
edited` without `r`. `q` exited. Duration: 3.1 s. The test drains the terminal
emulator's response pipe because Bubble Tea's startup probes can otherwise block
a response write.

### Performance

`TestScanObservationHandlesFiveHundredSmallNotes` builds 500 small local notes
(~400 bytes of body text plus front matter) and measures two scans in the host
package: first 24.75 ms, warm 21.49 ms on this machine. The scan runs in a
command goroutine. The UI tick is 1 s for up to 100 watched sources and 3 s
above that; the measured scan is a small fraction of either period but the
evidence covers one local machine and warm page cache.

## Precise remaining gaps and limitations

1. **Polling, not filesystem events.** There is no `fsnotify` subscription.
   Latency is the quiet window plus one tick (typically under 1.5 s, up to
   about 3.3 s for a large workspace). Idle CPU and I/O scale with the number of
   watched notes every tick.
2. **Revision-scoped board IDs, now with review and rebind.** Obsidian card and
   column IDs are line indices. The coordinator matches columns by title plus
   duplicate occurrence and suppresses unsafe removals. Automation rules store
   the numeric selector plus the heading name they were bound to, so a rule
   whose selector no longer resolves to that heading is classified as shifted,
   ambiguous or unresolved and pauses as **Skipped** rather than matching the
   column that shifted onto the old line. The terminal review (`Space u b`) and
   an explicit confirmation rewrite that one selector after re-checking the
   exact rules and board revisions; see the [binding rebind
   handoff](2026-12-14-terminal-binding-rebind-evidence.md). A shift that lands
   the old selector on a *different* column with the *same* heading text cannot
   be detected without a stored occurrence fingerprint, and a rule without a
   recorded `columnName` is not paused.
3. **Ambiguous identity needs a user decision.** Duplicate task titles, a
   title-only rename, and any same-column removal/addition pair are suppressed
   with a notice. There is no chooser or acknowledgment surface to
   confirm which identity changed.
4. **Membership additions/removals are not observed events.** External
   membership changes are adopted silently; committed capture/filing hooks own
   those events. Deleting a note externally leaves the card visible as missing,
   not as a Removed event.
5. **Cross-process board filing matching is best effort.** It requires the
   filed Inbox row's destination item ID to still match the observed task. If a
   non-cooperating editor shifts line IDs between the CLI filing and the TUI
   scan, the Added event can be dispatched a second time. The durable claim
   ledger only deduplicates identical event IDs.
6. **Deferral is conservative by title.** An active run for the same trimmed
   card title also defers a destination addition, not only the exact source
   card key. The safety direction is to require a manual Space trigger.
7. **Some own writes still need an explicit adoption.** Ordinary guarded
   saves, moves and agent saves at their known revision are covered. A writer
   that changes a watched file without updating a coordinator snapshot or an
   agent session revision is indistinguishable from an external writer; it
   should call `Coordinator.RecordBoard`/`RecordNote` with its saved snapshot.
8. **Workspace reload pauses during active interaction.** Captures arriving
   while an agent panel, external draft editor or modal is active are applied
   after that interaction ends. They are never dropped; a pending reload is
   retried each tick.
9. **Board observation scope.** Only workspace member boards plus
   `OpenBoards`/`CurrentBoardPath` are watched. Other vault boards are not
   discovered or observed until opened.
10. **T3 polling is quiet and best effort.** New tracked runs are first polled
    on the next five-second tick. Poll errors are not surfaced or retried; a
    thread stays tracked as unknown until a later successful poll. There is no
    backoff.
11. **Platform evidence.** The real PTY run was macOS ARM64. Linux ARM64 and
    AMD64 binaries cross-built; no Linux PTY run was performed in this session.
    No URL handler, Alfred workflow, LaunchServices registration, production
    workspace or real T3 project/provider was used.
12. **No Swift/native change.** This delivers terminal observation only. The
    native app's own watcher behavior and the TUI-only cutover acceptance remain
    as previously documented.
