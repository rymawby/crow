# Terminal ingress and migration — implementation evidence

Date: 2026-12-14

Track: TUI-only cutover, portable capture, Inbox and Linkage migration.

> Packaging follow-up (2026-12-15): the [packaging acceptance handoff](2026-12-15-terminal-packaging-acceptance-evidence.md) verifies installed macOS `open -a` forwarding and Linux GIO routing, repeat-safe capture/Linkage retries, incomplete recovery and no SwiftUI process. Default LaunchServices selection, live Alfred and a real desktop session remained unverified.
>
> Historical note (2026-12-18): the macOS SwiftUI-free shim source, plist, build script and macOS app-bundle evidence below were removed by [ADR 033](../adr/033-retire-native-macos-app.md) in the Go-only cleanup. They are retained as past evidence, not active build or installation instructions; portable ingress, the Linux desktop entry and Alfred via the CLI remain.

Owned paths: `tui/cmd/crow`, `tui/internal/workspace`, `tui/internal/capture`, `tui/internal/linkage`, portable `tui/internal/ingress`, shared `tui/internal/filing`, `tui/internal/ui` Inbox/Linkage integration, `alfred/CrowCapture` ingress bridge, `tui/platform`, and ingress scripts.

Not changed: `tui/internal/automation`, `tui/internal/agents`, `tui/internal/handoff`, native Swift sources, production preferences, notes, URL registrations, git history.

## Test-first red evidence (observed before implementation)

Each package was compiled against typed stubs that returned zero values, so the first failures were assertions rather than missing symbols.

```text
cd tui && go test ./internal/linkage -count=1
--- FAIL: TestResolveOpenURLUsesPreservedUUIDAndReportsAvailability
    linkage_test.go:32: resolved = linkage.OpenReference{Lookup:{...}, EntryID:"", Reference:{...}, Title:"", Available:false, ...}, want preserved id, available and filename title
--- FAIL: TestImportPlistPreservesUUIDsLoopsAndHotkeysWithoutModifyingSource
    linkage_test.go:89: json: error calling MarshalJSON for type *linkage.Time: not implemented
--- FAIL: TestMergeKeepsNewerEntryAndUnionsLoops
    linkage_test.go:158: lastCopiedAt = 1970-01-01 10:00:00 +1000 AEST, want the newer entry
--- FAIL: TestOpenDispatchesThroughDeviceAdapterOnlyWhenAvailable
    linkage_test.go:186: finder: describe marked available reference unavailable: ...
```

```text
cd tui && go test ./internal/capture -count=1
--- FAIL: TestParseURLDecodesOnceAndPreservesPlusAndNestedLinkageURL
    capture_test.go:24: expected a decoded request
--- FAIL: TestParseURLRejectsMalformedUnknownAndBlockedRequests
    capture_test.go:63: unknown parameter: expected a parse error
    capture_test.go:63: fragment: expected a parse error
    capture_test.go:63: malformed escape: expected a parse error
--- FAIL: TestParseURLTrimsAndDefaults
    panic: runtime error: invalid memory address or nil pointer dereference
--- FAIL: TestLoadStagedValidatesManifestFilesAndLimits
    capture_test.go:117: expected staged validation to fail (representative)
--- FAIL: TestImporterCopiesAllOrNothingPreservesOriginalsAndNamesDistinctPaths
    capture_test.go:180: a partial attachment batch was left behind
```

```text
cd tui && go test ./internal/workspace -count=1
--- FAIL: TestInboxCaptureIsIdempotentAcrossReloadAndRejectsMismatch
    inbox_test.go:19: begin = capture.Outcome{Item:{ID:"", ...}, Created:false, State:"", Message:""}
--- FAIL: TestInboxKeepsActiveAndFiledOrdering
    inbox_test.go:65: active = []capture.Item(nil), want newest first
--- FAIL: TestPendingCapturesRoundTripAndRemainRecoverable
    inbox_test.go:95: pending = workspace.PendingCapture{ID:"", ...}, false
--- FAIL: TestMutateSerializesConcurrentIdenticalCaptures
    inbox_test.go:130: created = 0, want exactly one
--- FAIL: TestImportNativePreservesDataAndReportsUnresolvedRecords
    migrate_test.go:74: files = []workspace.File(nil), want existing and missing paths, bookmark-only unresolved
--- FAIL: TestImportNativeRejectsNonWorkspaceJSON
    migrate_test.go:126: an array was accepted as a native workspace
```

```text
cd tui && go test ./internal/filing -count=1
--- FAIL: TestFileToWorkflowCreatesBackingNoteMembershipAndFiledHistory
    filing_test.go:35: note path = ""
--- FAIL: TestFileToWorkflowRequiresAFolderAndKeepsTheCardActive
    filing_test.go:114: filing without a folder succeeded
--- FAIL: TestFileToBoardInsertsTaskPreservesBoardAndRecordsDestination
    filing_test.go:140: board = "... unchanged ...", want the task with details in Done
--- FAIL: TestFileToBoardRollsBackTheBoardWhenTheWorkspaceCannotBeSaved
    filing_test.go:201: a stale workspace save succeeded
```

```text
cd tui && go test ./internal/ingress -count=1
--- FAIL: TestCaptureURLCommitsOnceAndRepeatResolvesExisting
    ingress_test.go:39: result = ingress.Result{Outcome:{Item:{ID:"", ...}, Created:false}, Pending:(*workspace.PendingCapture)(nil)}, want created capture
--- FAIL: TestStagedCaptureImportsAttachmentsCleansStagingAndSurvivesRemoval
    ingress_test.go:85: attachments = []capture.Attachment(nil)
--- FAIL: TestMissingTitleStoresRecoverablePendingCapture
    ingress_test.go:112: result = ..., want a pending capture
--- FAIL: TestAttachmentFailureRollsBackTheWholeCapture
    ingress_test.go:199: an attachment failure succeeded
--- FAIL: TestConcurrentCapturesWithOneRequestCreateOneInboxRow
    ingress_test.go:235: created = 0, want one
```

```text
cd tui && go test ./internal/cli -count=1
--- FAIL: TestCaptureCommandCommitsRejectsIncompleteAndIsIdempotent
    cli_test.go:18: code = 1, stderr =
--- FAIL: TestInboxFileWorkflowAndBoardCommands
    cli_test.go:65: capture code = 1,
--- FAIL: TestLinkImportListAndOpenUseInjectedAdapter
    cli_test.go:123: import code/out/err = 1/""/""
--- FAIL: TestMigrateNativeIsExplicitNonDestructiveAndRefusesOverwrite
    cli_test.go:159: dry run code = 1,
```

```text
cd tui && go test ./internal/ui -run 'Inbox|Linkage' -count=1
--- FAIL: TestInboxShowsActiveAndFiledAndFilesToWorkflow
    inbox_test.go:34: screen = 0, want Inbox
--- FAIL: TestInboxPendingCaptureIsRecoverableFromTheRow
    inbox_test.go:80: rows = []ui.inboxRow(nil), want one pending row
--- FAIL: TestInboxCancellingPendingRequiresExplicitConfirmation
    inbox_test.go:116: cancel did not ask for confirmation
--- FAIL: TestInboxBoardFilingIsBlockedByAnAdvisoryLock
    inbox_test.go:138: that file does not contain the Obsidian Kanban marker
--- FAIL: TestLinkageHistoryImportsAndOpensThroughInjectedAdapter
    inbox_test.go:181: screen = 0, want Linkage
--- FAIL: TestInboxAttachmentOpenIsOnlyAnExplicitAction
    inbox_test.go:214: the attachment action was not offered
```

One defect was found by the real PTY run rather than a unit test: a body-only incomplete capture prefilled the title prompt with the body, so typing appended to the selected text. The prompt now starts empty unless an explicit title or Linkage-derived title exists, and `TestInboxPendingCaptureIsRecoverableFromTheRow` asserts that. That specific assertion was added after the fix, so no red claim is made for it.

## Green verification

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok
go test ./... -count=1 -v | grep -c '^=== RUN'
296
go test -race ./... -count=1                # all packages ok
GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/crow-terminal-linux-amd64 ./cmd/crow
GOOS=linux GOARCH=arm64 go build -trimpath -o /tmp/crow-terminal-linux-arm64 ./cmd/crow
GOOS=darwin GOARCH=arm64 go build -trimpath -o ../build/crow-terminal-darwin ./cmd/crow
../build/crow-terminal-darwin --version
crow terminal 0.2.0
```

New/updated Go tests cover:

- `internal/linkage`: UUID-preserving `linkage://open` resolution, valid-but-unavailable references, malformed forms, v3/v2 plist decoding, duplicate history collapse, loop union and newer-entry merge, hotkey display, injected opener dispatch and unavailable no-dispatch.
- `internal/capture`: one-decode URL parsing with literal plus, nested Linkage URLs, unknown/repeated/fragment/routing/invalid values, canonical legacy and extended payloads, staged manifest limits/traversal/symlinks/duplicates/missing files, durable all-or-nothing attachment copies with digest verification, root overrides and backing/board text.
- `internal/workspace`: request reserve/commit/cancel, payload mismatch, active/filed ordering, staged-token receipts across reload, pending records, interrupted reservations, lock-held `Mutate`, and explicit native import preserving IDs, bookmarks, Inbox data, receipts, Linkage UUIDs/loops/hotkeys with unresolved reporting.
- `internal/filing`: workspace filing with note creation/membership/history, note reuse instead of duplicates, folder requirement, Obsidian task insertion with detail lines/settings preservation, locked/invalid-column rejection, and board rollback when the workspace save loses a revision race.
- `internal/ingress`: complete/idempotent captures, staged attachment cleanup, redelivery after staging removal, missing-title and missing-folder pending recovery, cancellation, attachment-failure rollback, and same-request races in goroutines and in real child processes.
- `internal/cli`: capture exit codes (0/2/1), inbox list/file/remove/resume/cancel, workflow and board filing, Linkage import/list/open with injected adapter, native migration dry-run/refusal/force, and `handle-url` routing.
- `internal/ui`: Inbox active/filed/tab rendering, workflow filing, pending recovery, pending cancellation confirmation, pending newMarkdown folder prompt, locked board and changed-revision blocking, interrupted receipts, Linkage import/render/open, and attachment open only on an explicit action.
- `cmd/crow`: headless capture dispatch without starting the UI, help and version paths.

## End-to-end evidence

### Cross-process capture receipt

Eight real processes ran `crow capture --request-id e2e-shared` against one disposable workspace.

```text
process_created 1
inbox_items 1
requests {'e2e-shared': {'payload': 'Cross process\x1fcli\x1f\x1ffalse', 'itemID': '6dface0b-...', 'state': 'active'}}
```

A missing-title process exited 2, printed the retained title prompt, and `inbox list --json` showed one active plus one pending item. `crow capture --resume incomplete-e2e --title Recovered` created the single Inbox row and removed the pending record. (`pending` serialized as `null` after resume because the slice was empty.)

### Alfred staging, attachments and CLI bridge

Using the existing JXA workflow in dry-run mode with a disposable staging root:

```text
dry_run_url=crow://add-card?staged=e99941e7-...
text_capture Selected text from Alfred | body: Selected text from Alfred
staging_entries_after_text []
file_dry_run_url=crow://add-card?staged=46004ffc-...
file_capture selected image.png 11 True .../Capture Attachments/<batch>/selected image.png
original=image-bytes
```

`CROW_CAPTURE_CLI=<portable crow>` then delivered a keyword capture without `open crow://…`; `inbox list --json` contained `Alfred CLI bridge`, `selected image.png` and `Selected text from Alfred`. The original selected file still read `image-bytes`. `scripts/build-alfred-workflow.sh` rebuilt the archive and validated both JXA entry points.

### Real TUI Inbox via PTY

A stdlib Python PTY harness launched the macOS ARM64 binary at 100×30 with `NO_COLOR=1` and disposable workspace/staging/attachment paths.

```text
filing_checks {'inbox': True, 'active_title': True, 'filed_message': True, 'filed_tab': True}
```

The transcript showed the Inbox active tab, the captured title/origin/body, the action menu, a “Filed … in Triage” message and the filed tab with `filed: Triage`. The workspace then contained the backing note membership and filed history. A second PTY run with only a body-only incomplete capture showed the incomplete row, opened the title prompt with an empty value, accepted `Recovered in TUI`, and produced one active item with no pending record.

A board PTY run opened a marked Obsidian board, captured an item, filed it to the first board column and left the settings block intact:

```text
checks {'board_filed': True, 'inbox': True}
## To do
- [ ] Board from TUI
  detail line
- [ ] Existing
## Done
...
%% kanban:settings
```

Filed history recorded `('Board from TUI', 'Board · To do', True, 4)`.

A 32×14 PTY run opened Inbox with a long title and one incomplete row. The transcript contained the Inbox, the truncated card title and `incomplete`, and no panic:

```text
narrow_checks {'inbox': True, 'card': True, 'incomplete': True, 'crashed': False}
```

### macOS URL-handler shim

```text
swiftc -typecheck -framework AppKit -framework Carbon tui/platform/macos/CrowURLHandler.swift   # pass
plutil -lint tui/platform/macos/Info.plist                                                     # OK
CROW_URL_HANDLER_OUT=<temp>/Crow\ URL\ Handler.app scripts/install-macos-url-handler.sh          # built
plutil -lint "<temp>/Crow URL Handler.app/Contents/Info.plist"                                 # OK
"<temp>/Crow URL Handler.app/Contents/MacOS/crow" --version
crow terminal 0.2.0
```

The bundle contains the SwiftUI-free `CrowURLHandler` executable and the portable `crow` beside it. It was **not registered** and no URL was delivered through LaunchServices.

### Linux desktop routing

```text
bash -n scripts/install-linux-desktop.sh          # pass
CROW_CLI=<abs crow> scripts/install-linux-desktop.sh
Exec="<abs crow>" handle-url %u
MimeType=x-scheme-handler/crow;x-scheme-handler/linkage;
Re-run with --install to apply.
```

No desktop entry or MIME default was installed during development.

## Requirements status and exact gaps

Implemented and directly tested:

- Portable `crow capture`, `capture-url`, `handle-url`, `inbox list|file|remove|resume|cancel`, `link import|list|open`, and `migrate-native`, with TUI-closed operation.
- The existing `crow://add-card` contract, staged manifest limits, durable attachments, request/staged receipts, pending recovery and interrupted-receipt visibility.
- Inbox active/filed views, workspace and Obsidian filing, guard against locked boards, destination history, and explicit link/source/attachment actions.
- Linkage history import preserving UUIDs/loops/hotkeys, portable availability checks, history screen and injected-device open.
- Explicit native workspace import without modifying the source, with unresolved bookmark/path/attachment reporting, refusal to overwrite an existing output without `--force`, and refusal to use the native source path as the output even with `--force`.
- Alfred ingress keeps the old `open crow://` path and optionally calls the portable CLI.
- macOS SwiftUI-free shim source, build script and plist; Linux desktop entry and explicit install script.

Not implemented or not verified in this track:

- The macOS shim was not registered with LaunchServices, and no real `open "crow://…"` or `open "linkage://…"` delivery was exercised. Warm/cold launch, duplicate-event suppression and the macOS scheme chooser remain unverified.
- The Linux desktop entry was not installed and no `xdg-mime`/desktop-dispatcher delivery was exercised.
- Alfred was not imported into a live Alfred installation. Keyword/Universal/File triggers were exercised only through dry-run JXA and the CLI bridge.
- Foundation security-scoped bookmarks are preserved but not resolved by the portable runtime. A bookmark whose stored path is missing is reported as unresolved, not relinked. macOS permission prompts and moved-file reopening remain native-only.
- Linkage global capture/history hotkeys, launch-at-login registration, frontmost-app capture plugins, the action chooser and clipboard copy actions are not ported. `linkage://open` resolves; `linkage://history` returns terminal guidance and `linkage://capture|store` return an explicit native-only error. Imported history is browsable in the TUI.
- A running TUI does not receive a cross-process notification when the CLI or Alfred captures. The item is durable immediately, but the open Inbox refreshes only with `r`, reopening it, or a later mutation. There is no live-delivery IPC in this track.
- Post-commit Inbox automation dispatch, T3 handoff and embedded agent sessions are not wired from portable capture. The separate automation/handoff/agent tracks own those integrations; this track intentionally does not edit those packages.
- Native saved filters and standalone board views are reported as skipped rather than imported. Native attachment files and backing notes are referenced by path, not copied into a terminal-owned store.
- A failed workspace filing leaves the Inbox row active. If the backing note was created before a stale workspace save failed, the note can remain in the capture folder; a retry reuses an identical note instead of creating another. This mirrors the native partial-write limit and is not an atomic note rollback.
- Concurrent coordination is advisory. A non-cooperating writer can still race between a revision check and rename; Crow reports the conflict rather than claiming prevention.
- Staged directories left by an abandoned process remain until manual cleanup; `capture.CleanupStaged` exists but no scheduled cleanup command is wired.
- TUI verification used PTY transcripts and text assertions at 100×30 and 32×14, not screenshots, VoiceOver or a color-enabled visual review. Mouse behavior was not inspected.
- No packaging, code signing for distribution, Homebrew formula or Linux package was added. The macOS shim is ad-hoc signed only by the build script for local use.
