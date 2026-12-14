# Terminal column-binding review and rebind — evidence

Status: board-column rule selectors can now be reviewed and explicitly rebound
after shifted headings. Stale selectors pause their rule instead of dispatching
against whichever column moved onto the old line. The rebind is an exact
revision-checked `rules.yaml` edit: it runs no script, starts no provider,
claims no event and never enables an unacknowledged workspace.

Date: 2026-12-14

Related: [column automations](../specs/2026-12-04-column-automations.md),
[terminal Crow](../specs/2026-12-14-terminal-crow.md),
[observation evidence](2026-12-14-terminal-observation-evidence.md),
[automation host evidence](2026-12-14-terminal-automation-host-evidence.md),
[ADR 013](../adr/013-terminal-workspace-and-coordination.md),
[ADR 014](../adr/014-terminal-ingress-and-migration.md), and the
[terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/automation/binding.go`](../../tui/internal/automation/binding.go) —
  pure selector parsing, per-rule review against a board outline, duplicate
  occurrence labels, pause records and the verified YAML rewrite.
- [`tui/internal/host/binding.go`](../../tui/internal/host/binding.go) —
  read-only board outline loading, the review report, and the exact
  rules/board revision-checked rebind with acknowledgment carry-forward.
- [`tui/internal/host/automation.go`](../../tui/internal/host/automation.go) —
  `rules.yaml` is read through the revision-checked safe I/O snapshot, and
  binding pauses join the existing pending-change list.
- [`tui/internal/ui/bindings.go`](../../tui/internal/ui/bindings.go) and narrow
  hooks in [`model.go`](../../tui/internal/ui/model.go),
  [`render.go`](../../tui/internal/ui/render.go),
  [`actions.go`](../../tui/internal/ui/actions.go),
  [`automation.go`](../../tui/internal/ui/automation.go),
  [`leader.go`](../../tui/internal/ui/leader.go),
  [`palette.go`](../../tui/internal/ui/palette.go) and
  [`observation.go`](../../tui/internal/ui/observation.go).
- [`tui/internal/cli/automation.go`](../../tui/internal/cli/automation.go) only
  labels binding pauses distinctly from acknowledgment pauses.

## Behavior

### Review

`ReviewRuleBindings` parses each rule selector shaped
`board:<path>#<column id>` (splitting at the last `#` so paths may contain one)
and resolves it against the current board columns:

| State | Meaning | Pauses the rule? |
| --- | --- | --- |
| current | the selector resolves to the heading name the rule records | no |
| shifted | the recorded heading is exactly one current column, elsewhere | yes |
| ambiguous | several current columns carry the recorded heading | yes |
| unresolved | the recorded heading is absent, so the selector may now point elsewhere | yes |
| unavailable | the referenced board cannot be read or is not a marked board | yes (the selector cannot be verified) |

A rule with no recorded `columnName` is reported as current when its selector
still resolves, so existing rule files do not start pausing. Workspace and
Inbox selectors are not reviewed because their identities are stable. The review
reads only the board files named by configured board rules, and only to compare
their headings; those paths are not added to the workspace or the vault index.

Pauses reuse the existing `PendingChange` mechanism, so an event that would
match a stale selector is recorded **Skipped** with the rebind reason instead of
running. Events at the heading's new line do not match the stale selector at
all; the review surface is how the user finds and fixes that.

### Explicit rebind

The leader menu (`Space u b`), the full action menu (`m`) and the command
palette (`Ctrl+P`, "Review column bindings") open a keyboard-only review list.
Return opens the ordered column chooser; every current column is listed with
its occurrence label (`2 of 2`), its card count, the current selector and the
only heading match when one exists. Crow preselects only a unique heading
match; an ambiguous or missing heading starts at the first column and the
chooser states that Crow does not guess. Escape returns to the list, then closes
the modal.

Choosing a column opens a confirmation that names the rule, the old selector,
the chosen column, the board revision and the exact enablement consequence. Only
`Enter`/`y` applies it. The host then requires:

- the reviewed rules revision still equals the exact on-disk `rules.yaml`;
- no rule or script edit is waiting for acknowledgment;
- the rule still holds the reviewed selector and board path;
- the reviewed board revision still equals the on-disk board;
- the chosen column still exists with its heading.

The rewrite locates the rule by id (refusing duplicated ids), changes that
rule's `column` and `columnName` values only, and re-decodes the result to prove
that no other rule or field changed before the revision-checked save. The board
file is never written.

An enabled acknowledgment is carried forward **only** for the exact resulting
revision, and only when its acknowledged rules and scripts already matched the
pre-edit files. An unacknowledged or disabled workspace stays disabled, so the
allowlisted revision still needs the existing acknowledgment step. Rebinding
claims no event, appends no run and invokes no executor or launcher.

## Test-first red evidence (observed)

The domain tests were written against empty stubs, so the first failures were
assertions rather than missing symbols:

```text
cd tui && go test ./internal/automation -run 'Binding|Rebind|ParseBoardSelector' -count=1
--- FAIL: TestReviewBindingsClassifiesCurrentShiftedAndAmbiguousSelectors
    binding_test.go:52: reviews = []automation.BindingReview(nil), want the four board selectors
--- FAIL: TestBindingChangesPauseOnlySelectorsThatMustBeRebound
    binding_test.go:172: shifted binding did not pause the rule: []automation.PendingChange(nil)
--- FAIL: TestRebindColumnChangesOnlyTheReviewedSelector
    binding_test.go:217: rebuilt rule = automation.Rule{ID:"", ...}
--- FAIL: TestParseBoardSelectorKeepsPathsThatContainHashes
    binding_test.go:281: ParseBoardSelector("board:/vault/Board.md#12") = ("", 0, false), want ("/vault/Board.md", 12, true)
```

The host and UI suites were written before their implementations and first
failed to compile on the missing review/rebind API. Their behavioral edge was
then confirmed by mutation: removing the binding pause made
`TestReviewRuleBindingsFindsAShiftedSelectorAndPausesDispatch` report that "a
stale selector ran its script 1 time(s)"; removing the rules-revision guard made
`TestRebindRefusesAReviewedRulesRevisionThatWasSuperseded` apply a superseded
revision; removing the board-revision guard made
`TestRebindRefusesAReviewThatChangedSinceItOpened` accept a changed board; and
removing the `Enabled` guard made
`TestRebindDoesNotEnableUnacknowledgedAutomation` enable the workspace. Each
mutation was restored and the suite reran green.

## Green verification (observed 2026-12-14)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages pass
go test -race ./... -count=1                # all packages pass
GOOS=darwin GOARCH=arm64 go build -o /tmp/crow-bindings-darwin-arm64 ./cmd/crow
GOOS=linux GOARCH=arm64 go build -o /tmp/crow-bindings-linux-arm64 ./cmd/crow
GOOS=linux GOARCH=amd64 go build -o /tmp/crow-bindings-linux-amd64 ./cmd/crow
```

Coverage added:

- [`automation/binding_test.go`](../../tui/internal/automation/binding_test.go):
  current/shifted/ambiguous/unresolved classification, duplicate occurrence
  labels, an unavailable board without a suggestion, an in-place rename that is
  not treated as a shift, pause records, selector parsing with `#` in a path,
  a rewrite that preserves other rules and comments, and refusals for unknown
  rules, changed selectors and empty targets.
- [`host/binding_test.go`](../../tui/internal/host/binding_test.go): the shifted
  review suggestion, a stale selector recorded as **Skipped** without running
  its script, the rebound selector running once afterwards, acknowledgment
  carry-forward, no enablement for an unacknowledged workspace, refusals for a
  superseded rules revision, a board revision that changed after review, and a
  pending external rule edit, an unreadable board, and a review that writes
  nothing.
- [`ui/binding_test.go`](../../tui/internal/ui/binding_test.go): the full
  keyboard flow with two cancellation points, duplicate-heading chooser labels
  and explicit second-occurrence choice, a blocked review while rule changes
  need acknowledgment, menu counts that do not treat binding pauses as
  acknowledgment, and non-board rules staying out of the review.
- [`cmd/crow/bindings_pty_test.go`](../../tui/cmd/crow/bindings_pty_test.go):
  the real binary through the real key path.

### Real PTY (macOS ARM64)

The PTY test starts the actual TUI at 120×30 with `NO_COLOR=1`, a disposable
board, a disposable `rules.yaml` and an isolated workspace whose acknowledgment
was seeded as enabled. The board is shifted after the workspace is saved. The
test sent `Space u b`, saw `Rule bindings` / `heading moved` / `Build handoff`,
opened the chooser, escaped and reread `rules.yaml` unchanged, reopened it,
confirmed, and observed `Rebind automation column`, `No automation runs` and
`Rebound`. It then verified the rewritten selector and recorded heading, the
unchanged board bytes, the carried-enabled acknowledgment and an empty run
ledger, and quit with `q`. Duration: 0.82 s.

The first run exposed that a modal frame does not display the transient status
message, so the test now asserts the modal's visible copy and the rules bytes
instead of a message that only the board screen shows. Remaining UX detail: the
binding modal has no separate status strip, and message-only feedback after a
cancel is visible only once the modal closes.

## Precise remaining gaps and limitations

1. **Same-title duplicate shifts can still hide.** Column selectors are source
   line indices, and the rule records only a heading name. If a board with
   duplicate headings shifts such that the old selector lands on a *different*
   column with the *same* heading text, the review classifies it as current.
   Detecting that would need a stored occurrence or content fingerprint beside
   the selector. Rebinding writes the selector explicitly, so the next shift
   follows the same rule.
   **Update 2026-12-15:** the [duplicate-heading binding
   handoff](2026-12-15-terminal-duplicate-heading-bindings-evidence.md) adds an
   explicit occurrence fingerprint; duplicate layouts now pause for review. An
   identical swap that preserves the occurrence and count remains undetectable.
2. **A heading renamed on its own line is `unresolved`, not silently accepted.**
   The selector identity is stable, but the recorded name is gone, so the review
   asks for confirmation and lists the current column. Rebinding to the same
   selector records the new name.
3. **Polling and reads.** Each status or dispatch pass that includes board rules
   reads those board files once per distinct path; there is still no filesystem
   event subscription. The review also loads them synchronously when it opens,
   so a very large rules file or a slow network path would add latency to status,
   dispatch and opening the review.
4. **The rewrite normalizes YAML layout.** Comments and unrelated rules survive
   the decode → node edit → re-encode round trip and the result is re-decoded
   and diffed before writing, but blank lines between rules and unusual layout
   may change. No script or board content is touched.
5. **No rule configuration editor beyond rebinding.** Creating, deleting,
   reordering, enabling and editing actions/matches of rules still requires the
   plaintext `rules.yaml`. This slice only reviews and rebinds an existing
   board-column selector.
6. **Platform evidence.** The real PTY run was macOS ARM64; the Linux ARM64 and
   AMD64 binaries cross-built only. No live script, provider, T3 project,
   production workspace or OS registration was used. The concurrent-writer race
   between the final revision check and rename remains the documented
   `safeio` limit for non-cooperating writers.

## Independent verification

The real keyboard rebind test passed on Linux ARM64 and AMD64. Opening,
cancelling, and confirming the review produced the expected rules changes
without dispatching automation or rewriting the board. The review now renders
rule details and their revision from the same rules snapshot, so a concurrent
rules edit cannot make the panel pair details with a different revision.
