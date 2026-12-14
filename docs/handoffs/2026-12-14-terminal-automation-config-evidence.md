# Terminal automation rule and script editing — evidence

Status: keyboard-accessible rule inspection, guarded external-editor saving for
`rules.yaml` and the split plaintext script editor beside an explicitly started
interactive shell are implemented and tested; a visual assign/enable/reorder
surface remains open.

Superseded 2026-12-14: the [rule controls
evidence](2026-12-14-terminal-rule-controls-evidence.md) adds keyboard
assignment, enable/disable, reordering and missing-script creation. The
revision and acknowledgment boundaries described here still apply.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[column automations](../specs/2026-12-04-column-automations.md),
[ADR 018](../adr/018-terminal-automation-configuration-editing.md),
[binding rebind evidence](2026-12-14-terminal-binding-rebind-evidence.md),
[automation host evidence](2026-12-14-terminal-automation-host-evidence.md),
and [terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/ui/rules.go`](../../tui/internal/ui/rules.go) — the
  `ModeRules` screen. It lists each configured rule with its stable column,
  event, action, Enabled/order state, completion behavior, resolved script path,
  exact script revision and pending-acknowledgment state. Keys: `↑↓`/`j k`
  move, `Enter`/`s` open the selected script in the split editor, `e` edit
  `rules.yaml`, `a` acknowledge, `r` reload, `Esc`/`q` close. The split editor
  itself is [`script_editor.go`](../../tui/internal/ui/script_editor.go); see
  the [split editor evidence](2026-12-14-terminal-automation-split-evidence.md).
- [`tui/internal/host/automation_config.go`](../../tui/internal/host/automation_config.go)
  — `RuleCatalog`, `SaveAutomationRules` and `SaveAutomationScript`. The catalog
  is read-only. A save validates the rules YAML, checks the exact reviewed
  revision, requires a script to still be referenced by the reviewed rules and
  never acknowledges or dispatches.
- [`tui/internal/ui/automation.go`](../../tui/internal/ui/automation.go),
  [`leader.go`](../../tui/internal/ui/leader.go),
  [`palette.go`](../../tui/internal/ui/palette.go) and
  [`actions.go`](../../tui/internal/ui/actions.go) — `Space u r`, the full
  action-menu row **Rules and scripts…**, the palette command and the keyboard
  help line.
- [`tui/internal/automation/executor.go`](../../tui/internal/automation/executor.go)
  — a configured folder-relative script is resolved against the executor's
  working directory when no interpreter is set. Previously a bare name was
  looked up only on `PATH`.

The editor target is always an isolated draft under `drafts/`, never the live
rules or script file. Cancelling, an external change, invalid YAML or a stale
rules revision leaves the draft in place and the live source untouched. Script
editing is limited to the configured automation folder, even when a rule
references an outside path.

## Boundaries preserved

- Opening the screen, opening a script, or cancelling records no baseline,
  acknowledgment, run or event claim.
- A successful save does not acknowledge the new text. Affected rules remain
  **Skipped** until the user acknowledges the exact new rules and shared-script
  revisions from the same screen; the existing confirmation and revision check
  are reused.
- A shared script edit pauses every rule that references it. Folder-relative
  references are resolved before the pause match, so a rule written as
  `inbox.sh` is paused when `…/automation/inbox.sh` changes.
- No process is launched by opening or saving. The only executable in the new
  tests is a disposable text-editor fixture and a marker script that is never
  dispatched.
- No production workspace, note, script, provider, T3 project or installation
  was used or changed.

## Observed red before implementation

The first test run failed to build against the intended behavior API:

```text
internal/ui/rules_test.go:72: undefined: ModeRules
internal/ui/rules_test.go:73: model.rules undefined
internal/ui/rules_test.go:130: model.automationEdit undefined
internal/host/rules_test.go:43: h.RuleCatalog undefined
internal/host/rules_test.go:84: h.SaveAutomationScript undefined
internal/host/rules_test.go:141: h.SaveAutomationRules undefined
```

After the first implementation, the host test exposed a real pause bug for
folder-relative scripts:

```text
--- FAIL: TestSaveAutomationScriptRequiresAConfiguredRuleAndExactSourceRevision
    rules_test.go:122: an unacknowledged saved script ran
```

A rule stored `script: inbox.sh` while the acknowledgment recorded the absolute
script revision. The change detector compared only the raw strings, so the rule
was not paused. `scriptPauseRules` now adds every rule whose raw or
folder-resolved script matches the changed file.

The script conflict test also showed that a modal screen's fixed status line hid
the save result. The rules screen now surfaces its own message; the conflict
test then passed with the external file preserved and the local draft kept.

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

Seventeen new behavior tests cover: the rule list and exact script resolution
without enabling; script save from the selected rule; no dispatch or execution
on save; pending acknowledgment after a save; external script and rules
revision conflicts; rules edit and pending revision; invalid rules rejection
with the draft kept and explicitly discardable; initial `rules.yaml` creation;
explicit acknowledgment returning to the rules screen; leader, action-menu and
palette reachability; catalog revisions; unreferenced-script and stale-revision
refusal; scripts outside the automation folder listed but not editable; rules
save validation; shared relative script pause; and folder-relative direct
script execution.

## Disposable terminal evidence

```text
go test ./cmd/crow -run 'TestRuleAndScriptEditingInARealPTY|TestRuleReviewFitsNarrowPTY' -count=1 -v
--- PASS: TestRuleAndScriptEditingInARealPTY (0.87s)
--- PASS: TestRuleReviewFitsNarrowPTY (0.71s)
```

The normal-size run started the real terminal binary in a PTY at 120×30 against
a temporary workspace, `rules.yaml`, `inbox.sh` marker fixture and a temporary
`$EDITOR` shell script. It opened `Space u r`, confirmed the rule and manual
completion text, edited the script, observed **Saved inbox.sh** and no marker,
acknowledged the exact revision, edited `rules.yaml`, observed **Saved
rules.yaml**, confirmed the edited rule decoded and no marker existed, then
quit. The persisted workspace had no runs and its acknowledged rules revision
stayed behind the edit; the edit was not silently approved.

The narrow run started a separate disposable instance at 32×14, opened
`Space u r`, rendered the rules screen and selected rule within 14 lines, and
quit. It created no script and started no action.

## Remaining work and honest limits

- The script now opens in the in-app split editor; the external editor is kept
  for `rules.yaml`. The split editor's behavior, shell start and remaining
  limits are recorded in the
  [split editor evidence](2026-12-14-terminal-automation-split-evidence.md). The
  script-editing steps in the PTY run below describe the earlier external-editor
  slice and are superseded by that note.
- Rule assignment, enable/disable and ordering are edited as the documented
  versioned YAML rather than through dedicated visual controls.

Superseded 2026-12-14: dedicated keyboard controls now exist in the rules
screen; see the [rule controls
evidence](2026-12-14-terminal-rule-controls-evidence.md).
- A missing script cannot be created from the rules screen; the screen names
  the missing path and asks the user to create it outside Crow or edit the
  rule. A missing `rules.yaml` can be created from an empty draft.

Superseded 2026-12-14: a missing referenced script inside the automation folder
can now be created from the guarded split editor. Outside-folder scripts remain
non-editable.
- No Linux PTY run was made for this slice. The platform-independent Go, race,
  vet and cross-build checks passed.
- Live T3 project/model validation, filesystem event subscriptions and the
  other limits recorded by the automation host and binding handoffs are
  unchanged.
- No PR, commit, push, installation, URL registration or production-data change
  was made.

## Independent verification

Linux ARM64 and AMD64 container PTYs passed script editing, exact revision
acknowledgment, rules editing and the 32×14 review screen. The fixtures
verified that editing did not run the script.

The current host snapshots pending changes at the start of an ordered
dispatch. A later action in the same batch still needs a fresh check if
rules or scripts change while an earlier action is in flight. That boundary
is being addressed separately.
