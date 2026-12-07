# Feature: Column automations

Status: implemented for rule matching, script dispatch, external-change acknowledgment, skip/completion tracking, Space rerun, and T3 run start/settlement through the supported T3 CLI; the split script/terminal editor remains incomplete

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
- Remaining work: the rule editor is currently Settings plus the plaintext `rules.yaml`; scripts open in the default editor rather than Crow’s split editor alongside an interactive terminal. T3 model availability is not enumerated by the CLI, so an unknown-but-addressed model is reported by T3 rather than pre-validated; a model without a provider instance falls back to the project default. The visual rule-management surface, Space popup and movement guard were not observed because this automation session has no Crow window; the Space rerun model and movement guard have behavior-test evidence.
