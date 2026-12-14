# Terminal automation and manual T3 host integration — evidence

Status: portable host orchestration, committed-event hooks, headless CLI and
automation/T3 UI methods are implemented and tested; shared-file UI routing is
specified here but intentionally not edited by this track.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[column automations](../specs/2026-12-04-column-automations.md),
[manual T3 handoff](../specs/2026-12-14-manual-t3-handoff.md),
[terminal agents domain evidence](2026-12-14-terminal-agents-evidence.md),
[terminal ingress evidence](2026-12-14-terminal-ingress-evidence.md), and
[terminal parity audit](../TERMINAL-PARITY.md).

## Delivered paths

- [`tui/internal/host`](../../tui/internal/host) — one orchestration boundary
  over the existing automation, handoff, workspace, ingress and filing packages.
  It owns first-run baseline/permission, exact-revision acknowledgment,
  committed-event claim-before-dispatch, persisted run records, polling and
  manual-start/draft/completion.
- [`tui/internal/automation/changes.go`](../../tui/internal/automation/changes.go)
  — a baseline no longer grants execution permission. `Baselined` records the
  observed revision; `Enabled` is set only by an explicit acknowledgment.
  `EnablementChanges` pauses rules until that step.
- [`tui/internal/ingress`](../../tui/internal/ingress/ingress.go) — optional
  `Service.Committed` hook that runs exactly once after a new Inbox row is
  durable. A hook failure is reported as `Result.Warning`; it never rolls the
  capture back.
- [`tui/internal/filing`](../../tui/internal/filing/filing.go) — committed hooks
  for workflow and board filing with the destination identity, plus a warning
  path that keeps the filed row.
- [`tui/internal/cli`](../../tui/internal/cli/automation.go) — headless
  `automation`, `settings` and `t3` commands. Capture and filing commands install
  the committed hooks, so automation works with the TUI closed.
- [`tui/internal/workspace/workspace.go`](../../tui/internal/workspace/workspace.go)
  — focused orthogonal fields only:
  `Automation automation.Ledger`, `AutomationFolder`, `T3ProjectsPath`,
  `T3CLIPath`. Filter, view, board and Inbox fields were not replaced.
- [`tui/internal/ui/automation.go`](../../tui/internal/ui/automation.go) and
  [`tui/internal/ui/t3.go`](../../tui/internal/ui/t3.go) — new methods and tests
  only. Existing `model`, `actions`, `board`, `leader`, `palette`, `inbox`,
  `detail` and `render` files were not edited.

No package enables automation on its own. No test launches a live T3 project,
provider, external service or user script. The only spawned process in the new
tests is an isolated fixture shell script in the cross-process CLI test; it
writes one local marker file, inherits no project/agent configuration and is
removed with the temporary directory.

## Baseline, permission and external changes

The first host observation writes a baseline of the exact `rules.yaml` text and
script revisions, with `baselined: true` and `enabled: false`. A baseline is not
permission: every configured rule is **Skipped** until the user explicitly
acknowledges the exact valid revision. This prevents a migrated or pre-existing
rule folder from silently executing scripts.

`Acknowledge` is refused when the current rules are invalid. A valid external
rule or shared-script edit produces a pending change; affected rules are skipped
until the next exact acknowledgment. An already-running action continues. A
skipped event is never replayed automatically.

## Committed event identities

| Committed transition | Card key | Column identity | Revision input |
| --- | --- | --- | --- |
| New Inbox capture | `inbox:<item id>` | `inbox` | Inbox item id |
| Workspace filing | `workspace:<membership id>` | `workflow:<status>` | Inbox item id |
| Board filing | `board:<canonical path>#<item id>` | `board:<canonical path>#<column id>` | Inbox item id |

Event title, origin, tags, Linkage plugin/type and scalar front matter are data
bindings. They never become executable names or arguments. A title containing
`$(...)`, quotes or spaces is passed in the versioned event JSON on stdin.

Dispatch order is: persist the event claim under the workspace lock, reload the
latest workspace, evaluate rules, await scripts, start T3 only through the
configured launcher, then persist the run records. The claim is persisted before
a side effect, so two cooperating processes dispatch the same observed change at
most once. A crash between claim and run-record write loses that action rather
than replaying it.

## CLI surface

```text
crow automation status [--json]
crow automation acknowledge [--json]
crow automation dispatch --column <id> --card <key> --title T --revision R
                    [--kind added|edited|removed] [--origin O] [--tags a,b]
                    [--note PATH] [--link-plugin P] [--link-type T]
                    [--rule ID] [--json]
crow automation poll [--json]
crow automation complete --run <id> [--json]

crow settings show [--json]
crow settings set [--automation-folder DIR] [--t3-projects PATH]
                    [--t3-cli PATH] [--json]

crow t3 draft --project <id> [--title T] [--payload TEXT] [--json]
crow t3 start --project <id> --card <key> [--column ID] [--title T]
                    [--payload TEXT] [--board-title TEXT]
                    [--board-revision REV] [--json]
crow t3 status [--json]
crow t3 complete (--card <key> | --card-id <id> --board <path>) [--json]
crow t3 poll [--json]
```

`t3 draft` returns the `t3code://new` URL and text without launching or writing a
run. `t3 start` is the only start path and records confirmed tracking. `t3
complete` clears Crow tracking without stopping the thread. `automation
complete` is the explicit user completion for a manual script or tracked task.

## Exact minimal UI hooks

These are the only shared-file edits needed to expose the tested methods. They
are listed here rather than applied because board/filter/ingress tracks own
those files.

### 1. Capture committed hook

In `internal/ui/inbox.go`, `inboxService()`:

```go
func (m *Model) inboxService() ingress.Service {
	return ingress.Service{
		WorkspacePath:   m.workspacePath,
		StagingRoot:     m.stagingRoot,
		AttachmentsRoot: m.attachments,
		Now:             m.now,
		Committed:       m.automationCaptureCommitted,
	}
}
```

`automationCaptureCommitted` matches `func(ingress.Committed) error`.

### 2. Filing committed hooks

In `internal/ui/inbox.go`, `requestInboxFile`:

```go
result, err = filing.ToBoardAtRevisionWithHook(
	m.ws, m.workspacePath, target.itemID, target.boardPath,
	target.columnIndex, m.ws.CaptureFolder, m.now(),
	m.board.snapshot.Revision, m.automationFilingCommitted,
)
// ...
result, err = filing.ToWorkflowWithHook(
	m.ws, m.workspacePath, target.itemID, target.workflow,
	m.ws.CaptureFolder, m.now(), m.automationFilingCommitted,
)
```

The existing `Result.Warning` should be shown as a non-fatal message; the Inbox
row is already durable.

### 3. Space / action menu rows

At the end of `contextActions()` in `internal/ui/actions.go`:

```go
items = append(items, m.automationContextActions()...)
items = append(items, m.t3ContextActions()...)
```

At the start of `runAction(id)` in the same file:

```go
if m.runAutomationAction(id) || m.runT3Action(id) {
	return nil
}
```

The new rows include automation status, acknowledge, eligible rerun rows,
`Mark automation complete`, both T3 modes, `Mark T3 Code complete` and thread
refresh. Unavailable T3 choices stay visible with their guidance.

### 4. Leader rows

In `openLeader()`, seed availability from the new rows before building `root`
(this snippet needs the `handoff` import):

```go
for _, item := range append(m.automationContextActions(), m.t3ContextActions()...) {
	available[item.ID] = item.Enabled
}
root = append(root,
	leaf("a", "Automation status", "automation-status"),
	leaf("k", "Acknowledge automation…", "automation-acknowledge"),
	leaf("t", "T3 Code: Start and track…", "t3-mode:"+string(handoff.ModeStartAndTrack)),
	leaf("d", "T3 Code: Prepare draft…", "t3-mode:"+string(handoff.ModePrepareDraft)),
)
```

The T3 mode rows build a project action menu from `t3ProjectChoices`; choosing
one project calls `m.t3StartWith(nil, mode, project.ID, title, payload)`. For
Prepare draft the host method prepares the URL and `runT3Action` opens it through
the existing explicit opener. Choosing a mode alone never starts a run; the
project row is the second explicit confirmation.

### 5. Card and task indicators

In `renderWorkspaceScreen` and `renderBoardScreen`, render the non-empty label
beside each card/task:

```go
if label := m.workspaceCardIndicator(card); label != "" {
	// append the accessible in-progress label
}
if label := m.boardTaskIndicator(column.ID, item); label != "" {
	// append the accessible in-progress label
}
```

`t3AttachedIndicator()` is the same label for the current selection.
`t3DetachedIndicators(cardID)` keeps a board run visible after an external board
edit; those runs remain clearable through T3 completion.

### 6. Movement guard

Before applying any in-app move:

```go
key := "workspace:" + card.Membership.ID            // workspace move
key = handoff.BoardKey(m.board.path, item.ID)      // board move
if m.automationBlocksMovement(key) {
	m.setMessage("An automation or T3 Code run is in progress; movement is blocked.", true)
	return
}
```

Apply the same guard in `moveSelected`, `moveSelectedTo`, `moveBoard` and
`moveBoardToColumn`. Do not guard a configurable rule that is not active. A
completed or manually cleared run releases the guard.

### 7. Settings and status

Use `m.automationStatusLines()` for a status/detail surface and the CLI
`settings show|set` commands for configuration. `settings set` never enables
automation; `automation acknowledge` is the explicit permission action.

## Observed red before implementation

The new behavior tests were written first against typed stubs returning zero
values, so the first failures were assertions rather than missing symbols.

```text
--- FAIL: TestBaselineRecordsRevisionWithoutGrantingExecutionPermission
    permission_test.go:12: baseline was not recorded
--- FAIL: TestAcknowledgeGrantsPermissionAndLaterExternalEditsPause
    permission_test.go:45: acknowledgment = {RulesText: RulesRevision: ScriptRevisions:map[] Baselined:false Enabled:false}

--- FAIL: TestCommittedHookRunsOnlyAfterOneDurableCapture
    committed_test.go:29: created = true committed = 0
--- FAIL: TestCommittedHookFailureKeepsTheCaptureAndReportsAWarning
    committed_test.go:64: hook failure was not reported

--- FAIL: TestCommittedHooksRunAfterWorkflowAndBoardFiling
    committed_test.go:34: workflow hooks = 0
--- FAIL: TestCommittedHookFailureKeepsTheFiledRowAndReportsAWarning
    committed_test.go:83: hook failure was not reported

--- FAIL: TestBaselineRequiresExplicitPermissionAndPausesExternalEdits
    host_test.go:155: the first baseline was not persisted
--- FAIL: TestCommittedEventClaimIsSharedAcrossCooperatingHosts
    host_test.go:236: first outcome = {Dispatched:false Duplicate:false ...}
--- FAIL: TestManualDraftNeverStartsAndExplicitStartPersistsThenSettles
    host_test.go:274: draft = {Mode: ... Draft:{URL: Text: IncludedJoinIDs:[]} ...}
--- FAIL: TestCommittedEventsUseStableCardColumnAndFrontMatterData
    host_test.go:327: capture event = {Kind: CardKey: ColumnID: ColumnName: ...}
--- FAIL: TestSettingsRoundTripWithoutExecutableInput
    host_test.go:356: settings = {WorkspacePath: AutomationFolder: ...}
--- FAIL: TestCaptureAndFilingHooksDoNotUndoTheCommit
    host_test.go:390: capture = {Outcome:{... Created:true ...}} calls = 0
```

The UI method tests were added after the host API existed; they are direct
method tests, not a claim of rendered-command red/green.

## Green verification

```text
cd tui
gofmt -l internal/host internal/cli internal/ui/automation.go internal/ui/t3.go   # no output
go vet ./...                                                                      # pass
go test ./... -count=1                                                            # all packages ok
go test ./... -count=1 -v | grep -c '^=== RUN'
393

go test -race ./... -count=1                                                   # all 22 packages ok

GOOS=linux  GOARCH=amd64 go build ./...
GOOS=darwin GOARCH=arm64 go build ./...
cross-build-ok
```

New tests cover: baseline without permission; explicit acknowledgment; valid and
invalid external edits; enablement pause without replay; skipped runs; claim
dedupe across two cooperating hosts; a real two-process CLI dispatch where the
fixture script ran once; capture and filing hooks only after durable commits;
hook-failure warnings that keep the commit; stable Inbox/workflow/board keys;
front-matter scalars; draft versus explicit start; duplicate start suppression;
persisted tracking; settlement; unreachable threads staying tracked as unknown;
manual completion; board revision detachment; card-level detachment clearing;
automation completion; CLI status/acknowledge/dispatch/poll/complete; settings
round trip; and card content remaining event data rather than shell syntax.

## Remaining work and honest limits

- Shared UI routing is not wired. The exact snippets above are the handoff; no
  keyboard, popup, rendered indicator, VoiceOver or small-window check was
  performed for these new rows.
- The project menu reuses the existing action-menu state, but the shared
  `runAction` route shown above is still required for it to be reachable.
- Only capture and filing are wired as committed automatic events. Workspace and
  board moves do not yet emit Removed/Added events from the shared mutation
  paths; the host `DispatchCommitted` boundary is ready for them.
- The host is synchronous, matching the native automation boundary. A slow
  script, T3 start or poll blocks its caller; the TUI must call it off the
  update loop or accept a brief block.
- A manual start is duplicate-checked against the latest persisted ledger, but
  two separate processes can still both launch if they read before either
  writes. There is no cross-process reservation for manual starts.
- A confirmed manual start whose workspace save fails is kept in memory by the
  UI method and reported as session-only; the headless CLI cannot retain it
  after exit. It is never announced as durable.
- The event payload contains title, origin, tags, Linkage plugin/type and scalar
  front matter, not the full capture body or attachment list. A script that
  needs the body should read the linked note path or request a later event
  extension.
- `automation poll`/`t3 poll` need a configured T3 CLI. Without it, tracked
  threads remain unknown rather than being silently cleared; this is the
  intended visible state, not a successful poll.
- The cross-process CLI test executes an isolated local shell script through the
  real `OSScriptExecutor`. It contacts no service or agent and uses no project
  configuration. The default OS T3 runner and script executor were otherwise
  only exercised by injected fakes in these tests.
- No PR, commit, push, installation, URL registration, production workspace or
  production-note change was made.
