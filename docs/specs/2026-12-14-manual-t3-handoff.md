# Feature: Manual T3 Code handoff and tracking

Status: implemented for the mode menu, CLI start/tracking, originating-task attachment including linked notes, revision-guarded board attachment, detached-run reporting and clearing, session-only reporting when tracking cannot be persisted, card indicators, duplicate suppression and manual completion; automated behavior tests pass and the app builds; native UI interaction and visual checks remain blocked in this session

Date: 2026-12-14

Related: [leader key](2026-12-01-leader-key.md), [column automations](2026-12-04-column-automations.md), [ADR 006](../adr/006-leader-command-registry.md), and SPEC.md §9. This later decision extends the draft-only leader flow and does not create a file lock.

## Problem and outcome

A user selecting a card needs to find T3 Code under Apps, start work on that card explicitly, and see whether Crow is tracking the resulting run. The existing entry disappears without a configured repository, and opens only an unsent draft.

## Scope and constraints

Both workspace cards and explicitly opened Obsidian board tasks are supported. Use existing authorized card resolution, revision checks, project catalog and T3 CLI. Never modify or delete source notes as part of handoff. An external agent is not a file lock; existing locks remain authoritative. Existing workspaces decode without migration or data loss. Preserve the existing unsent draft path and label it accurately.

## Behavior and acceptance criteria

- Space → Apps always exposes T3 Code for a selected card. When configuration or CLI is missing, explain what is needed and where to configure it; do not silently hide the entry or pretend a launch succeeded.
- Offer clearly distinguished Start and track and Prepare draft choices. Starting is an explicit user action; choosing a payload/project or preparing a draft does not submit a run. Keep the existing payload and project selection and applicable revision/authorization validation. The start sends the chosen payload to the selected configured project with applicable provider/model defaults, using the supported CLI. Support catalog entries usable by the CLI even without a repository; draft targets require repository identity.
- Report launch errors, missing configuration, stale revision, and missing CLI access visibly. Do not create an active indicator on failed or uncertain launch, nor automatically retry an uncertain launch. Suppress duplicate active manual starts for the same card. Cancellation has no side effects.
- After confirmed launch, persist the thread/run identity against the card that originated the handoff and show an accessible T3 in-progress indicator there in both board modes. A board task that links a note reads that note for its payload and joins but still tracks the originating task, so the indicator, duplicate guard, movement guard and completion belong to the task rather than the note. Track settlement using existing polling; unknown/unreachable stays tracked and is identified as unknown. On settlement clear the active indicator and movement guard. Manual Mark complete stops tracking and clears its guard without stopping T3. Other active tasks continue to guard movement. No indicator is inferred from a draft.
- Persist the record before describing tracking as durable. If T3 confirms the run but the workspace write fails, keep tracking in memory for the session, report that the record could not be saved and will be lost on relaunch, and never announce durable tracking. Do not silently drop the launch.
- A reload restores active tracking. Duplicate board headings and independent cards must not cause tracking to attach to another card. Revalidate board identity/revision before dispatch. Board task ids are line numbers, so a manual board run also records the board revision captured at launch; the indicator and guards attach only while that revision and the task text still match. Any external board edit detaches the run rather than risk misattribution, including when another task has identical text. A detached run stays tracked and remains findable through manual completion on the card, so it can always be cleared.

## Design and decisions

Use Prism and Sentinel patterns, keyboard accessible menu choices and an accessible card status label. Reuse automation lifecycle and movement semantics where safe; identify manual executions separately from configured rules. Project catalog remains user-configured; surface its path and format in actionable guidance. No new live lock protocol or unsupported T3 API is implied.

Tracking identity is separated from the payload target: the leader resolves payload text and joins through the focus (a linked note) while start and tracking use the originating card and task. Board attachment requires both the captured task text and the board revision captured at launch; a revision mismatch detaches instead of following a line id. A confirmed launch returns whether its record was persisted, so the UI can distinguish durable tracking from session-only tracking. Detached manual runs are listed for the card and can be cleared without stopping T3.

## Test plan

Write and observe failing behavior tests before implementation. Cover missing config and CLI, draft versus explicit launch, payload/project resolution, failed and duplicate launch, confirmed IDs, settlement/unknown/manual completion, persistence and correct card identity, with disposable files and isolated workspace. Run relevant tests and build. Exercise the native leader menu, launch and visible indicator, settlement or manual completion, cancellation and failure in disposable fixtures at normal and smaller sizes; record blocked checks honestly. Do not use real notes or projects for write tests.

## Evidence and remaining work

### Automated (2026-12-14)

- `swift test` executed 305 tests with 0 failures, including 22 behavior tests in `Tests/CrowCoreTests/ManualT3Tests.swift`.
- That file now exercises mode availability and actionable guidance for a missing CLI or catalog entries, catalog entries that are CLI-startable without a repository, draft entries requiring a repository, manual run identity/labels/unknown status, separation from configured rule runs, duplicate suppression, failed and stale launches recording nothing, manual completion leaving rule runs active, settlement, reload and legacy workspace decoding, the leader Apps/mode/completion rows including a detached-run detail, a real `ProcessT3CLIRunner` launch against a disposable script with provider/model defaults, board-task detachment after an external line shift, a linked-note board task tracking the originating task while sending the note payload, identical task text shifting onto a recorded line without misattribution, detached-run discovery and card-level completion, board-key parsing with `#` in file names, and a confirmed launch whose workspace write fails being reported as session-only while staying tracked in memory.
- Red/green: the first regression run of the new detachment and persistence tests executed against the previous implementation and failed 5 assertions in 2 tests. The identical-text shift reattached the indicator to a different task and hid the run from card-level completion, and a confirmed launch against an unwritable workspace still announced durable tracking. With the revision check temporarily removed from `attachedRuns`, the duplicate-text fixture failed 3 assertions: it attached to the shifted task, kept the movement guard on it, and rejected a fresh start as a duplicate. Both observations were made before the final implementation; the same tests now pass.
- `scripts/build-app.sh` produced `build/Crow.app`. `xcodebuild … build-for-testing` built the UI-test bundle.
- Test-first note: the first run of the new test file failed to compile because the new API did not exist. That compile failure was observed; a per-assertion behavioral red was not observed because the implementation landed before the next successful compile. No red/green claim is made beyond that.

### Native checks

- A disposable workspace, project catalog and executable fake `t3` script were created under the temporary directory with `CROW_WORKSPACE_PATH`, `CROW_T3_PROJECTS_PATH`, `CROW_T3_CLI_PATH` and `CROW_DISABLE_CAPTURE_URL=1`. The built app launched without writing its log.
- `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' -only-testing:CrowUITests/CrowUITests/testLeaderStartsAndTracksT3Card test` connected to the runner and launched the app, but the leader popup did not appear; the app was reported `Disabled` and the failure was at the first `Commands` assertion. The pre-existing `testLeaderSpaceMovesWorkspaceCardAndPreservesSource` failed identically in the same session, so the session's keyboard/focus routing is blocked rather than this change's menu. Direct AppleScript UI automation was also refused with `osascript is not allowed assistive access`.
- No native visual, keyboard, cancellation, small-window, VoiceOver or system appearance-setting pass is claimed. The nullable manual fields and title guard were verified at the model/store/process level, not by observing the rendered card indicator.

### Remaining work

- Verify the T3 mode menu, start, indicator, settlement, unknown status, manual completion, cancellation, failure feedback, detached-run notice and legacy draft path in the native app with disposable fixtures at normal and smaller window sizes.
- Verify VoiceOver announcements for the indicator, the detached-run notice and **Mark T3 Code complete**, plus Reduce Motion, Reduce Transparency and Increase Contrast.
- A manual board run detaches whenever the board revision changes externally, not only when its title changes, because line ids and duplicate task text cannot prove identity. The run stays tracked and the detached notice or leader completion row clears it; a stable Obsidian block id could allow reattachment later.
- The persistence-failure path is covered by pointing the store at an unwritable workspace path; the not-durable error and announcement were verified at the store level, not by observing the native alert or VoiceOver output.
- The CLI launch is synchronous on the main thread, matching existing automation dispatch; a slow T3 start can briefly block the UI.
