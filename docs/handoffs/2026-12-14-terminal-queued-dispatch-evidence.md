# Terminal queued-automation dispatch safety — evidence

Status: queued dispatch rechecks, exact skipped records and the script
launch-boundary revision check are implemented and tested. No UI files were
edited by this track.

Date: 2026-12-14

Related: [TUI-only cutover](../specs/2026-12-14-tui-only-cutover.md),
[column automations](../specs/2026-12-04-column-automations.md),
[terminal automation host evidence](2026-12-14-terminal-automation-host-evidence.md),
and [ADR 010](../adr/010-url-capture-inbox-automations.md).

## Problem

The host read the pending external-change snapshot once, before dispatch.
`automation.Dispatch` waits for each shell action, so while an earlier script
ran, a later matching rule could still start using the dispatch-time snapshot
even if the user had edited its script or the rules document. The later rule
could therefore launch bytes that no longer matched the acknowledged revision.

## Delivered paths

- [`tui/internal/automation/dispatch.go`](../../tui/internal/automation/dispatch.go)
  — `DispatchRequest.Recheck` is called immediately before each matched action
  that has not started. The fresh snapshot replaces the previous one and is
  returned through `Result.PendingChanges`. A changed rules document pauses
  every rule in the dispatch snapshot, including an id the edit removed or
  renamed. A script change pauses only the rules that resolve to it.
- [`tui/internal/host/automation.go`](../../tui/internal/host/automation.go)
  — `dispatchRecheck` reloads the workspace and automation folder before each
  action; a failed reload pauses every unstarted action instead of falling back
  to the stale snapshot. `reviewScript` supplies the exact acknowledged script
  revision: the latest acknowledgment wins when it covers the configured path,
  with the dispatch-time acknowledgment as fallback for an in-flight rule path
  a later rules edit no longer references. Both `DispatchCommitted` and `Rerun`
  use the same boundary, and `DispatchOutcome.Pending` reports the latest
  snapshot.
- [`tui/internal/automation/executor.go`](../../tui/internal/automation/executor.go)
  — `ScriptRequest.ReviewedRevision` makes `OSScriptExecutor` read and hash the
  bytes immediately before `exec`. A mismatch (or an unreadable file) returns a
  skipped result, so the dispatcher records **Skipped** rather than a process
  failure and never retries.

## Boundaries preserved

- Dispatch order, matching, required-input failures, duplicate suppression,
  completion behavior and acknowledgment text are unchanged.
- An action that has already started keeps the configuration captured at
  dispatch, including its tracked/manual completion behavior. Only actions that
  have not started are rechecked.
- A skipped action is recorded once. The event claim still suppresses a later
  observation, so there is no automatic replay.
- The acknowledgment snapshot used for the script byte check is resolved at the
  moment of the queued launch. An acknowledgment made during an earlier action
  therefore resumes the queued action with the newly reviewed bytes; if a later
  rules edit no longer references that dispatch-time path, the dispatch-time
  acknowledgment still covers it. The rule, interpreter and completion behavior
  remain fixed at dispatch.
- No production notes, scripts, providers or installations were used. The host
  fixture runs only disposable `/bin/sh` scripts in a temporary automation
  folder and writes markers in the same temporary directory.

## Observed red before implementation

The API fields were added as inert scaffolding so the first failures were
behavioral assertions, not missing symbols.

```text
--- FAIL: TestOSScriptExecutorRefusesBytesChangedAfterReview
    executor_test.go:59: changed script result = {Status:0 Output: Error: Skipped:false Message:}, want a skipped launch
--- FAIL: TestDispatchRechecksBeforeEachQueuedActionAndSkipsChangedScript
    queued_dispatch_test.go:80: script calls = [/scripts/first.sh /scripts/second.sh], want only the first script
--- FAIL: TestRuleEditPausesQueuedT3ActionWithoutStoppingInFlightScript
    queued_dispatch_test.go:132: a queued T3 rule launched after an unacknowledged rules edit
--- FAIL: TestQueuedRuleIsSkippedWhenItsScriptChangesDuringEarlierAction
    queued_dispatch_test.go:80: the queued action launched bytes changed after acknowledgment
```

## Green verification

```text
cd tui
gofmt -l internal/automation internal/host        # no output
go vet ./...                                      # pass
go test -race ./internal/automation ./internal/host -count=1   # pass
go test ./... -count=1                            # all packages ok
```

New behavior tests:

- `TestDispatchRechecksBeforeEachQueuedActionAndSkipsChangedScript` — one
  recheck per matched action; the in-flight first run is preserved, the edited
  second rule is skipped with the exact change reason, and an unrelated later
  T3 rule still launches.
- `TestRuleEditPausesQueuedT3ActionWithoutStoppingInFlightScript` — a rules edit
  with no affected ids still pauses the queued T3 action.
- `TestOSScriptExecutorRefusesBytesChangedAfterReview` and
  `TestOSScriptExecutorRunsBytesThatMatchTheReviewedRevision` — the executor
  refuses changed bytes without launching them and still runs the reviewed
  bytes.
- `TestQueuedRuleIsSkippedWhenItsScriptChangesDuringEarlierAction` — the host
  fixture's first real shell script rewrites the second rule's script while it
  runs; the second action is skipped, its marker is absent, the pending snapshot
  carries the exact changed-script change, and replaying the same source
  revision is a duplicate.
- `TestAcknowledgedEditDuringEarlierActionResumesQueuedRuleWithReviewedBytes` —
  the first action changes and explicitly acknowledges the later script; the
  recheck finds no pending change, the queued launch receives the new exact
  revision, and the real OS executor runs the acknowledged bytes.

## Remaining race boundary

- `OSScriptExecutor` verifies the file, then `exec` reopens the same path. A
  write between that final read and the kernel's `execve` can still replace the
  bytes. Holding the reviewed file descriptor and executing it directly is not
  portable through the current `os/exec` boundary (and would change script
  `$0`/relative-resource behavior), so this window is narrowed, not eliminated.
- A T3 action has no local bytes to hash. Its remaining gap is the interval
  between the final recheck and the launcher call.
- Rules that reference a script outside the automation folder are not included
  in the folder baseline scan, so no acknowledged revision exists to verify for
  them. Their queued pause still follows rule/script change detection for files
  that are scanned; the missing outside-file baseline is pre-existing and not
  changed here.
- A script that changes itself after the executor's read is covered by the same
  read-to-exec limitation. An action already running is deliberately not
  interrupted.
- The recheck covers configuration and acknowledgment only. It does not
  re-resolve `ActiveRuns` from another cooperating process, so the existing
  cross-process duplicate-launch race for two hosts starting the same rule at
  the same moment is unchanged.

No commit, push, PR, installation, URL registration or production workspace
change was made.

## Independent verification

Review reproduced the launch of a removed queued rule when the replacement
rules document was acknowledged during an earlier action. Each batch now
keeps its rules document fixed. If the rules document changes, remaining
actions from that batch skip even if the replacement has already been
acknowledged. Newly acknowledged script bytes may still run when the rules
document in the batch is unchanged. All three queued host fixture tests
passed in a Linux ARM64 container.
