# Feature: Leader Key agent sessions

Status: ready for implementation. Provider compatibility requires verification.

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

- **Confirmed** — In-Crow agent editing targets ordinary Markdown file cards
  in the aggregate workspace. Exclude Obsidian Kanban board documents even
  when shown as whole-file workspace cards, as well as tasks on opened boards.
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
| A whole-file workspace card represents an Obsidian Kanban board | The user opens Leader Key | The in-Crow agent command is omitted. Existing eligible commands continue to work. |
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
and [Prism handoff](../../exports/crow-macos-design/README.md). This sketch is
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
context and should be designed independently of the T3 project model. Session
integrations and native behavior remain unverified for this feature.
