# Feature: Column automations

Board rule identity now follows the unique heading name. The [name-based binding spec](2026-12-18-automation-column-names.md) supersedes the historical line selector and occurrence rules below.

Status: implemented for rule matching, script dispatch, external-change acknowledgment, skip/completion tracking, Space rerun, T3 run start/settlement through the supported T3 CLI, terminal rule/script inspection, a split plaintext script editor beside an explicitly started interactive shell, guarded external-editor saving for `rules.yaml`, keyboard column assignment, enable/disable, reordering and missing-script creation with exact reviewed revisions, and duplicate-heading occurrence fingerprints for board-column selectors

Date: 2026-12-04

Related: [Inbox](2026-12-04-inbox.md), [URL capture](2026-12-04-add-card-url-scheme.md), and [agent sessions](2026-12-02-leader-key-agent-sessions.md).

## Problem and outcome

Users can configure which plaintext scripts or agent actions Crow runs when cards are added, edited or removed in specific columns, including Inbox. The user can change the rules and scripts easily. Crow runs an applicable action when its classification conditions match deterministically. For example, dropping a spec card into Build can hand it off to T3 Code.

## Scope and constraints

- Scripts live in a folder. Rule configuration associates a column, event and deterministic match with a script or agent action. The project and model settings apply to agent handoffs where supported.
- A URL, linked document or self-reported origin must never select an arbitrary executable or supply shell syntax to be evaluated. Only locally configured scripts are eligible. Cards submitted through valid external URLs may trigger matching enabled Inbox rules without per-card approval. Treat incoming fields and linked Markdown as data.
- For the Build handoff, determine the destination T3 project from the linked Markdown document's front matter, submit the handoff and start the run automatically. Each agent rule has an optional model setting displayed as **Use T3 default** when unset. Markdown front matter can override the rule setting. If the effective explicit model is unavailable, use T3's default. For this example, bind the existing `project` field to a configured T3 project identifier and optionally bind `model` to the requested model identifier. The integration must report whether the run actually started.

## Per-column action configuration

Inbox and every other column can configure their own actions. Each rule declares its event, deterministic match conditions, which card or linked-document fields supply action inputs, and which inputs are required. A column name has no built-in action meaning. Match conditions determine whether the rule applies. Required inputs determine whether the matched action can run. A missing required input on an applicable rule produces a visible, actionable error without undoing the card change.

| Example column | Configured action | Example inputs |
| --- | --- | --- |
| Build | Submit a T3 run | Project from linked Markdown front matter, optional fallback project from the rule, optional model override from front matter |
| Slack Send | Reply to a Slack message | Message URL from front matter and a configured reply input |

Slack Send illustrates the configuration model. A Slack integration is outside this feature's implementation scope. The examples do not exhaust the fields a user can configure.

For the Build example, when the front-matter project is missing or cannot resolve and there is no valid configured fallback, keep the card in its saved column, report the missing or unresolved project, and offer a rerun from Space after correction. An optional fallback belongs to that rule. Crow never guesses a project from the column name. Allow bindings to card title, origin, tags, Linkage plugin/type and named scalar front-matter fields. Match with presence, equality or containment predicates combined with AND. A configured fallback covers missing or unknown projects. Ambiguity requires correction.

### Editing rules and scripts

Provide a column-level configuration surface for assigning rules, enabling them and changing their order. Store script actions as plaintext shell scripts in the configured scripts folder. Support shell scripts with their chosen shell interpreter. Open a script from its rule in Crow's plaintext editor alongside an interactive terminal, following the existing [split editor and terminal](2026-12-02-leader-key-agent-sessions.md) interaction. Saving a script makes the saved version available to subsequent triggers. Editing or opening its terminal alone does not execute the script. Rule definitions are also plaintext and can be edited outside Crow. Crow flags external rule changes and identifies the affected rule or file. A valid external edit takes effect only after the user acknowledges it in Crow. Pending edits supply no executable configuration. An external edit to a rule or its shell script pauses new launches of each affected rule until the user acknowledges the valid changed version. A shared script edit pauses every rule that references it. An action already running continues and remains tracked according to its completion behavior. Check the pause before dispatch, including for rules queued behind another action. Use versioned YAML for ordered rule definitions and document the schema. Require acknowledgment of the exact changed revision of a rule or script.

## Behavior and acceptance criteria

- Given a configured column and a committed event whose classification matches an enabled rule, Crow runs the configured script or starts the configured agent action automatically.
- Given a committed cross-column move, the source can listen for Removed and the destination can listen for Added. A saved edit outside Crow can also be listened to as Edited when Crow detects it. Configure the action independently for each event.
- Given several enabled rules match a single event, run all matching rules in the configured order. For a T3 agent action, continue to the next rule after T3 confirms launch. The next rule does not wait for the thread to settle. For a shell script, wait for process exit before continuing. If an action fails, record its failure and continue with the next matching rule.
- If an event would trigger a rule while it is paused, record the action as **Skipped** with the reason. Acknowledgment resumes eligibility for new events. The user can deliberately trigger the skipped action from the card's Space menu when eligible.
- Given a nonmatch, cancelled mutation or failed save, Crow dispatches no action for that event.
- Duplicate column names identify distinct targets. Bind rules to column identities independent of display names. If an external board change prevents unique resolution, pause the binding and offer rebind.

### Run tracking and movement

- If Obsidian or another editor moves a card while an automation task still blocks movement in Crow, show the placement from the saved board and continue tracking the original task. Defer destination automation while the original task is unresolved. Once the original task clears, the destination action is available for manual triggering from the card's Space menu.
- Crow allows one active execution per card and rule. Suppress duplicate launches while that execution is starting or active. A different rule may run concurrently on the same card.
- Show an accessible **In progress** indicator and keep the card's in-app movement blocked while any task still requires completion. Apply the guard to each in-app move entry point. Completion of one task leaves any other unfinished tasks in place.
- Each task type declares how completion works. A script process exiting and a card task being complete are separate outcomes.

| Completion behavior | When configuring a task | What Crow observes |
| --- | --- | --- |
| T3-tracked | Choose for a task that starts a T3 thread. The action must return a way to identify that thread. | When T3 reports the thread settled, Crow clears this task's in-progress state automatically. The user can also mark the task complete while the thread is running. Crow stops tracking that thread and clears the task's movement restriction. The thread continues running in T3. |
| Manual | Choose for work that only the user can declare complete. | The card stays in progress until the user marks the task complete. A script exit alone does not complete it. |

For example, a **Build** rule can start a T3 thread and track its lifecycle. A **Review** rule can run a script that requests a review and then leave the card in progress until the user marks the review complete. The rule editor and user documentation must explain the chosen completion behavior and how the user can clear a completed task. Default T3 tasks to tracked completion and shell tasks to manual completion. An unreachable thread stays tracked with an unknown status and offers Refresh or Mark complete.

### Rerun from the Space menu

The selected card's Space menu offers an action to trigger an automation again after it settles or is marked complete. For a destination action held back by an external move, the menu offers a manual trigger after the earlier task clears. The menu must identify the action when several are available. At invocation, resolve the current rule configuration and matching inputs, including the current script, model and project. Apply the same matching and dispatch checks as automatic dispatch. An active tracked execution for the same card and rule blocks a duplicate launch. Once the user marks the task complete and stops tracking it, allow an immediate rerun even if the earlier T3 thread is still running. The new launch leaves the earlier thread running.

## Design and decisions

```mermaid
flowchart LR
    Save["Committed card change"] --> Match{"Enabled configured rule matches?"}
    Match -->|No| End["Finish"]
    Match -->|Yes| Run["Invoke configured script or agent action"]
    Run --> Result["Record outcome"]
    Run -->|Agent run started| Active["In progress · movement blocked"]
    Active --> Policy{"Task completion behavior"}
    Policy -->|T3-tracked| Thread["Thread settles or user marks complete"]
    Policy -->|Manual| Manual["Wait for user to mark complete"]
    Thread --> Complete{"All task completion conditions met?"}
    Manual --> Complete
    Complete -->|Yes| Movable["Movement available"]
    Complete -->|No| Active
```

Use **Column → Automations** for rule management. Send versioned event JSON to scripts via standard input. Use the acknowledged script with its configured interpreter, controlled environment and working directory. Keep event data separate from invocation syntax. Record action outcome and actionable errors. Observe external saves to known boards and linked Markdown while Crow runs. Establish a baseline at launch without replaying offline edits. Deduplicate repeated notifications for the same observed change and suppress events when external card identity is ambiguous. Keep in-flight configuration fixed at dispatch. Never automatically retry an uncertain launch. Suppress automation-originated recursive events where causality is known and bound repeat dispatch for feedback loops.

## Test plan

Start with failing event and classification tests. Use scripts that record fixture events without contacting external services. Verify triggered and suppressed events, script failure, duplicate names, equivalent active runs, the movement guard across native entry points, explicit completion, immediate rerun after tracking ends while the earlier thread continues, changed settings at rerun, split script editing and explicit saving, external rule and shell script acknowledgment before activation, skipped events with no automatic replay, failure continuation, multiple matches in user order with T3 launch and script exit boundaries, column-specific required inputs, missing projects with and without a fallback, retries and the agreed T3 behavior through a disposable board.

## Evidence and remaining work

### Observed evidence (2026-12-06)

- `swift test` executed 214 tests with 0 failures. Automation tests cover versioned YAML decoding and ordering, presence/equality/containment with AND, ordered shell dispatch and waiting, failure continuation, confirmed T3 launch continuing immediately, CLI-started T3 runs with returned thread/run ids, required-input failures, external rules/script detection, invalid external rules, skipped events with no automatic replay, duplicate suppression, completion, and immediate rerun with current settings. Store tests cover post-capture and post-filing dispatch, external script edit → skipped → acknowledgment → resumed, active-run marking, movement blocking and Space rerun choices.
- Native fixture run used a copied `rules.yaml` and disposable shell script. After the app started, editing `rules.yaml` outside Crow caused the next capture’s matching action to be recorded as **Skipped** with the changed-rules reason. Acknowledging through the native Inbox menu updated the acknowledged revision, and the next capture ran the script and appended its event JSON. The script event contained the versioned card, column, title, origin and tags fields, and the JSON was delivered on standard input.
- Native Build verification used a disposable T3 project and `CROW_T3_PROJECTS_PATH`, then filed an Inbox capture into Work through the native menu. Crow invoked `t3 thread start`, stored `threadId` `mcp:31ca53a4…` and `runId` `run:thread:mcp%3A31ca53a4…:ordinal:1`, and reported status `preparing`. After the agent finished, the tracking poll changed the run to **complete**, status `completed`, with the T3 thread link. A separate CLI probe observed `preparing` → `running` → `completed` and a completed `t3 thread show --json` result.
- Implementation decisions: rules bind to stable identities (`inbox`, `workflow:<status>`, `board:<path>#<column id>`), not display names. Manual shell tasks remain **In progress** after process exit so the user can declare completion, as the contract distinguishes process exit from task completion.
- T3 support: T3 Code ships a supported CLI. `t3 thread start --json --title … [--provider … --model …] <project|path> -` prints `{threadId, projectId, runId}`; `t3 thread show --json --messages 0 <threadId>` reports `status`, `activeRunId`, pending requests/background tasks, provider/model and link. Crow now uses this CLI for automation starts and polls it for settlement. The project catalog was extended with optional `path`, `provider` and `model`; a project id or path is accepted. If an explicit model has no provider instance, Crow uses T3’s default instead of sending an unaddressable pair.
- Remaining work: the terminal rule screen inspects rules, edits the versioned `rules.yaml` through the external editor, opens or creates a script in the split editor and now offers keyboard column assignment, enable/disable and reordering with exact reviewed revisions (see the later section). T3 model availability is not enumerated by the CLI, so an unknown-but-addressed model is reported by T3 rather than pre-validated; a model without a provider instance falls back to the project default. The Space popup and movement guard were not observed because this automation session has no Crow window; the Space rerun model and movement guard have behavior-test evidence.

### Terminal rule and script editing (2026-12-14)

- The terminal TUI adds `Space u r`, the full action menu row **Rules and scripts…** and the palette command **Rules and scripts…**. The keyboard-only surface lists every configured rule with its stable column, event, action, enabled/order state, completion behavior, resolved script path, exact script revision and pending acknowledgment state. Duplicate headings and T3 bindings remain data, not executable input.
- `e` opens `rules.yaml` in `$VISUAL`/`$EDITOR` using an isolated draft outside the automation folder, so an unfinished or invalid edit is never executable configuration. A retained draft is never silently replaced; `d` discards it explicitly. A save is revision-checked against the file that was opened; an external change keeps the draft and the external version. `Enter` or `s` opens the selected script action's source in the split editor described below. A script outside the automation folder stays visible but is not editable from Crow.
- A successful rules save records no acknowledgment, dispatches no event and runs no process. The affected rules remain **Skipped** until the user explicitly acknowledges the exact new rules and script revisions from the same screen. Relative script names resolve against the automation folder for display, editing and the dispatch pause, matching the executor's working directory.
- Behavior tests and a disposable real-PTY run with a text editor fixture and a non-executing marker script cover the red/green evidence, rules saves, the missing-rules creation path, invalid rules rejection, source-revision conflicts, explicit acknowledgment and the 32×14 layout. See the [automation configuration evidence](../handoffs/2026-12-14-terminal-automation-config-evidence.md).

### Split script editor and interactive shell (2026-12-14, later)

- The selected script opens in an in-app plaintext editor beside a terminal pane. Opening reads the exact source into memory only: it creates no draft file, starts no process, acknowledges no revision and dispatches no event. The buffer supports typing, newline, backspace, delete, arrows, Home/End and page moves.
- `ctrl+s` reuses the revision-checked script save. A successful save leaves the new script revision pending until the user explicitly acknowledges it; it runs nothing. A conflict keeps the local buffer and the external file. Closing a dirty buffer requires an explicit discard confirmation.
- The interactive shell starts only from an explicit `ctrl+t`. It launches `$SHELL` (falling back to `/bin/sh`) with no command arguments and the automation folder as its working directory. The configured script path is never supplied to the shell, so every typed command is strictly user input. `ctrl+c` reaches the shell while it owns focus. `ctrl+\` closes the split and stops the shell; the script never runs from this screen.
- Behavior tests cover opening without a process, acknowledgment or dispatch; editing and saving; save conflicts; explicit shell start and typed input; refusing an outside script; dirty-buffer confirmation; and the 32×14 layout. A disposable real-PTY run at 120×30 edited and saved the marker script, started `/bin/sh`, typed a command and observed its output without the marker script executing, then acknowledged and edited `rules.yaml`. See the [split editor evidence](../handoffs/2026-12-14-terminal-automation-split-evidence.md).
- Limits: the shell and unsaved split buffer are process-local and are not persisted across a Crow quit; the shell inherits the user's environment and startup files and is not sandboxed. The assign/enable/reorder controls are covered in the later section below.

### Queued dispatch rechecks (2026-12-14)

- The terminal dispatcher asks the host for a fresh pending-change snapshot immediately before every matched action that has not started. An external rule or script edit made while an earlier blocking script runs therefore records the later rule as **Skipped** with the exact change reason instead of launching the dispatch-time configuration. An action already running keeps its dispatch-time configuration and completion behavior. A skipped event is recorded once and never retried automatically.
- A changed rules document pauses every rule in the dispatch snapshot, including a rule the edit removed or renamed. A changed shared script pauses every rule that resolves to that file. The message from the acknowledged-change check is preserved in the skipped run.
- The OS script executor verifies the exact acknowledged script revision immediately before launching and records a mismatch as **Skipped**, not a process failure. An acknowledgment made during an earlier action applies to the still-unstarted action with its newly reviewed bytes, while the rule, interpreter and completion behavior stay fixed at dispatch. Because the process boundary reopens the configured path at exec, a change made between that final read and the kernel exec is still possible: the window is narrowed, not eliminated. T3 launches have no equivalent byte check, so their remaining gap is the final recheck-to-launch interval.
- Behavior evidence: `TestDispatchRechecksBeforeEachQueuedActionAndSkipsChangedScript`, `TestRuleEditPausesQueuedT3ActionWithoutStoppingInFlightScript`, `TestOSScriptExecutorRefusesBytesChangedAfterReview`, and the host fixture `TestQueuedRuleIsSkippedWhenItsScriptChangesDuringEarlierAction` ran red before implementation and pass with the full Go suite (see the [queued dispatch handoff](../handoffs/2026-12-14-terminal-queued-dispatch-evidence.md)).

### Keyboard assign, enable and reorder controls (2026-12-14, later)

- `Space u r` now exposes the remaining column-level controls in the same keyboard-only rules screen. `t` enables or disables the selected rule, `J`/`K` move it one position down or up in configured order, and `c` opens an ordered column chooser. Each change has an explicit confirmation that names the rule and states that no automation runs.
- The column chooser lists Inbox, the fixed workspace statuses and the columns of locally known readable marked Kanban boards (current, open, recent, standalone-view and rule-referenced boards). Duplicate headings keep their source-column identity and occurrence label. A board choice is checked against the exact board revision the chooser displayed; an unreadable or changed board is refused rather than guessed.
- Every edit requires the exact `rules.yaml` revision the screen displayed. The host rewrites the versioned YAML node tree, so comments, unknown fields and unrelated rules stay in place. Enablement and assignment change only the selected rule. Reordering swaps the two moved rules' sequence positions; rules that already carry explicit `order` values are updated to their new positions while rules using the default file position are untouched.
- A successful edit never acknowledges the new revision, writes an acknowledgment, dispatches an event or starts a process. The affected rules remain **Skipped** and the screen says so until the user presses `a` and confirms the exact new rules and script revisions.
- When a rule references a missing script inside the automation folder, `Enter`/`s` opens an empty split-editor buffer. Only an explicit `ctrl+s` creates the file (`0700`, exclusive create) with the exact reviewed rules revision and an active reference check. If the rules changed or a file appeared meanwhile, the buffer is kept and the existing file is not replaced. Creating, opening or typing runs nothing and the new script waits for acknowledgment.
- Behavior tests cover enablement, reordering, workspace assignment, stale-revision refusal, missing-script creation, unchanged unrelated rules/comments and no dispatch. A disposable macOS ARM64 PTY run created a missing script, enabled a rule, assigned it to Work, reordered it and quit without executing a marker script; a 32×14 PTY run rendered the new column chooser within the window. See the [rule controls evidence](../handoffs/2026-12-14-terminal-rule-controls-evidence.md).
- Limits: the chooser only offers boards the terminal workspace already knows about (it does not scan a vault), and a board that is renamed or restructured later still pauses through the existing binding review. The visual surface edits the same plaintext YAML contract as the external editor; it is not a separate store. No acknowledgment is carried through an edit, including a disable, so automation stays paused until the user reviews the new revision.

### Duplicate-heading occurrence fingerprints (2026-12-15)

- A board-column selector remains the revision-scoped source line index (`board:<path>#<column id>`). Beside `columnName`, a rule may also record `columnOccurrence` (its 1-based position among headings with the same trimmed name) and `columnOccurrences` (how many such headings existed). The pair is written only by an explicit column assignment or an explicit rebind; Crow never derives or rewrites it during dispatch, acknowledgment, observation or a plain review.
- A rule whose heading is unique is current without a fingerprint, as before. A rule that records a fingerprint is current only when both the heading name and the occurrence pair match the column on the selector. If the heading name matches but another identically named column now sits on the selector line, the binding is **shifted** when the duplicate count is unchanged and exactly one column holds the recorded occurrence; otherwise it is **ambiguous** with no suggestion.
- A rule without a fingerprint that binds one of several identically named headings is **ambiguous** and pauses. This is a deliberate conservative change for older rule documents: line index plus title cannot prove which duplicate the user meant. A rule without a fingerprint on a unique heading stays current.
- Both states join the existing binding pauses, so an event that would match records **Skipped** with the rebind reason instead of running against the column that reached the old line. The leader, action menu and palette review surface lists them; Return opens the ordered column chooser, the confirmation names the old selector and the chosen occurrence, and applying it rewrites only that rule's selector, heading name and occurrence pair through the revision-checked YAML round trip. An already-enabled acknowledgment is carried forward only for the exact resulting revision, and rebinding enables, dispatches, claims and runs nothing.
- The chooser's labels already distinguish duplicate occurrences, so an ambiguous or shifted duplicate is resolved by an explicit choice rather than a guess. Assignment through the rules screen records the same pair for the chosen board column, so a newly assigned duplicate does not immediately pause.
- Limits: the fingerprint proves continuity only up to duplicates that preserve both the occurrence and the total count. Swapping two identically named columns while keeping the same number and order of identical headings cannot be distinguished from the selector and heading, and no card-content fingerprint is stored because cards legitimately move and change. A non-cooperating writer can still change the board between the final revision check and the write, as with every terminal `safeio` edit. Renamed headings, missing boards and shifted unique headings keep the existing review behavior.

### Linked-note front matter action (2026-12-17)

Action type `frontmatter` (required `property` and `value`) is documented in the [linked-note column automation spec](2026-12-17-linked-note-column-automation.md). It reuses the same versioned rules, acknowledgment, external-edit pause, ordered dispatch, run recording and column-selector/stale-binding safeguards; it resolves the first authorized Markdown/wiki note link on a committed board card and writes only that note's scalar front matter with revision/lock/draft checks, completing immediately on success or failure.
