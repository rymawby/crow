# Feature: Leader Key agent sessions

Status: implemented 3 December 2026; focused-card targeting amended 3 December 2026; portable
terminal provider selection and history switching added 14 December 2026. Codex and OpenCode meet
the shared provider contract in a disposable fixture; Claude is unavailable because its CLI is not
installed. T3 native draft creation and restore were verified at the model/link level but not by
opening a new T3 draft in this pass; see Evidence.

Date: 2026-12-02

Related: [Product spec](../../SPEC.md), [Leader Key](2026-12-01-leader-key.md),
[Edit selected card](2026-12-02-leader-key-edit-selected-card.md),
[Command Palette](2026-12-02-command-palette.md), and
[Leader command registry](../adr/006-leader-command-registry.md).

## Problem and outcome

The Markdown behind a file card is the work product. The user can revise it
manually and with an AI agent inside Crow over several passes, then archive the
card when the work is complete. A joined reusable prompt prepares the card for a
particular workflow and is visible on the card. The user can bring that prompt
into an in-Crow session or carry it into a separate T3 Code handoff.

## Scope and constraints

- **Confirmed** — In-Crow agent editing targets the focused card, not merely the
  containing board. **Amended 3 December 2026:** a board card that is a wiki link to a
  Markdown file resolves to that file; a plain board card becomes a task-scoped session
  whose draft is the card text and whose explicit Save writes only that card back into
  the board. The same focused-card rule applies to edit, reveal, T3 and join actions.
- **Confirmed** — Host interactive sessions inside Crow and support Codex,
  Claude and OpenCode. Open new sessions with the user's default provider
  selected and allow switching before sending. Show the provider's embedded
  terminal interface alongside Crow's Markdown editor.
- **Confirmed** — A joined prompt prefills the provider's terminal input in a
  new session. The user can edit it there before sending. On resume, prefill
  newly joined prompts if the input is empty. Otherwise offer **Insert joined
  prompts** and preserve anything already typed.
- **Confirmed** — Reopening the agent session for the same card resumes the
  previous conversation, including after Crow relaunch. Provide an explicit
  **New session** action that preserves the previous conversation in a
  per-card session history. The user can reopen an earlier conversation.
- **Confirmed** — Returning to the board while an agent is working leaves the
  session running. Show the activity on the originating card.
- **Confirmed** — Different cards can run concurrently, with at most one
  active run per card, including runs opened from that card's history.
- **Confirmed** — Process background results in the originating session's
  current edit mode. Show pending unsaved edits or review on that card.
  Saving still requires an explicit user action.
- **Confirmed** — On quit during an active run, warn and offer **Stay** or
  **Stop runs and quit**. Keep completed conversation history.
- **Confirmed** — Joining is a separate action from opening an agent session.
- **Confirmed** — Use `Space Shift+A` for the in-Crow session and keep
  `Space a` for Apps. Both bindings appear distinctly when applicable.
- **Confirmed** — A card can hold multiple joined prompts. Compose them in
  join order and persist them across relaunches. Clear the prompts used after
  sending them to an in-Crow session or completing a T3 handoff. Opening,
  cancelling or a failed dispatch does not consume them.
  Each selection appends a distinct join, including a repeated selection of
  the same prompt.
  A successful in-Crow submission consumes the batch inserted into that
  input, even if the user rewrote or deleted part of the prefill. Joins added
  later are outside that batch.
- **Confirmed** — The join model can represent different kinds of items,
  including files. Let the user remove individual joins or clear the stack.
  To change the order, remove and rejoin. File joins ship with this feature. Joined files become read-only
  references inside Crow and appear as supported file links in the unsent
  T3 draft.
- **Confirmed** — Default to Direct apply with Undo. A **Review changes**
  toggle beside the composer switches to review before apply. Both modes edit
  the Crow draft. The toggle is session-local. Every new session starts in
  Direct apply. Only an explicit Save (`⌘S`) writes the Markdown.
- **Confirmed** — Start with the selected Markdown. The user can explicitly
  add other existing files as read-only context. The selected Markdown is
  the only editable target for the session.
- **Existing contract** — Crow implements `Space a` for Apps, with applicable
  rows for T3 Code, Obsidian and the default editor. T3 prepares an unsent
  draft in a configured repository.
- **Confirmed** — `Space a t` keeps the existing payload and project choosers.
  Prefix the chosen payload with joined prompts in join order.
- **Confirmed** — `Space j p` includes the built-in **Write a spec** prompt and
  custom Markdown prompts loaded from a local folder. Use filenames for
  custom names and numeric keys for selection. Reserve `s` for **Write a spec**.
  Each join stores a snapshot of the display name and prompt text. Editing,
  renaming, or deleting the prompt file leaves existing joins intact.
  Choose the folder in Crow Settings and refresh its prompt list each time
  the Prompts menu opens.
- **Confirmed** — On T3 handoff, consume the included joins when macOS accepts
  the link and offer **Restore joined prompts** for a downstream failure.
  Describe this state as link delivery. Draft creation remains unconfirmed.
  Keep one restore entry per card across relaunches. Its lifetime ends on
  restore or the next accepted T3 handoff on the same card.
  Restore prepends the consumed snapshots to newer joins, preserving the
  order within each group.
- **Confirmed** — If the composed T3 prompt exceeds the existing link limit,
  show the limit and let the user go back and choose a smaller payload.
  Preserve all joins on this path and avoid truncating the prompt.
- **Confirmed** — Archiving keeps an active run going and retains the card's
  conversation history and joined prompts.
- **Existing constraints** — Crow preserves independent source files and
  revision-checks its own writes. A session that edits a file externally requires
  explicit behavior for dirty Crow drafts, conflicts and locks.

## Behavior and acceptance criteria

| Given | When | Observable result |
| --- | --- | --- |
| An eligible workspace file card is highlighted | The user presses `Space Shift+A` | An agent session opens inside Crow for that card's underlying Markdown. Lowercase `Space a` continues to open Apps. |
| An eligible workspace file card is highlighted | The user presses `Space j`, then `p` | The Leader Key submenu shows available prompts. |
| The prompt submenu is visible | The user chooses `s`, the spec-writing prompt | Crow returns to the board and shows the joined prompt on the same card. This action creates a join without opening an agent session. |
| The card has a joined spec-writing prompt | The user opens a new agent session from the card | The provider's terminal input contains the editable prompt. The prompt is submitted only when the user sends it. |
| The user joins two prompts in order and relaunches Crow | They open a new session | Both prompts are prefilled in join order. Cancel leaves them joined. Successful Send consumes the prompts included in that send. |
| A card has an existing conversation | The user relaunches Crow and opens the card's session | Crow resumes the previous conversation without resending its initial prompt. **New session** starts a fresh conversation and the old conversation remains reopenable from that card's history. |
| An agent is working on card A | The user returns to the board and highlights card B | The run continues and card A shows activity. The run stays associated with card A throughout. |
| Card A has an active run | The user tries to start another run on card A, or starts one on card B | Crow prevents the second run on card A. Card B can run concurrently. |
| An agent returns an edit while the board is visible | The originating session is in Direct apply or Review changes | Crow processes the edit in that mode and shows pending work on the originating card. The file stays unchanged until explicit Save. |
| At least one run is active | The user asks Crow to quit | **Stay** cancels quitting and leaves runs active. **Stop runs and quit** stops active runs and retains completed conversation history. The existing unsaved-draft guard still applies. |
| A resumed session has a newly joined prompt | The user reopens it with empty or non-empty terminal input | Empty input is prefilled. Non-empty input stays intact and Crow offers **Insert joined prompts**. Neither action submits the prompt. |
| The card has joined prompts | The user chooses `Space a t` and completes both choosers | The prepared unsent T3 draft contains the joined prompts in order followed by the selected payload, in the selected project. |
| macOS accepts a T3 link containing joins | The user discovers the draft failed to appear | Crow offers to restore the consumed prompt snapshots to their originating card, in their original order. If macOS rejects the link, the joins remain available. |
| A custom prompt is joined | Its source file is edited, renamed, or deleted | The card still displays and sends the original joined name and text. |
| A prompt is already joined | The user selects it again | A second independent copy appears after the first and participates in composition. |
| A card has several joins, including repeated entries | The user removes one entry or clears the stack | Removing one leaves the others in order. Clearing removes all entries. Neither action changes the source files. |
| The composed T3 prompt exceeds 8,000 UTF-16 units | The user completes the choosers | Crow shows the limit and offers to return to payload selection. No link is opened and all joins remain. |
| A whole-file workspace card represents an Obsidian Kanban board | The user opens Leader Key | The in-Crow agent command is shown. When a task is focused, the command targets that focused card, not the whole board. Join is available in the same context. |
| An opened board task is `[[Other note]]` | The user runs edit, reveal, agent, T3, or join | The action targets `Other note`; the board file is not substituted. |
| An opened board task is plain text | The user runs agent | The session draft is the focused card's Markdown, and explicit Save writes that card back into the board without changing other cards. Reveal is disabled because there is no linked file. |
| The selected prompt folder changes on disk | The user reopens the Prompts menu | The menu reflects current files and retains the built-in prompt. |
| Card A has an available T3 restore entry | Crow relaunches or card B hands off to T3 | Card A's restore entry is still available. A subsequent accepted handoff on card A supersedes it. |
| A T3 restore contains prompts A and B, and the user has since joined C and D | The user restores the handoff | The stack reads A, B, C, D. The restore entry is consumed. |
| The terminal input contains a joined batch | The user edits the prefill and sends successfully | Crow consumes that entire batch and preserves joins added after it was inserted. |
| A card has an active run, history, and unused joins | The user archives it | The run continues on the archived card. History and joins stay attached. Results use the originating session mode and still require explicit Save. |
| Direct apply is active | An applicable AI edit arrives | The selected Markdown draft reflects the edit and supports Undo. Disk contents change only after a successful explicit Save. |
| Review changes is active | An applicable AI edit arrives | Crow shows the proposed changes and waits for Apply. Rejecting them leaves the draft unchanged. |
| A reference file has been added | The agent proposes changes to it | The reference file is never edited through the session. |
| The user has set a default provider | They open a new session | Crow selects that provider and lets the user switch before sending. |
| A previous session used Review changes | The user opens a new session | The new session starts in Direct apply. |
| Direct apply is active and the agent proposes edits to the introduction and conclusion | The user has edited the introduction since sending | Crow applies the clear conclusion edit with Undo, preserves the current introduction, and shows only the introduction conflict for review. |

## Design and decisions

Reuse the [Leader Key popup design](2026-12-01-leader-key.md#design-and-decisions)
and the existing terminal-appropriate Prism styling (the native design handoff
was retired with the native app; see [ADR 033](../adr/033-retire-native-macos-app.md)). This sketch is
provisional. The joined prompt and session feedback need distinguishable text
and accessible labels. Position and available actions are open.

```text
┌─ Space › Join › Prompts ─┐    ╭──────────────────────────╮
│ s   Write a spec         │    │ Improve workspace search │
└──────────────────────────┘    │ Prompt · Write a spec    │
                                ╰──────────────────────────╯
```

**In-Crow design.** Pair the existing Markdown editor with the provider's
embedded terminal interface. The user can keep typing while the agent works.
Direct apply merges applicable changes into the Crow draft as an undoable
editor action. Review mode shows the changes first. Save uses Crow's existing
coordinated, revision-checked write path.

**Integration constraint.** A terminal alone is insufficient. The provider
must work against a Crow-managed draft or equivalent isolated copy, and edits
must return through Crow's apply/review path. The provider must not have a
direct write path to the original note or read-only references through this
session. A staging directory alone does not enforce that boundary. Verify
each provider can support terminal interaction, an editable unsent prompt,
and exact conversation resume within that boundary before choosing adapters.
The unsent prompt belongs in the provider's terminal input. Apply the same
contract to Codex, Claude and OpenCode. If a provider cannot meet it, show
that provider as unavailable with a specific explanation. Preserve the draft,
joins and history. Never silently switch providers or claim a fallback meets
the contract.

**Concurrent editing rule.** If the user changes a different section
while the agent is working, preserve that typing and apply or offer the AI
change to its intended section. If a response contains both clear and
conflicting edits, process the clear edits in the active mode and present
only the conflicting edits in the conflict review. For a conflict or
ambiguous target, preserve the user's current text and offer comparison. Never
silently replace the current draft with a stale full-document response.
An external disk edit remains subject to Crow's existing save conflict guard.

```mermaid
flowchart LR
    Send["Send instruction with current draft"] --> Result["AI returns edits"]
    Result --> Compare{"Classify each edit against current draft"}
    Compare -->|"Overlap or ambiguity"| Conflict["Keep affected text and show comparison"]
    Compare -->|"Yes, review mode"| Review["Show diff and wait for Apply"]
    Compare -->|"Yes, direct apply"| Draft["Apply to draft with Undo"]
    Review -->|"Apply"| Draft
    Draft -->|"Save"| Disk["Run normal revision and lock checks"]
```

```mermaid
flowchart TD
    Card["Highlighted workspace file card"] --> Leader["Space opens Leader Key"]
    Leader -->|"j"| Join["Join menu"]
    Join -->|"p"| Prompts["Prompts"]
    Join -->|"f"| Files["Pick files to join"]
    Files --> Updated
    Prompts -->|"s"| Attach["Join Write a spec to the card"]
    Attach --> Updated["Card shows joined items"]
    Updated --> Leader
    Leader -->|"Shift+A"| Resolve["Resolve selected file and ordered joined prompts"]
    Resolve --> Existing{"Previous conversation for this card?"}
    Existing -->|"Yes"| Session["Resume conversation in embedded terminal"]
    Existing -->|"No, or New session"| Prefill["Open terminal and prefill any joined prompt"]
    Prefill -->|"User sends"| Session
    Session -->|"Return to board during run"| Running["Keep running and show activity on this card"]
    Running -->|"Reopen"| Session
    Session --> Revise["Revise the Markdown manually and with AI"]
    Revise -->|"Another pass"| Session
    Revise -->|"Work complete"| Archive["User archives the card"]
    Leader -->|"a then t"| T3["Prepare T3 Code handoff with any joined prompt"]
```

### Join delivery

```mermaid
stateDiagram-v2
    [*] --> Joined: Add prompt or file
    Joined --> Prepared: Prepare input or T3 payload
    Prepared --> Joined: Cancel or dispatch fails
    Prepared --> Consumed: Provider accepts manual send
    Prepared --> Restorable: macOS accepts T3 link
    Restorable --> Joined: Restore before newer joins
    Restorable --> Consumed: Next accepted T3 handoff
```

Track the prepared batch by join identity so edits to input or duplicate prompt
names cannot consume later joins. For T3, preserve the selected project and
payload and include supported file links as draft text. A file link does not
grant the recipient permission to read the underlying file.

| Given | When | Observable result |
| --- | --- | --- |
| A card has a joined file | The user sends from an in-Crow session | The file is available as read-only context. Only the selected Markdown draft can receive edits. |
| A card has joined prompts and files | The user completes a T3 handoff | The unsent draft contains the ordered prompt prefix, selected payload, and supported file links. The consumed batch remains restorable. |
| A provider cannot satisfy the shared contract | Crow presents providers | That provider is unavailable with the specific reason, and any compatible provider remains selectable. |

### Implementation defaults

- Use `Space j f` to open a native file picker. Cancel preserves the join
  stack. Keep session-only **Add reference** and **Remove reference** controls
  alongside joined context. Removing a reference cannot retract context
  already sent to a provider.
- Persist file joins as authorized references, separate from prompt text
  snapshots. Re-resolve and read them when sending. Explain missing, denied,
  or unsupported files before dispatch and let the user remove or replace
  them. Preserve joins when dispatch fails.
- Keep default provider selection in Crow Settings. If it is unavailable,
  show the reason and offer an explicit selection. A history entry resumes
  with its recorded provider and conversation identity. If resume fails,
  retain the entry and offer Retry or New session.
- Seed each turn from the current draft, including unsaved edits. Group the
  non-conflicting edits from a response as one undoable action. Revalidate
  reviewed changes when the user applies them.
- For custom prompts, list readable Markdown files from the selected folder
  in filename order. Use `1`–`9` and `0` for more, consistent with Leader Key
  paging. Retain the built-in prompt if the folder is absent or inaccessible.
- If no T3 project is usable, explain what needs configuration, leave the
  joins intact, and keep Crow's in-app session available.
- On quit, resolve the active-run warning first. After **Stop runs and quit**,
  freeze new submissions, stop runs, and resolve dirty drafts using the
  existing save guard. If the user cancels there, stay in Crow with the
  stopped runs marked interrupted. Keep any history the provider can resume.
- Before removing a card, resolve its dirty draft and stop its active run.
  Never transfer its joins, results or history to a replacement card at the
  same path. Archive retains the card identity and remains available while a
  run is active.
- Keep the existing command registry and routing as the source of truth.
  Distinguish `Shift+A` and `a` without changing unmodified destination initials.

## Test plan

- Write failing behavior tests first for eligible card routing, prompt joining
  without dispatch, isolation between cards and an exact handoff with and
  without a joined prompt.
- Use disposable Markdown files and an isolated `CROW_WORKSPACE_PATH`.
  Include same-named notes in different folders and an opened Obsidian task
  board. Use a controlled session adapter to verify target identity, dispatch
  count and errors before exercising the real providers.
- Exercise the keyboard path, cancellation, card feedback and accessibility in
  native Crow at normal and smaller window sizes. Check file bytes and
  verify the agreed handoff with each supported provider.
- Add regression cases for the final shortcut map, join persistence, repeat
  launch semantics and file eligibility once decided.
- Cover direct apply and Undo, review and reject, disjoint and overlapping
  manual edits during a response, and a disk revision change before save.
  Verify the selected note and explicitly added files against the agreed
  context and write permissions.
- Verify prompt prefill is editable in the real provider terminal and waits
  for Send. Start a second conversation, relaunch, and verify both remain
  reopenable. Return to the board during a run and verify its activity stays
  on the originating card when another card is selected.
- Exercise simultaneous runs on separate cards and rejection of a second run
  on one card. Verify background results in both edit modes, pending work
  indicators, unchanged disk contents, and both quit choices.

## Evidence and remaining work

Reviewed against `c2119c4` on `origin/main`, which includes the implemented
Leader Key menu. Reuse its captured target and revision checks, context-filtered
rows, popup and dismissal behavior. The current root includes Move, Apps and
Open as Kanban board. The Join branch and agent action are new.

The existing T3 transport opens a repository-targeted, unsent text draft.
It has no attachment field and caps the prompt at 8,000 UTF-16 units. The joined
T3 handoff must account for that limit. In-Crow sessions have their own file
context and should be designed independently of the T3 project model.

## Implementation and evidence

Implementation is on current `origin/main`; the related core model is
[`Sources/CrowCore/AgentSessions.swift`](../../Sources/CrowCore/AgentSessions.swift), the PTY owner is
[`Sources/CrowApp/AgentTerminal.swift`](../../Sources/CrowApp/AgentTerminal.swift), and the split
editor/terminal panel is
[`Sources/CrowApp/AgentSessionPanel.swift`](../../Sources/CrowApp/AgentSessionPanel.swift). The
Leader registry now has root `A` (displayed `⇧A`) and `j`, alongside the existing lowercase `a`
Apps group. `AgentSessions.swift` also owns join composition, prompt snapshots, prefill planning,
session history, eligibility, T3 composition and the line-hunk merge used by Direct apply and Review.

### Portable terminal provider selection and history switching

The terminal runtime stores `agentDefaultProvider` in the workspace and exposes it through
`crow settings set --agent-provider`, the contextual action menu and the palette. Changing the
default never launches a provider. A new session uses the default only when its adapter is
available; otherwise the provider chooser shows that adapter's specific reason and waits for an
explicit choice. There is no automatic fallback.

From the agent draft focus (or an ended session), `p` opens the provider chooser and `h` opens
provider-scoped session history. A switch is refused while a turn is running; otherwise it stops
that target's process, keeps the unsaved draft, Undo, review and joins, and appends a new session
record. The earlier record keeps its provider and conversation identity, and selecting it later
resumes exactly that conversation. Opening, switching and resuming stop any other runtime for the
same card or task after attempting Codex conversation-ID discovery. The existing isolation plan is
still applied to every launch. Red/green Go tests, a real-PTY fixture and a disposable-binary PTY
run with stub providers are recorded in the
[provider selection handoff](../handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md).

### Provider contract verification

Disposable fixtures were created under a temporary directory with an isolated workspace. Codex CLI
0.172.0 and OpenCode 2.4.2 were installed; `claude` was not installed.

- **Codex** — an embedded PTY ran the real TUI. A bracketed-paste prompt appeared in the editable
  composer and was not submitted until Return. The staging `draft.md` changed through the agent's
  edit tool, and Crow's draft merged the conclusion change while the source note stayed byte-for-byte
  unchanged until explicit `⌘S`. A Codex rollout id was found from `~/.codex/sessions`; `codex resume
  <id>` reopened the same conversation. Codex's nested Seatbelt sandbox cannot be applied inside
  Crow's outer profile (`sandbox_apply: Operation not permitted`), so the adapter disables only
  Codex's inner sandbox (`--dangerously-bypass-approvals-and-sandbox`) and relies on Crow's outer
  profile. The outer profile denies reads of the original note and writes to the original and
  reference files.
- **OpenCode** — an embedded PTY ran with `--standalone` so its private server stays inside Crow's
  sandbox. A joined prompt appeared editable and unsent; after Return the agent changed the staging
  conclusion, Crow applied it directly to the unsaved draft, and the source note stayed unchanged
  until Save. Without `--standalone`, a probe showed the background OpenCode service escaping the
  outer sandbox and reading the original note, so that mode is not used. The session id is generated
  by Crow and passed with `--session`, giving exact resume identity.
- **Claude** — unavailable: `claude` is not installed in this environment. The catalog reports
  “Claude Code CLI is not installed.” and the provider menu disables it. No fallback claims the
  contract.

### Automated evidence

`swift test` passed 156 tests with 0 failures. New tests cover join ordering, repeated joins,
snapshot persistence, file links, prompt-catalog ordering and paging, prefill ordering and
empty/non-empty resume, batch consumption, T3 composition/limit/restore, eligibility, board-file
leader rows, focused linked/plain card resolution, task-scoped drafts/sessions/joins, provider
availability and resume arguments, per-card history, one-run-per-card concurrency, Direct/Review
state, Direct apply, Undo state, disjoint manual edits and conflict preservation. `scripts/build-app.sh` produced `build/Crow.app`.

The final split panel is `AgentSessionPanel.swift`; `CrowApp` routes `⌘S` to the presented agent draft,
and the quit guard sees the manager through `store.agentManager`. Focused Kanban cards use the same
session UI: a linked card targets its note, while a plain card keeps a task-scoped draft and save
path. The full suite and release build were rerun after that extraction. The native checks below were recorded on the same provider/runtime
code before the panel file was extracted; the panel itself is the same layout and controls.

The new core tests are in
[`Tests/CrowCoreTests/AgentSessionTests.swift`](../../Tests/CrowCoreTests/AgentSessionTests.swift);
the board-file leader-row regression is in
[`Tests/CrowCoreTests/LeaderCardActionTests.swift`](../../Tests/CrowCoreTests/LeaderCardActionTests.swift).

### Native evidence

All native checks used disposable Markdown files and an isolated `CROW_WORKSPACE_PATH`, with
`CROW_AGENT_STAGING_PATH` under the same temporary fixture. The owner's real workspace and notes were
not opened.

- `Space j p s` showed the Prompts menu and joined **Write a spec** without opening a session;
  the card showed `Joined: Write a spec`, and the join persisted in workspace JSON.
- `Space Shift+A` opened the in-Crow panel from an eligible Markdown card. The Leader root displayed
  `⇧A Open agent session` distinctly from `a Apps`; a second use resumed the conversation rather
  than creating one.
- The Codex terminal showed the joined spec prompt in the editable composer with the status
  `Prompt ready — edit, then Send`. It did not submit until Return. Sending consumed the joined
  batch; `Joined` changed to `None`.
- A Codex run changed the staging conclusion to **A verified new conclusion**. Direct apply showed
  `Applied to Crow draft`, `Undo AI edit`, and `• Unsaved`; the source file hash and contents were
  unchanged at that point. `⌘S` then wrote the conclusion, changing only that fixture.
- A new session using OpenCode (`--standalone`) showed the next joined edit prompt in its editable
  composer and did not submit until Return. After sending, it changed the staging conclusion to
  **OpenCode verified conclusion**; Crow showed `Applied to Crow draft` and `• Unsaved` while the
  source note remained unchanged. The OpenCode conversation id was persisted
  (`ses_...`) for resume.
- The native panel was also inspected at an 800×600 window with the terminal, draft, Save, Undo and
  Review controls still visible. The narrow layout keeps the terminal and draft side by side with
  the terminal area scrollable.
- On an opened Obsidian Kanban board, the Leader root showed **Join** with **Prompts** and
  **Join file…**, and **Open agent session for card**. With a plain card focused, choosing the agent
  action opened the embedded Codex terminal with only that card's Markdown as the draft, not the
  whole board. No source write happened before explicit Save. This used a temporary copy of the
  workspace state and the same read-only source note; the original board was not written.
- The Codex TUI continues to print plugin-hook warnings from the user's Codex configuration; they are
  provider diagnostics, not Crow errors. They do not block edits or submission.

### Durable unsaved draft recovery (terminal)

The terminal contract now persists unsaved agent work across app relaunch while keeping the live
process process-local. Red behavior tests first observed the missing `DraftRecord`/sidecar contract.
Green coverage includes a Direct-apply draft, Undo, a pending Review, kept merge conflicts, revision
protection against an external disk change, explicit discard, invalid workspace paths and a real
macOS ARM64 PTY fixture that edits `draft.md`, relaunches with zero provider starts, recovers the
draft, and only then saves. The details are in the
[draft recovery handoff](../handoffs/2026-12-14-terminal-agent-draft-recovery-evidence.md) and
[ADR 017](../adr/017-durable-agent-draft-recovery.md). Relaunch never resumes a provider or
writes the original Markdown; [`r` remains the explicit retry](2026-12-14-terminal-crow.md).

### Remaining gaps

- **T3 native draft creation/restore** was not reopened in this pass because the running T3 Code
  host is also the development harness. The composition, 8,000-unit limit, link delivery guard,
  batch consumption and restore-ordering rules have automated coverage; the existing non-submitting
  `t3code://new` adapter is unchanged.
- Native Review-mode Apply/Reject and a native undo click were not repeated after the final build;
  the merge/review/undo paths have automated coverage.
- Concurrent native runs on two cards, archival during a run, and the live quit alert were not
  repeated after the final build; the run registry, per-card history, archive retention and quit
  guard are implemented and covered at the model/store level.
- Claude remains unavailable until its CLI is installed and the adapter passes the same fixture
  checks.
- Provider selection is now explicit in the terminal: the durable default is a workspace setting
  and an unavailable default shows its reason in a chooser that starts nothing. Switching appends a
  new provider-scoped history record and earlier records resume their own recorded provider and
  conversation identity. The provider chooser is terminal-only and has not had an accessibility
  pass; switching is refused while a turn is marked running. See the
  [provider selection handoff](../handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md).
- The embedded terminal uses a generated outer Seatbelt profile. On current macOS, nested Seatbelt
  application from Codex fails, so Codex's inner sandbox is disabled; the outer profile is the
  enforced boundary and was verified to deny the original note. OpenCode must keep using
  `--standalone`; removing it silently escapes isolation.

## December 8 follow-up contracts

- [Agent panel sizing and Escape](2026-12-08-agent-panel-layout.md)
- [Joined items on board cards](2026-12-08-board-joined-items.md)
- [Reopen an exited agent session](2026-12-08-agent-session-reopen.md)
- [Insert joined prompts and expand the card title](2026-12-08-joined-prompt-insertion.md)
