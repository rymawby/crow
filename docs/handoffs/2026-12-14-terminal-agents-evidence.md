# Terminal agents, automations and manual T3 handoff — domain evidence

Status: portable Go domain packages implemented and tested; TUI wiring, live
process checks and the shared workspace-schema fields remain for integration.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[terminal Crow](../specs/2026-12-14-terminal-crow.md),
[column automations](../specs/2026-12-04-column-automations.md),
[manual T3 handoff](../specs/2026-12-14-manual-t3-handoff.md),
[agent sessions](../specs/2026-12-02-leader-key-agent-sessions.md),
[session reopen](../specs/2026-12-08-agent-session-reopen.md),
[joined items](../specs/2026-12-08-board-joined-items.md), and
[prompt insertion](../specs/2026-12-08-joined-prompt-insertion.md).

## Delivered packages

Only new files were added. `tui/cmd`, `tui/internal/ui`, `tui/internal/workspace`,
`tui/internal/capture`, Go module files and existing docs were not edited.

- [`tui/internal/automation`](../../tui/internal/automation) — versioned YAML
  rules, deterministic AND matching, required inputs, external rule/script
  revision detection and acknowledgment pauses, ordered shell/T3 dispatch,
  duplicate suppression, settlement, re-run selection and a durable run ledger.
- [`tui/internal/handoff`](../../tui/internal/handoff) — source-configured T3
  project catalog, explicit **Start and track** versus **Prepare draft**,
  supported `t3 thread start/show --json` boundary, manual run start/tracking,
  board-key parsing, safe board attachment after edits and the non-submitting
  8,000 UTF-16-unit draft link.
- [`tui/internal/agents`](../../tui/internal/agents) — ordered prompt/file joins
  with snapshot semantics, `{title}` expansion, prompt catalog and paging,
  unsent prefill/insertion plans, generation-checked terminal lifecycle,
  provider resume arguments, per-target session history, one-run-per-target
  registry, T3 restore albums and the compact joined row.

No package starts a provider, T3 run or shell script on its own. Tests inject
fake executors, runners and launchers; no test launches a live agent, T3 CLI or
script.

## Exact integration entrypoints

### 1. Persist one state document

The terminal workspace owner should add these fields to
`workspace.Workspace` (or equivalent), so a single revision-checked workspace
save keeps automation and agent state atomic:

```go
Automation automation.Ledger `json:"automation,omitempty"`
AgentState agents.State      `json:"agentState,omitempty"`
```

Existing files decode as empty because both types tolerate missing fields. If
the workspace schema cannot import these packages, keep their JSON
(`json.Marshal`, `automation.DecodeLedger`, `agents.DecodeState`) in the same
workspace write instead of a second writable state file.

Initialise once after `workspace.Load`:

```go
if ws.AgentState.Targets == nil {
    ws.AgentState = *agents.NewState()
}
if ws.Automation.DispatchedEvents == nil {
    ws.Automation.DispatchedEvents = map[string]string{}
}
```

### 2. Automation rules, baseline and acknowledgment

```go
rulesText, err := os.ReadFile(filepath.Join(folder, "rules.yaml"))
rules, err := automation.DecodeRules(string(rulesText))
scripts := automation.ScriptRevisionsFromFolder(folder)

// On first run, establish the baseline without replaying offline edits.
if ws.Automation.Acknowledgment.RulesRevision == "" {
    ws.Automation.Acknowledgment = automation.Acknowledgment{
        RulesText:       string(rulesText),
        RulesRevision:   automation.Revision(string(rulesText)),
        ScriptRevisions: scripts,
    }
    saveWorkspace()
}

changes := automation.DetectExternalChanges(
    ws.Automation.Acknowledgment, string(rulesText), scripts, &rules,
)
```

Pass `changes` into every dispatch. Affected rules record **Skipped** and do
not execute. Acknowledge only after the user reviews the exact revision:

```go
ws.Automation.Acknowledgment = automation.Acknowledgment{
    RulesText:       string(rulesText),
    RulesRevision:   automation.Revision(string(rulesText)),
    ScriptRevisions: automation.ScriptRevisionsFromFolder(folder),
}
```

The next dispatch has no pending change and becomes eligible. An action already
running continues; acknowledgment does not replay a skipped event.

### 3. Dispatch, idempotency and re-run

Build one `automation.Event` from the committed card change (workspace card or
board task), then use a stable observed-change ID:

```go
eventID := automation.ObservedEventID(event, sourceRevision)

if !ws.Automation.ClaimEvent(eventID, now) {
    return // repeated notification for the same observed change
}

result := automation.Dispatch(automation.DispatchRequest{
    Event:            event,
    Rules:            rules,
    PendingChanges:   changes,
    ActiveRuns:       ws.Automation.Runs,
    ScriptExecutor:   automation.OSScriptExecutor{},
    T3Launcher:       t3Launcher,
    WorkingDirectory: folder,
    Now:              now,
})
ws.Automation.AppendRuns(result.Runs...)
saveWorkspace()
```

`ClaimEvent` is persisted in the ledger, so relaunch does not replay the same
change. Call it only for an observed, committed change, not for UI redraws.

For the Space re-run row, call `Dispatch` again with `RuleIDs: []string{rule.ID}`
after resolving the current rule, script, model and project. An active run for
the same rule and card suppresses the new launch; completing or settling it
allows an immediate re-run.

`Dispatch` awaits each script, continues after failures and lets the next rule
start after a confirmed T3 launch. It returns failed/uncertain launches as
inactive runs and never retries them.

### 4. T3 automation launcher

```go
catalogPath := handoff.DefaultCatalogPath(os.Getenv, runtime.GOOS, "")
projects := handoff.LoadCatalog(catalogPath, inlineJSON)
cli := &handoff.CLI{
    Executable: handoff.DiscoverExecutable(os.Getenv, executableExists),
    Runner:     handoff.OSRunner{},
    Timeout:    30 * time.Second,
}
t3Launcher := &handoff.Launcher{Projects: projects, CLI: cli}
```

`Launcher` resolves project id, title, repository or path; applies project
provider/model defaults; drops an unaddressable model so T3 uses its default;
uses the first prompt line as the title; and reports missing CLI/project or a
rejected launch as a failed run. It never substitutes a draft for a start.

### 5. Manual Start and Prepare draft

```go
choices := handoff.ModeChoices(cliAvailable, projects, catalogPath)
projectChoices := handoff.ProjectChoices(projects, handoff.ModeStartAndTrack)
```

Show both choices even when unavailable, with `UnavailableReason` as the
actionable guidance. Choosing a payload/project alone never starts a run.

Start only from the explicit Start row:

```go
manager := &handoff.Manager{
    Projects:    projects,
    CatalogPath: catalogPath,
    Ledger:      &ws.Automation,
    Launcher:    t3Launcher,
    Save:        saveWorkspace,
    Consume: func(items []agents.JoinItem) error {
        // One atomic save: consume included joins and record one restore album.
        ids := make([]string, len(items))
        for i, item := range items { ids[i] = item.ID }
        consumed := ws.AgentState.ConsumeJoins(target, ids)
        ws.AgentState.RecordRestore(target, consumed)
        return nil
    },
}

result, err := manager.Start(handoff.StartRequest{
    Target: handoff.Target{
        CardKey:      "workspace:" + cardID,          // or handoff.BoardKey(boardPath, itemID)
        ColumnID:     "workflow:work",                 // or handoff.BoardKey(boardPath, columnID)
        CardTitle:    taskText,                        // board tasks only
        CardRevision: base64BoardSHA256,               // board tasks only
    },
    Project: project,
    Payload: payloadText,
    Title:   displayedTitle,
    Joins:   ws.AgentState.Joins(target),
    Validate: func() error {
        // Re-read the payload and tracking target; compare revisions.
        return nil
    },
})
```

`result.Persisted == false` means the tracking record did not reach the
workspace. Keep the run tracked in memory and show `result.Warning`; never call
that durable. A duplicate or stale start records nothing. `result.IncludedJoins`
is passed to `Consume` before the single save.

Use `handoff.PrepareDraft(joins, payload, title, repository)` for the draft
choice. It returns a `t3code://new` URL with `result.Text` already title-expanded
and length-checked; it does not submit or launch. Consume joins and record the
restore album only after the host accepts the draft delivery. Keep all joins on
link failure, empty text, invalid repository or the length limit.

### 6. Poll manual and automatic threads

```go
changed, err := manager.RefreshThreads(cli)
```

`RefreshThreads` polls every active thread in the ledger, settles terminal
snapshots, updates running labels and marks unreachable threads `unknown`.
Callers that already have snapshots can use
`handoff.UnknownThreadIDs` plus `manager.ApplySnapshots` directly. Terminal
snapshots clear the active indicator and movement guard; running snapshots
update the label; unreachable threads stay tracked as `unknown`.
`manager.CompleteManual(cardKey)` and `manager.CompleteManualForCard(cardID,
boardPath)` stop tracking without stopping T3.

Use `manager.AttachedRuns(target)` for an in-place card indicator. A manual
board run attaches only while both the captured task title and whole-board
revision still match. Use `manager.TrackedManualRuns` and
`manager.DetachedRuns(cardID, boardPath, currentBoardText, currentRevision)` to
keep detached runs visible and clearable.

### 7. Joins, sessions and prompt delivery

```go
state := &ws.AgentState
target := agents.Target{CardID: membershipID}          // add ItemID for a board task
state.AddJoinPrompt(target, promptName, promptText)    // snapshot, not a live reference
state.AddJoinFile(target, fileName, authorizedPath)

row := agents.PresentJoinedRow(state.Joins(target), cardWidth)
prompts := agents.Prompts(promptFolder)
menu := agents.NewPromptMenu(prompts)
```

Opening a session:

```go
decision := agents.DecideReopen(lifecycle.State(), provider, conversationID)
switch decision.Kind {
case agents.ReopenReuse:
    // Keep the live process and panel contents.
case agents.ReopenResume:
    exe, args := agents.LaunchArgs(decision.Provider, decision.ConversationID, true)
case agents.ReopenStartFresh:
    exe, args := agents.LaunchArgs(decision.Provider, "", false)
}
```

`LaunchArgs` never includes a prompt or submit flag. Use the lifecycle
generation across the process driver:

```go
lifecycle.BeginStart()
generation := lifecycle.Generation()
// On readiness (provider enabled bracketed paste), not merely a session-id line:
lifecycle.MarkReady(generation)
```

Unsent delivery:

```go
prefill := agents.PlanPrefill(state.Joins(target), newSession, inputIsEmpty, title)
insertion := agents.PlanInsertion(state.Joins(target), title, insertedIDs, lifecycle.State())
```

Both plans are editable paste text. They never submit. Record delivered join
IDs only after the terminal accepted the bracketed paste; a plan is not proof
of delivery. Keep a process-local set of delivered join IDs so repeated
**Insert joined prompts** clicks do not repeat a batch; explicitly repeated
joins keep distinct IDs. Consume only the batch in a successfully submitted
turn:

```go
state.ConsumeJoins(target, submittedIDs)
```

Closing the panel, a failed provider, or an abandoned insertion leaves pending
joins intact. `state.RestoreJoins(target)` prepends a consumed T3 album ahead of
newer joins and consumes the entry.

## Observed red/green evidence

### Red (observed 2026-12-14)

The behavior tests were written first. The first run failed because the new
contracts did not exist:

```text
crow/tui/internal/agents: no non-test Go files in .../tui/internal/agents
crow/tui/internal/automation: no non-test Go files in .../tui/internal/automation
# crow/tui/internal/automation [crow/tui/internal/automation.test]
internal/automation/automation_test.go:51:10: undefined: ScriptRequest
internal/automation/automation_test.go:56:20: undefined: ScriptResult
internal/automation/automation_test.go:59:40: undefined: ScriptRequest
# crow/tui/internal/agents [crow/tui/internal/agents.test]
internal/agents/agents_test.go:13:12: undefined: JoinStack
internal/agents/agents_test.go:70:14: undefined: ExpandTitle
# crow/tui/internal/handoff [crow/tui/internal/handoff.test]
...
FAIL    crow/tui/internal/agents [build failed]
FAIL    crow/tui/internal/automation [build failed]
FAIL    crow/tui/internal/handoff [build failed]
```

This is a compile-level red for the missing contracts. Two later focused tests
were also observed failing before their changes: the joined-row sanitization
test failed with `joined row leaked terminal control characters: ...` before
`display.SanitizeLine` was applied to names and the accessible summary, and the
bounded-dedupe test failed with `remembered events grew to 550` before the event
ledger pruned old observations.

During implementation two test-contract mistakes were observed and corrected:
the project-fallback test initially expected no failed run for a missing
required input (the later behavior test requires a visible failed run), and the
launcher test initially expected an explicit model to be dropped even when the
project supplied a provider default (Swift behavior sends the addressable pair).
Both were corrected before the final green run.

### Green (observed 2026-12-14)

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
ok  crow/tui/internal/agents       0.073s
ok  crow/tui/internal/automation   0.081s
ok  crow/tui/internal/handoff      0.080s
...
ok  crow/tui/internal/ui

go test -race ./internal/agents ./internal/automation ./internal/handoff -count=1
ok  crow/tui/internal/agents       1.092s
ok  crow/tui/internal/automation   1.154s
ok  crow/tui/internal/handoff      1.376s

GOOS=linux  GOARCH=amd64 go build ./internal/agents ./internal/automation ./internal/handoff
GOOS=darwin GOARCH=arm64 go build ./internal/agents ./internal/automation ./internal/handoff
```

75 test runs: 28 in `agents`, 19 in `automation`, 28 in `handoff`.

Coverage includes ordered/repeated joins, prompt/file composition, repeated
`{title}` expansion without rescanning, prompt catalog ordering and paging,
prefill/insertion never submitting, delivered-ID suppression, stale process
callbacks, live-process reuse and exact resume arguments, per-target history and
edit mode, T3 restore order, joined-row overflow and control-character
sanitization, versioned YAML ordering and
hostile complex keys, AND matching, script/T3 ordering and failure continuation,
missing required inputs, external rule/script pause and acknowledgment, invalid
external rules, duplicate suppression and immediate re-run, settlement, event
claim persistence, bounded event-id dedupe, uncertain launches recording
nothing and not retrying, project fallbacks, observed-event identities, front
matter scalars, catalog
eligibility, default-path selection and guidance, CLI
argument/parse failures, project/provider defaults, manual duplicate/stale/failed
start behavior, session-only persistence failure and the no-persistence
callback path, linked-note payload versus originating board-task tracking,
title/revision attachment,
detached-run discovery, card-level completion and clearing, unknown-thread
tracking through both `ApplySnapshots` and `RefreshThreads`, and the draft
length/repository limits.

### Shared-checkout note

The checkout was shared with a parallel CLI/capture/UI track that was actively
adding packages during this slice. Intermediate full `go test ./...` runs
therefore compiled that in-progress work: one run failed an `ingress` capture
assertion, and a later run failed to compile `crow/tui/internal/ui` because an
in-progress Linkage method was not yet present. Those packages were outside this
worktree's owned scope and were not modified here. Once that track reached a
coherent state, the final `go test ./... -count=1`, `go vet ./...` and
`gofmt -l .` runs passed for the whole module; the three new packages also pass
independently under `-race` and cross-compile for Linux AMD64 and macOS ARM64.

## Remaining work and honest limits

- The workspace schema, TUI model and Space menu are owned by the parallel
  track. This work supplies the APIs, not rendered commands, status text,
  announcements or keyboard routing.
- No live T3 project, T3 CLI, provider terminal or shell script was launched.
  All process paths were exercised through injected fakes. `OSRunner` and
  `OSScriptExecutor` are implemented but only cross-compiled here.
- No PTY, Linux runtime, macOS runtime, small-window, Reduce Motion, VoiceOver
  or announcement check was performed.
- Direct/Review merge, apply and Undo for agent edits are not implemented in
  this slice. Session records carry the edit mode, but the line-hunk merge from
  the Swift store remains a gap.
- Provider conversation-ID discovery and PTY ownership are not implemented;
  `LaunchArgs` and the reopen decision are the portable inputs to that host
  code.
- `OSScriptExecutor` tokenizes the configured interpreter on whitespace like
  the native implementation and inherits the environment; it does not accept
  shell syntax or expand card content.
- The host must establish the first automation baseline; otherwise the first
  launch reports the rules as an unacknowledged external change.
- A manual board duplicate guard requires the caller to pass the captured task
  title and board revision. Without them, detachment is the safe result.
- The T3 draft is an unsent link only. Host acceptance, join consumption and
  restore recording happen in the UI, not in `PrepareDraft`.
- `Manager.Start`, `Manager.RefreshThreads` and `OSScriptExecutor` are
  synchronous, matching the native automation dispatch boundary. A TUI must run
  them off its update loop or accept a brief block on a slow CLI/script.
- The project catalog is user-configured. T3 does not expose a supported project
  enumeration API, so an unknown project is reported rather than guessed.
- The observed event ID must be stable for the same discovered change. The
  packages deduplicate IDs but cannot infer observation boundaries.
- No commit, push, PR, installation or production-data change was made.

## TUI integration follow-up (2026-12-14)

The remaining interactive wiring is now implemented in
[`tui/internal/agents/edit.go`](../../tui/internal/agents/edit.go),
[`tui/internal/agents/host.go`](../../tui/internal/agents/host.go) and the new
[`tui/internal/ui/agent.go`](../../tui/internal/ui/agent.go): real PTY hosting,
Codex conversation discovery, line-hunk Direct/Review with Undo, staged drafts,
detach/reopen/resume, joins, prefill/insertion, observed submit consumption,
quit handling and card labels. The [agent UI evidence](2026-12-14-terminal-agent-ui-evidence.md)
records the red/green tests, real-PTY fixture smoke and the remaining live
provider, sandbox and accessibility gaps.
