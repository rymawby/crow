# Terminal rule assign, enable and reorder controls — evidence

Status: keyboard column assignment, enable/disable and one-position reordering,
plus missing-script creation through the guarded split editor, are implemented
and tested. The changes use the exact reviewed rules revision, preserve
unrelated YAML, and never acknowledge, enable workspace-wide or dispatch.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[column automations](../specs/2026-12-04-column-automations.md),
[ADR 018](../adr/018-terminal-automation-configuration-editing.md),
[rule and script editing](2026-12-14-terminal-automation-config-evidence.md),
[split editor](2026-12-14-terminal-automation-split-evidence.md),
and the [terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/ui/rules.go`](../../tui/internal/ui/rules.go) — `ModeRules`
  gains `t` (toggle enabled), `J`/`K` (move one position) and `c` (column
  chooser). Every change opens an explicit confirmation that names the rule and
  says nothing runs. The cursor follows the edited rule after a reorder.
- [`tui/internal/automation/columnedit.go`](../../tui/internal/automation/columnedit.go)
  — targeted YAML-node edits for enablement, column assignment and reordering.
  Comments, unknown fields and unrelated rules are preserved. Reordering swaps
  the two moved rules' sequence positions; rules that already carry an explicit
  `order` are updated to their new positions, while rules using the default
  file position are untouched.
- [`tui/internal/host/automation_config.go`](../../tui/internal/host/automation_config.go)
  — `RuleColumnChoices`, `AssignRuleColumn`, `SetRuleEnabled`, `MoveRule` and
  `CreateAutomationScript`, all behind exact `rules.yaml` revision checks.
  Board choices are revalidated against the reviewed board revision. A missing
  script is created with `O_EXCL` only when it is still referenced and inside
  the automation folder.
- [`tui/internal/ui/script_editor.go`](../../tui/internal/ui/script_editor.go)
  — a missing editable script opens an empty split buffer. Nothing is written
  until `ctrl+s`; a rules or file revision conflict keeps the buffer and the
  existing file.
- Behavior tests: [`columnedit_test.go`](../../tui/internal/automation/columnedit_test.go),
  [`rules_control_test.go`](../../tui/internal/host/rules_control_test.go) and
  [`rule_controls_test.go`](../../tui/internal/ui/rule_controls_test.go). The
  real-terminal fixture is
  [`rule_controls_pty_test.go`](../../tui/cmd/crow/rule_controls_pty_test.go).

## Boundary preserved

- Opening the rules screen or the column chooser writes nothing.
- Each edit requires the exact rules revision shown on the screen. A changed
  external version is reported as a conflict and is never overwritten.
- A successful edit records no acknowledgment. The affected rules remain
  **Skipped** until `a` confirms the exact new rules and script revisions, so a
  disable, reorder or assignment cannot silently enable workspace-wide
  automation.
- No edit dispatches an event, starts a script or starts a T3 action. Tests
  assert zero executor calls and zero recorded runs.
- The column chooser offers Inbox, the fixed workspace statuses and columns of
  locally known readable marked Kanban boards. It does not scan a vault.
- Missing-script creation is not a general file write: the path must be
  referenced by the reviewed rules and inside the automation folder. An
  existing file or changed rules is a conflict.

## Observed red before implementation

The first test run failed to build against the intended behavior API:

```text
internal/automation/columnedit_test.go:51: undefined: SetRuleEnabled
internal/automation/columnedit_test.go:85: undefined: MoveRule
internal/automation/columnedit_test.go:124: undefined: AssignRuleColumn
internal/host/rules_control_test.go:67: h.SetRuleEnabled undefined
internal/host/rules_control_test.go:168: h.RuleColumnChoices undefined
internal/host/rules_control_test.go:243: h.AssignRuleColumn undefined
internal/ui/rule_controls_test.go:134: model.rules.choosing undefined
internal/ui/rule_controls_test.go:181: model.script.creating undefined
```

After the first implementation, the missing-script host and UI tests exposed a
real containment bug on macOS. `t.TempDir()` lives under `/var`, whose real path
is `/private/var`. The folder resolved through its symlink, but a **missing**
script path did not, so `scriptEditable` classified it as outside the folder:

```text
--- FAIL: TestCreateAutomationScriptRequiresAReferencedMissingPathInsideTheFolder
    the configured script is outside the automation folder; edit it outside Crow
--- FAIL: TestRulesScreenCreatesAMissingScriptInTheGuardedSplitEditor
    mode = 13, script = nil, want the guarded split editor
```

`automation.CanonicalPath` now resolves the nearest existing ancestor for a
missing path, so a missing script inside a symlinked folder is recognized as
inside that folder without weakening the boundary. The tests then passed.

## Green verification

```text
cd tui
gofmt -l internal/automation internal/host internal/ui cmd/crow   # no output
go vet ./...                                                      # pass
go test ./... -count=1                                            # all packages ok
go test -race ./... -count=1                                      # all packages ok
GOOS=linux  GOARCH=amd64 go build ./... && \
GOOS=darwin GOARCH=arm64 go build ./...                           # cross-build-ok
```

Behavior tests cover: enabling only the selected rule; reordering effective
order with interleaved explicit order values while leaving other rule fields
untouched; assignment to a workspace column; board identity, duplicate headings
and board-revision refusal; stale rules revision refusal; preserved comments and
unknown fields; missing-script creation, mode, exclusivity and acknowledgment;
refusal of unreferenced and outside-folder paths; no execution or recorded run
for any edit; and the UI confirmations, chooser and conflict message.

## Disposable terminal evidence

```text
go test ./cmd/crow -run 'TestRuleControlsInARealPTY|TestRuleReviewFitsNarrowPTY' -count=1 -v
--- PASS: TestRuleControlsInARealPTY (1.00s)
--- PASS: TestRuleReviewFitsNarrowPTY (0.93s)
```

The 120×30 run started the real terminal binary against a temporary workspace
and automation folder. It opened `Space u r`, created a missing script from the
split editor with `ctrl+s`, enabled the rule, assigned it to Work, moved it in
order, and confirmed the decoded YAML. A marker script referenced by the other
rule was never touched, no run was recorded, and the workspace acknowledgment
stayed behind the edits. The 32×14 run opened the rules screen and the new
column chooser within 14 lines, then opened the split editor.

## Remaining limits

- The chooser lists only boards the terminal workspace already knows (current,
  open, recent, standalone-view and rule-referenced boards). It does not scan a
  vault for new boards.
- A board renamed or restructured after assignment still pauses through the
  existing binding review; the assignment surface is not a substitute for it.
- The controls edit the same plaintext YAML contract as the external editor.
  Comments and unknown fields survive, but the encoder may normalize unrelated
  formatting such as blank lines or quoting style.
- A script path missing from both disk and the rules reference cannot be
  created; the rule must name it first, and outside-folder scripts stay
  non-editable.
- No acknowledgment is carried through a disable or reorder, so automation
  stays paused until the user reviews the new revision even when the change
  reduces risk.
- No Linux PTY run was made for this slice; the platform-independent Go, race,
  vet and cross-build checks passed.
- No production workspace, note, script, provider, T3 project or installation
  was used or changed. Nothing was committed, pushed or opened as a PR.

## Independent Linux verification

The real rules-control and narrow-review terminal tests passed on Linux
ARM64 and AMD64. They exercised creating the missing script, toggling,
assigning, and reordering rules and checked that the fixture script was
never executed by the editor. The 32×14 terminal displayed the chooser.
