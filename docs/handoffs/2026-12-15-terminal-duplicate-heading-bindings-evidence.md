# Terminal duplicate-heading automation bindings — evidence

Status: board-column automation rules now record a bounded duplicate-heading
occurrence fingerprint beside the selector. An external shift or replacement
that puts another identically named column on the old line pauses the rule and
requires an explicit review instead of dispatching against the wrong column.
Older rules that bind one of several identically named headings without a
fingerprint pause conservatively. Assignment and rebinding write the fingerprint
through the existing revision-checked YAML edit; no review, assignment or rebind
enables, claims, dispatches or runs anything.

Date: 2026-12-15

Related: [column automations](../specs/2026-12-04-column-automations.md),
[product spec](../../SPEC.md) §15, [terminal Crow](../specs/2026-12-14-terminal-crow.md),
[binding rebind evidence](2026-12-14-terminal-binding-rebind-evidence.md),
[observation evidence](2026-12-14-terminal-observation-evidence.md),
[ADR 020](../adr/020-duplicate-heading-automation-bindings.md), and the
[terminal parity audit](../TERMINAL-PARITY.md).

## The remaining defect

Board-column selectors are source line indices scoped to one board revision, and
a rule recorded only the selector and heading name. A board with duplicate
headings could shift so the old selector landed on a **different** column with
the **same** heading text. `ReviewRuleBindings` then classified the binding as
`current`, and dispatch matched the rule against the wrong column. The previous
handoff recorded this as the “same-title duplicate shifts can still hide” gap.

The board parser still has no durable column identity: Obsidian Kanban columns
are plain level-two headings. Card content legitimately moves and changes, so a
content hash would pause the rule on every normal card arrival. The delivered
identity is therefore bounded and explicit:

| Recorded pair | Current duplicate layout | Classification |
| --- | --- | --- |
| occurrence `2 of 2` | selector reaches `1 of 2` | **shifted** when exactly one column holds occurrence 2; otherwise **ambiguous** |
| occurrence `1 of 2` | the board now has `1 of 3` | **ambiguous**; the duplicate count changed |
| occurrence `1 of 2` | only one heading of that name remains | **ambiguous**; continuity cannot be proven |
| no fingerprint | one heading of that name | current, unchanged older behavior |
| no fingerprint | several headings of that name | **ambiguous**; older rule needs review |
| no recorded heading name | several headings | **ambiguous**; older rule needs review |

Every non-current state joins the existing `PendingChange` binding pauses, so a
matching event is recorded **Skipped** with the rebind reason. No state retargets
or rewrites a rule on its own.

## Delivered paths

- [`tui/internal/automation/rules.go`](../../tui/internal/automation/rules.go) —
  optional `columnOccurrence` / `columnOccurrences` rule fields.
- [`tui/internal/automation/binding.go`](../../tui/internal/automation/binding.go) —
  duplicate-heading classification, resolved occurrence labels, fingerprint
  recording in the verified YAML rewrite, and explicit refusals for incomplete
  targets.
- [`tui/internal/automation/columnedit.go`](../../tui/internal/automation/columnedit.go) —
  assignment records the pair for a board column and clears it for Inbox and
  workspace identities.
- [`tui/internal/host/binding.go`](../../tui/internal/host/binding.go) — derives
  the target occurrence from the exact reviewed board revision before rebinding.
- [`tui/internal/host/automation_config.go`](../../tui/internal/host/automation_config.go) —
  the rules-screen column chooser carries the occurrence pair, and resolution
  re-derives it from the reviewed board.
- [`tui/internal/ui/bindings.go`](../../tui/internal/ui/bindings.go) — the review
  states the resolved duplicate occurrence. The keyboard flow, chooser labels
  and confirmation are otherwise reused unchanged.

`rules.yaml` stays version 1. Older Crow readers ignore the new optional keys;
new Crow readers treat their absence as “no fingerprint”.

## Test-first red evidence (observed)

The rule fields were added first as data plumbing, then the behavior tests were
run against the unchanged classification:

```text
cd tui && go test ./internal/automation -run 'TestReviewBindings' -count=1
--- FAIL: TestReviewBindingsDetectsAStoredOccurrenceThatLandedOnTheOtherIdenticalHeading
    state = "current", want "shifted" for a different identical heading
--- FAIL: TestReviewBindingsRequiresAnExplicitReviewForAProvenOccurrenceMatch
    legacy duplicate review = ... State:"current" ... want ambiguous
--- FAIL: TestReviewBindingsPausesWhenAnotherIdenticalHeadingChangesTheFingerprint
    state = "current", want "ambiguous" when a new identical heading appears
--- FAIL: TestReviewBindingsPausesWhenTheOnlyRemainingIdenticalHeadingMayBeAnotherColumn
    state = "current", want "ambiguous" when duplicate head continuity is unproven
```

The host dispatch and assignment edges were confirmed by temporary mutations
after their tests passed:

```text
# Treat every same-title match as current again:
--- FAIL: TestReviewRuleBindingsPausesASameTitleDuplicateShiftAndRebindsExplicitly
    review items = []automation.BindingReview(nil), want the duplicate-heading rule
--- FAIL: TestReviewRuleBindingsPausesALegacyDuplicateHeadingBinding
    review items = []automation.BindingReview(nil), want the unproven duplicate binding

# Stop writing the fingerprint during assignment:
--- FAIL: TestAssignRuleColumnRecordsTheDuplicateHeadingOccurrence
    the edit would change another rule; no file was written
```

Each mutation was restored and the suite reran green.

## Behavior coverage

- [`automation/binding_test.go`](../../tui/internal/automation/binding_test.go):
  a stored occurrence that lands on another identical heading, a proven
  occurrence match, the duplicate-count change, the “one heading remains”
  uncertainty, legacy duplicate bindings, fingerprint recording on rebind, and
  refusal of incomplete or mismatched targets.
- [`automation/columnedit_test.go`](../../tui/internal/automation/columnedit_test.go):
  assignment writes the occurrence pair and repeats are refused.
- [`host/binding_test.go`](../../tui/internal/host/binding_test.go): a same-title
  duplicate shift pauses dispatch as **Skipped** and runs no script, an explicit
  choice rewrites the selector and occurrence, carries the enabled
  acknowledgment, leaves the board bytes unchanged and then runs once; a legacy
  duplicate binding pauses and an explicit choice recovers it without
  re-enabling anything. Existing shifted, unreadable-board, superseded-revision
  and write-nothing tests still pass.
- [`host/rules_control_test.go`](../../tui/internal/host/rules_control_test.go):
  the second of two identical headings is assigned with its occurrence and does
  not immediately demand a rebind.
- [`ui/binding_test.go`](../../tui/internal/ui/binding_test.go): the explicit
  duplicate-heading choice records `2 of 2` through the real keyboard flow.

## Green verification (observed 2026-12-15)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages pass
go test -race ./... -count=1                # all packages pass
GOOS=darwin GOARCH=arm64 go build -o /tmp/crow-dupbind-darwin-arm64 ./cmd/crow
GOOS=linux GOARCH=arm64 go build -o /tmp/crow-dupbind-linux-arm64 ./cmd/crow
GOOS=linux GOARCH=amd64 go build -o /tmp/crow-dupbind-linux-amd64 ./cmd/crow
```

The behavior tests use disposable boards, `rules.yaml` files, workspaces and
temporary automation folders only. No production notes, live workspace, script,
provider, T3 project or OS registration was used. The existing
`TestColumnBindingRebindInARealPTY` ran as part of the `cmd/crow` package and
still passes; no new PTY scenario was added for the duplicate case.

## Precise remaining gaps and limitations

1. **Identical swap can still hide.** If two columns with the same heading swap
   places while preserving both the occurrence and the total duplicate count,
   selector, heading and occurrence fingerprint still match. Distinguishing that
   needs a content fingerprint, and card content is not stable enough to use as
   one without pausing normal card movement. The review does not pretend to
   detect it.
2. **Conservative noise on count changes.** A new identical heading appearing
   elsewhere, even if it cannot have moved onto the selector, makes the binding
   **ambiguous** until the user reviews it. This is intentional: the duplicate
   layout changed and continuity is bounded.
3. **No automatic migration.** Older rule documents are not rewritten; a rule
   that binds a duplicate heading simply pauses until explicitly reviewed. Unique
   legacy bindings keep running.
4. **No live Linux PTY.** The Linux ARM64 and AMD64 binaries cross-built only.
   The real-PTY run was macOS ARM64 and predates the duplicate scenario.
5. **Non-cooperating writers.** The final `safeio` revision check and write still
   have the documented external-writer window; this slice narrows the automated
   retarget risk, not the generic file race.
6. **Other review ambiguities.** A renamed heading, a missing board, or a
   duplicate board rename still uses the existing prompts. A chooser for
   ambiguous board renames or duplicate task titles remains open.

## Independent verification

The keyboard-driven binding review and rebind test passed in a Linux ARM64
container. It checks that cancelling leaves the rules unchanged and confirming
updates the reviewed selector without dispatching a script or changing the board.
