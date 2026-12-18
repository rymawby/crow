# Crow terminal parity audit

Baseline reviewed 2026-12-14 against the working Go tree, SPEC.md including its amendments, and all feature contracts. “Missing” in this audit means the workflow was absent from the terminal baseline. Swift implementation evidence does not count as terminal parity; the native Swift/AppKit app, native tests and the remaining Swift/AppKit URL, Linkage menu-bar and bookmark helpers were retired on 2026-12-18 (see the [retirement spec](specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](adr/033-retire-native-macos-app.md)). Remaining Swift references below describe historical evidence only; there is no maintained Swift or AppKit helper code in the repository. Each entry should be updated with an observed Go or integration result as work lands.

Baseline checks passed `go test -race ./... -count=1` and `go vet ./...` on macOS. Repeated PTY checks on the existing macOS ARM64 and Linux ARM64 builds passed leader navigation, a guarded workspace move, editor save and 32×14 layout. Disposable cutover fixtures now cover the native workspace shape, binary and XML Linkage preferences, linked and missing targets, a staged attachment, a malformed staged manifest, and an Obsidian board with duplicate headings. Cutover-specific runtime checks remain pending.

| Contract | Observed terminal baseline | Work still required for cutover |
| --- | --- | --- |
| [Product spec](../SPEC.md) §§1–13 | Separate terminal workspace, selected Markdown files, basic text/status views, metadata projection, keyboard navigation, visible missing and lock states, restart, isolated external editor and retained drafts. Structured saved multi-field filters, a filter builder and remembered `lastView` are wired; domain and terminal tests in `tui/internal/{markdown,safeio,workspace,ui}`. §9 external observation now polls authorized notes and opened boards, baselines at launch, debounces bursts and refreshes clean projections without `r`. | Per-file filesystem events instead of polling, cancellable loading, full dirty-draft interaction and recovery equivalents, verified accessibility and large-file paths. Benchmark 500 local notes again after cutover. |
| [Product spec](../SPEC.md) §§14–15 and later amendments | Explicit marked boards, duplicate headings, nested tasks, guarded writes, movement in both board models, authorized multiple-vault discovery, origin-first lookup and narrow terminal focus. Ambiguity now opens a stable authorized chooser with relative vault labels; heading and `^block` fragments scroll focused notes or focus linked-board columns/cards; Back restores workspace/board selection, open detail and scroll. Go and macOS PTY evidence is in the [link navigation handoff](handoffs/2026-12-14-terminal-link-navigation-evidence.md). | Actual Obsidian plugin round-trip, duplicate-heading fragment ambiguity, filtered-hidden fragment focus, and choice persistence back into the source link remain. |
| [Leader key](specs/2026-12-01-leader-key.md) | Bottom-right menu, key sequences, moves, duplicate-column shortlists, both board modes, edit and basic file commands. `Space k` now resolves the card's own board or linked boards (numbered shortlist, current board excluded, revision/target revalidation), `Space a` lists eligible T3 Code, Obsidian and default-editor rows with availability checks, and `Space o` switches, closes and retraces persisted open boards. Go behavior tests and a disposable macOS ARM64 real PTY pass; see the [leader navigation handoff](handoffs/2026-12-14-terminal-leader-navigation-evidence.md). | Live `obsidian://` delivery into a registered vault, Linux desktop/third-party macOS handler verification, a pointer close control and a native-width accessibility pass. |
| [Command palette](specs/2026-12-02-command-palette.md) | `Ctrl+P` searches built-in views, saved filters, standalone board views, manually opened boards, persistent recents, columns, notes and drafts, with disabled reasons, first-enabled selection and a Back stack. Create New Board with Replace confirmation, Add Column, Jump to Column, Focus Filter and Clear Filter Text/Saved View are wired. Authorized board discovery now runs in cancellable background batches with visible indexing progress, stale-generation rejection, stable highlight preservation and pre-activation revalidation; the empty-query list shows the five most recent boards while the full persisted recent history stays searchable. Existing aggregate filters and standalone board views now open seeded, in-place criteria editors from the palette; the stable ID and collection position are kept, cancellation and validation leave the definition untouched, active views keep their view identity, and visible selection is preserved by card/task identity while a hidden standalone task clears the selection. Go, race and macOS PTY evidence for criteria editing is in the [criteria editing handoff](handoffs/2026-12-14-terminal-criteria-editing-evidence.md); the [palette discovery handoff](handoffs/2026-12-14-terminal-palette-discovery-evidence.md) records the earlier discovery slice, including Linux PTY evidence. | Pointer input and only-per-window state after focus changes remain; the retired native rename/removal surface is no longer a parity target. |
| [Leader edit and reveal](specs/2026-12-02-leader-key-edit-selected-card.md) | `Space e` opens the correct isolated note or task draft. `Space r` reveals the exact source (`open -R` on macOS, containing folder on Linux); `Space f r` keeps reload discoverable. Revision and lock guards preserve external versions. The `Space a` Apps branch now offers Obsidian and the default editor with stale-source checks; see the [leader navigation handoff](handoffs/2026-12-14-terminal-leader-navigation-evidence.md). | Linux reveal, live Obsidian launch, agent/handoff rows and a native/PTY accessibility pass remain. |
| [New Kanban card](specs/2026-12-03-add-kanban-card.md) | Text and linked Markdown cards in workspace and boards, independent backing notes, duplicate headings, exact column identity, collision suffixes, guarded writes, zero-column Add Column continuation, hidden-by-filter feedback, partial-save retry and explicit authorized missing wiki-target creation. The all-hidden full-board chooser is reachable from `Space n t`/`Space n m` and the palette, rebuilds after a board revision change, and cancels without writes. | Cross-machine sync remains deferred. |
| [Capture URL](specs/2026-12-04-add-card-url-scheme.md) | Closed-UI `crow capture-url`/`handle-url` contract, compatible capture URLs, incomplete recovery, request and staged-token replay, and post-commit automation pass Go tests. The Linux desktop installer/entry remains and is tested with quoted CLI paths and both schemes; historical installed-path evidence also recorded a now-removed temp macOS LaunchServices app. | Live Alfred import, Linux desktop-session dispatcher and verification against any third-party macOS handler; Crow no longer ships a macOS LaunchServices handler (ADR 033). |
| [Inbox](specs/2026-12-04-inbox.md) | Durable active and filed views, attachments, retryable filing to either board model, and post-commit automation. External capture appears in an open TUI. Installed URL capture was verified; filing through the installed path still uses the CLI and PTY fixtures. | Installed capture-to-filing verification and a real macOS/Linux desktop filing pass. |
| [Alfred capture](specs/2026-12-11-alfred-capture.md) | Workflow archive builds. The JXA entry point delivered staged capture through the configured terminal CLI (`CROW_CAPTURE_CLI`) with Crow closed; historical temp-app forwarding is superseded by the CLI path. | Live Alfred import and Universal/File trigger verification. |
| [Linkage](specs/2026-12-04-linkage-integration.md) | Portable import, UUID/loop preservation, all four `linkage://` hosts, fuzzy terminal history, chooser, copy/loop/Inbox actions, explicit relinking and the external bookmark-resolver hook pass Go tests and a PTY run. The macOS AppKit menu-bar/hotkey agent, URL handler and bundled bookmark resolver were removed by ADR 033; historical temp-bundle forwarding evidence remains history. Live third-party handler registration and real Finder/browser/Outlook/Obsidian permission paths remain unverified. | Third-party URL scheme registration/default choice, real permission paths, external bookmark resolver recovery/relink, explicit capture adapter on both platforms. Validate Finder, browser, Outlook and Obsidian cases separately. |
| [Column automations](specs/2026-12-04-column-automations.md) | Rules, acknowledgment, skipped/paused dispatch, durable claims, committed capture/filing/move hooks, run tracking, movement guards, completion and Space rerun are wired. External note and board saves are now observed with a launch baseline, debounce, duplicate suppression and destination deferral. Stale board-column selectors are classified from the current board, pause their rule as **Skipped**, and are reviewed and explicitly rebound from the leader, action menu and palette with exact rules/board revision checks; no rebind enables, dispatches or runs anything. A stored duplicate-heading occurrence fingerprint now makes a same-title shift onto another identically named column stale instead of current, and an older duplicate-heading binding without the fingerprint pauses until it is explicitly reviewed. `Space u r`, the action menu and the palette list rules with exact script revisions; `e` edits `rules.yaml` through an isolated, revision-checked external draft and `Enter`/`s` opens the selected script in an in-app split plaintext editor beside an interactive shell that starts only from `ctrl+t`, with no script arguments and the automation folder as cwd. `t` enables/disables, `J`/`K` reorder and `c` assigns the selected rule to Inbox, a workspace column or a known marked-board column, each through an explicit confirmation and exact rules/board revision checks. A missing script inside the automation folder can be created from the same guarded split editor with exclusive create. Saves never acknowledge or dispatch, and a dirty buffer requires explicit discard confirmation. The `frontmatter` action updates one configured scalar property on the first Markdown/wiki note link of a committed board card through authorized vault resolution, preserves unrelated front matter/comments/body/line endings, checks locks and durable drafts/revisions, fails visibly on ambiguous/missing/non-Markdown/malformed targets, and completes immediately without blocking later rules; committed local moves carry a shifted destination selector only when heading identity agrees. | Filesystem events, durable split buffers/shell scrollback, live session-host unsaved-buffer checks for host actions, and a user confirmation chooser for ambiguous board renames or duplicate task titles. A same-title duplicate swap that preserves both occurrence and total count cannot be detected without a content fingerprint. The column chooser only offers boards the terminal workspace already knows and does not scan a vault. |
| [Leader agent sessions](specs/2026-12-02-leader-key-agent-sessions.md) | `Space Shift+A` opens a per-card or task PTY session with an isolated staging draft, Direct/Review and Undo, joined prompt/file snapshots, activity labels and a quit guard. Automated with fake and real-PTY fixture processes. Unsaved drafts, Undo, pending Review and kept conflicts persist in a Crow-owned sidecar and recover after relaunch through the card indicator, palette and action menu without starting a provider. A persisted `agentDefaultProvider` setting now drives new sessions; an unavailable default shows its specific reason in an explicit provider chooser and never falls back. `p` switches provider by appending a new history record while keeping the draft, Undo, review and joins; `h` lists provider-scoped history and resumes the recorded provider/conversation. One live process per target is enforced on open, switch and resume. Go behavior tests, a real-PTY fixture and a disposable-binary PTY pass. | Live Codex/OpenCode/Claude verification, unprivileged Linux sandbox runtime verification, live provider-idle detection for switching after submission, and T3 handoff composition. |
| [Agent panel layout](specs/2026-12-08-agent-panel-layout.md) | A side-by-side terminal/draft panel above 92 columns and stacked layout below it; `Tab` switches focus, Escape is input-aware, `ctrl+\` detaches, and the frame recomputes on resize. | Interactive macOS/Linux resize, Reduce Motion, VoiceOver/announcements, mouse focus release and provider alt-screen presentation. |
| [Agent session reopen](specs/2026-12-08-agent-session-reopen.md) | Detach keeps a live PTY and reattaches it; an exited process is replaced once with `resume <id>`; failed starts show reason plus retry/new session; Codex identity is discovered from synthetic rollout records before a target's process is replaced. Earlier records are now selectable per target and resume their own recorded provider and conversation identity; an unavailable historical provider keeps the row and reports its reason. An unsaved draft persists across app relaunch in a Crow-owned sidecar; relaunch starts no provider and recovery is explicit. | Real provider resume, live conversation discovery and a Linux PTY run of relaunch recovery. |
| [Board joined items](specs/2026-12-08-board-joined-items.md) | Workspace and board cards show ordered prompt/file labels with `+N` overflow and a full status summary; linked tasks share the note identity, plain tasks stay task-scoped, and joins survive reload. | T3 restore surfacing after next accepted handoff and native-width accessibility inspection. |
| [Joined prompt insertion](specs/2026-12-08-joined-prompt-insertion.md) | Bracketed-paste prefill and `ctrl+o` insertion never submit; `{title}` expansion and delivered-ID suppression are covered; Return in terminal focus observes submission before consuming the batch. T3 composition now sends the ordered joins before the explicitly selected Text, Link or Full rendered text payload, with consumption tied to an accepted start or draft delivery. | Real provider composer verification (empty and populated) and live T3 payload-limit recheck. |
| [Manual T3 handoff](specs/2026-12-14-manual-t3-handoff.md) | Explicit Start and track and Prepare draft actions, project catalog, durable tracking, status polling, board revision detachment and movement guards. A mode → payload → project flow now offers portable Text, Link and Full rendered text, an explicit authorized-link chooser, joined-prompt prefixing and accepted-delivery consumption; File stays absent. Go behavior tests and a stub-CLI real PTY pass. | Live T3 project and CLI verification, live `t3code://new` draft delivery and a Linux PTY run. |
| [Terminal baseline](specs/2026-12-14-terminal-crow.md) | Scoped daily workflow passed on macOS ARM64 and Linux ARM64/AMD64, including editor save/conflict and 32×14 resize. | Re-run after updates. Earlier exclusions for portable workflows are superseded by the cutover decision. |
| [Terminal Inbox default and board layout](specs/2026-12-15-terminal-inbox-default-and-board-layout.md) | Inbox is the public home unless an explicit/resumable standalone board applies; last-board Escape/close and root Escape stay on Inbox or originating screen, public view/filter/menu routes into the fixed aggregate board are removed, legacy workspace records/headless filing remain compatible, notes stay discoverable in palette/detail, and standalone board columns use actual terminal width up to the board column count with focused-column resize and wide-character lane boundaries. Go tests, race/vet and real wide/narrow macOS PTY fixtures pass. | The retired native SwiftUI app is no longer a target (see [ADR 033](adr/033-retire-native-macos-app.md)); Linux PTY recheck for this slice and live provider/accessibility verification remain open. |
| [Terminal leader popup](specs/2026-12-14-terminal-leader-popup.md) | Lip Gloss popup and direct movement/edit paths passed at wide/narrow widths on all three builds. Linked-board shortlists, Open boards switch/close/history and Apps eligibility were added and exercised by Go tests and a disposable real PTY. | Recheck navigation and availability after further capture, Linkage, automation and provider actions, plus a native-width accessibility pass. |
| [TUI-only cutover](specs/2026-12-14-tui-only-cutover.md) | Implemented. Portable Go TUI/CLI, Linux desktop installer/entry and Alfred CLI capture remain, with repeat-safe capture/Linkage retries, incomplete recovery and documented startup/migration order. The native app/tests/design export and all remaining Swift/AppKit URL, menu-bar, hotkey and bookmark helpers and installers are removed (ADR 033). | Linux desktop-session dispatch, live Alfred, third-party macOS URL handlers, real external bookmark resolution, a full Linux desktop session and the remaining board/provider journeys. |
| [Native app retirement](specs/2026-12-18-retire-native-macos-app.md) | Removed native Swift/AppKit sources, Xcode/SPM project, native tests, native build script, app-only design export and the remaining macOS Swift/AppKit URL, Linkage menu-bar, hotkey and bookmark helper adapters, installers and packaging tests; active docs updated; Go migration/interoperability, Linux installer and Alfred CLI workflow coverage retained. See the retirement spec evidence for commands and limits. | Historical Swift verification and macOS app-bundle evidence remain historical; there is no maintained macOS handler/menu-bar/hotkey/login-item/bookmark installer; live platform checks keep their existing limits. |

## Release verification

- Run Go formatting, vet, full tests and race tests on macOS and Linux. Exercise binaries through PTYs at normal and narrow sizes. Run Linux desktop-installer and Alfred workflow build checks in an isolated environment or report exactly what could not be verified; macOS URL/menu-bar/bookmark helpers were removed, so do not require their installers or packaging tests.
- Keep migration fixture copies for native state, existing Markdown, Linkage preferences and staged attachments. Hash originals before and after every migration or capture scenario.
- Cover two simultaneous headless requests and a live UI, cold and warm capture, incomplete capture during editing, replay after filing/removal, multiple files and partial failure, duplicate headings, external revisions and locks. Verify Linkage old UUIDs resolve after reload.
- Exercise every configured script and external provider with fixture executables before live verification. For T3 and interactive agents, verify command construction, actual submission boundaries, durable state, replacement process behavior and user-visible result. Domain-only APIs do not establish an end-to-end user path.

## Packaging and installation checkpoint

The [packaging acceptance handoff](handoffs/2026-12-15-terminal-packaging-acceptance-evidence.md) records historical installed-path checks from before the Go-only cleanup. Remaining fast tests cover the documented `build/crow-terminal` fallback, quoted Linux `Exec` paths and both MIME defaults. The opt-in macOS app-bundle tests, Linkage login-item removal test and macOS helper installers were removed with the helpers per ADR 033; their old evidence remains historical. A disposable Linux container verified the installed desktop entry, GIO delivery, offline capture, both schemes, a CLI path with spaces and pending recovery. No default handler was registered, Alfred was not imported, and the removed Linkage agent was built and configured but not launched. One early historical macOS `linkage://store` probe used the real clipboard because the default action is `copyLinkage`; the repeat-safe historical checks used fake clipboard tools.

## Board domain and UI progress

DeepSeek added portable saved-filter criteria, card creation rules, authorized missing wiki-target creation, and Obsidian parsing fixes. The [board domain handoff](handoffs/2026-12-14-terminal-board-parity-evidence.md) records its red/green evidence and terminal wiring map. Independent macOS and Linux package tests passed. Independent review also reproduced a hang when an existing wiki target was a named pipe. The regression test failed before replacing the blocking open with a root-bound metadata check. The affected package tests passed after the fix.

The follow-up UI track wired that domain into the real TUI: persisted multi-field filters and standalone board views, the palette command catalog and Back/recents, exact-column and linked-note creation with collision and partial-save retry, zero-column Add Column continuation, Create New Board/Add Column/Jump to Column, explicit missing link creation, board filtering through `FilterBoard`, `Space n m`, `Space r` reveal and `Space f r` reload. See the [board UI handoff](handoffs/2026-12-14-terminal-board-ui-evidence.md) for red/green tests, PTY results at 120×30 and 32×14 on macOS ARM64, and the remaining Linux and chooser gaps. The [palette discovery handoff](handoffs/2026-12-14-terminal-palette-discovery-evidence.md) closes the synchronous-discovery and five-row recents-cap gaps with Go, race and macOS PTY evidence.

The [criteria editing handoff](handoffs/2026-12-14-terminal-criteria-editing-evidence.md) closes the “Full criteria editing of an existing saved filter” gap. Palette edit rows reopen the existing aggregate builder or the standalone name/text editor with seeded values, update the same stable ID and collection position, reject invalid input in place, preserve the active view and visible selection, and clear a hidden standalone task selection. The Go behavior suite, race suite, vet, both cross-builds and a macOS ARM64 real-PTY fixture pass; the board file bytes are unchanged. Native Swift criteria editing, duplicate same-parent labels, Linux PTY and concurrent workspace-writer reconciliation remain open.

Independent PTY runs on macOS ARM64 and Linux ARM64 and AMD64 also passed the first-column-and-card flow, linked-note creation, saved standalone filtering and the narrow palette. The macOS and Linux ARM64 full race suites and vet passed at this checkpoint. Independent migration tests initially failed for lost saved-view state and acceptance of a terminal workspace as a native source. Migration now preserves native filter IDs and the selected filter, standalone views and recent order. It rejects terminal workspaces as a native source. The workspace, CLI and UI race suite passed after those changes. Native file-manager reveal and the actual Obsidian plugin round-trip remain unverified.

### All-hidden column chooser checkpoint

The [all-hidden chooser handoff](handoffs/2026-12-14-terminal-all-hidden-chooser-evidence.md)
closes the “chooser is implemented but not reachable” gap. A column is now
explicitly active only after user navigation or selection; a freshly opened or
standalone-view-filtered board with every card hidden offers the full board,
distinguishing duplicate headings. Keyboard (`Space n t`), palette (`New
Markdown card`) and cancellation paths create and write nothing until a
destination and draft are committed. A board reloaded while the composer is open
no longer retargets a stale line-index destination, and retry after a guarded
reload re-resolves the captured heading and occurrence. Behavior tests, the race
suite, vet and a disposable macOS ARM64 PTY run at 120×30 and 32×14 pass.

## Inbox-default and board-layout checkpoint

Independent behavior tests and disposable macOS ARM64 real-PTY fixtures at 240×30 and 32×14 observed the corrected terminal surfaces: Inbox startup with preserved legacy workspace records, palette discovery/opening of a 10-column marked board, all 10 columns at wide width and one readable focused column at narrow width, focused-column preservation across a real PTY resize, wide-character lane boundaries, and Escape/close returning to Inbox without exposing the fixed aggregate board. This slice changes the Go terminal runtime and docs only; Linux PTY recheck for this slice, native SwiftUI, VoiceOver/reduced-motion and live provider/Os integrations were not exercised. See [the feature spec](specs/2026-12-15-terminal-inbox-default-and-board-layout.md) and [ADR 022](adr/022-terminal-inbox-default-and-aggregate-board-retirement.md).

## Observation and background refresh checkpoint

The [observation handoff](handoffs/2026-12-14-terminal-observation-evidence.md) adds a polling-based external observer. `ui.New` establishes a synchronous baseline, then a command scans authorized workspace notes and opened/member boards off the UI goroutine. A 300 ms quiet window debounces bursts; only settled diffs become Added/Removed/Edited events, and those reuse the committed-event claim ledger. Duplicate task titles, unsafe shifted column IDs and same-column replacement pairs are suppressed with a visible reason. Notes emit only Edited because membership changes belong to the committed capture/filing path.

The UI suppresses changes whose revision already matches the displayed card or open board, so its own guarded saves, moves and the agent track's refreshed saves are not re-observed. A board Added matching a filed Inbox destination item ID and board revision is not dispatched again after a CLI filing. A regression test verifies that the same line number in a later revision does not suppress a new task. Destination automation from an external move is deferred while an active source run blocks movement, leaving the existing Space rerun path for after completion. A workspace change is reloaded without changing screen, view, Inbox tab or clean selection; it is deferred while an editor draft, agent panel or modal owns the interaction. An external capture shows a quiet arrival message and its Inbox row without `r`. T3 status polling now runs every five seconds in a command, only when a tracked thread exists.

The domain and host tests started red as assertions and then passed. The real PTY test exposed and fixed a capture that arrived before the periodic baseline and a board change dropped by the own-refresh ordering. `go test ./...`, `go test -race ./...` and `go vet ./...` pass; The real PTY path passed at 120×30 on macOS ARM64 and in Linux ARM64 and AMD64 containers. A 500-note warm scan measured 21.5 ms. Polling latency, ambiguity choosers, cross-process filing after a line shift, and deferred capture during an agent panel remain open and are listed in the handoff. Shifted-column rebinding is now covered by the binding checkpoint below.

## Column binding review checkpoint

The [binding rebind handoff](handoffs/2026-12-14-terminal-binding-rebind-evidence.md)
closes the “shifted-column rebinding” gap from the observation checkpoint. Board
rules whose numeric selector no longer resolves to the heading they record are
classified as shifted, ambiguous, unresolved or unreadable and pause their rule,
so a column that moved onto the old line is recorded as **Skipped** instead of
running the wrong rule. `Space u b`, the full action menu and the palette open a
keyboard-only review; Return opens an ordered column chooser with duplicate
occurrence labels, a unique heading match is the only preselected row, and an
ambiguous or missing heading requires an explicit choice. A second confirmation
names the old and new selector, board and rules revisions, and the enablement
consequence. The host requires the exact reviewed rules and board revisions,
refuses while an external rule or script edit needs acknowledgment, rewrites only
that rule's selector and heading name through a verified YAML round trip, and
carries an already-enabled acknowledgment forward only for the exact resulting
revision. It claims no event, starts nothing and appends no run. Go behavior
tests, the race suite, vet, three cross-builds and a disposable macOS ARM64 real
PTY pass. Same-title duplicate shifts, a stored occurrence fingerprint, a rule
configuration editor beyond rebinding and Linux PTY evidence remain open.

## Duplicate-heading binding checkpoint

The [duplicate-heading binding handoff](handoffs/2026-12-15-terminal-duplicate-heading-bindings-evidence.md)
closes the “same-title duplicate shifts can still hide” gap from the binding
checkpoint. Board-column rules now record the bounded occurrence fingerprint
beside the selector, and a shift onto a different identically named column
becomes **shifted** or **ambiguous**, pauses dispatch and requires an explicit
review. An older rule that binds one of several identically named headings
without a fingerprint pauses rather than accepting which column reached the old
line. Assignment and rebinding write the fingerprint through the existing
revision-checked YAML edit and carry an already-enabled acknowledgment forward
only for the exact resulting revision; no review, assignment or rebind enables,
claims, dispatches or runs anything. Go behavior tests, the race suite, vet,
three cross-builds and the existing macOS ARM64 real-PTY binding run pass.
Swapping two identical headings while preserving the count and occurrence, plus
Linux PTY evidence, remain open and are documented in the handoff.

## Link navigation checkpoint

The [link navigation handoff](handoffs/2026-12-14-terminal-link-navigation-evidence.md)
records the red behavior tests, green Go and race suites, cross-builds and a
macOS ARM64 real-PTY run at 120×30 and 32×14. Ambiguous links now open an
explicit chooser over origin-precedence authorized candidates in stable path
order. Heading and `^block` fragments scroll the focused note or focus the
matching linked-board column/card. Back restores the prior view, workspace card
or board card selection, open detail and scroll. The same checkpoint removes the
workspace-selection reset on board open so Escape also returns to the same card.
Remaining gaps are duplicate-heading fragment ambiguity, filtered-hidden target
focus, persisting the chosen path into the source and Linux PTY evidence.

## Leader navigation checkpoint

The [leader navigation handoff](handoffs/2026-12-14-terminal-leader-navigation-evidence.md)
closes the linked-board, Apps and open-board rows for the leader slice.
`Space k` resolves the focused card's own board or authorized linked boards in
source order, excludes the current board for a task, omits the row when there is
no target, shows the nine-row numbered shortlist with More pages, and re-reads
the captured card/task revision plus the resolved targets before opening.
`Space a` keeps T3 Code for a selected card and adds Obsidian (owning vault plus
installed-handler eligibility and a percent-encoded `obsidian://` URL) and Open
in default editor (available, unlocked source). `Space o` switches persisted
open boards, closes the current or a chosen board without deleting its file and
retraces board/workspace history. Red Go behavior assertions were observed
before implementation; the full Go, race and vet suites, three cross-builds and
a disposable macOS ARM64 real PTY pass. Live Obsidian delivery, installed
platform handlers, a pointer close control and an accessibility pass remain.


## T3 payload selection checkpoint

The [T3 payload handoff](handoffs/2026-12-14-terminal-t3-payload-evidence.md)
closes explicit payload selection and composition for the portable T3 action.
`Space a t s`/`d` now opens Text, Link (when an authorized target resolves) and
Full rendered text before the project chooser; File stays absent because T3 has
no attachment ingress. Link opens an explicit ordered chooser over the original
source URL, the source file, the Obsidian location and resolved linked notes.
Rendered text strips front matter and simplifies Markdown while expanding only
authorized wiki embeds one level deep.

The selected text is preceded by pending joins in order, with `{title}` expanded
at composition time. Start submits once through the CLI and consumes the batch
in the same workspace mutation that records confirmed tracking; Prepare draft
consumes only after the opener accepts the unsent link. Cancelling or choosing a
payload, link or project submits nothing. A note-linked board task sends the
note and its joins while tracking the originating task and board revision. Go
behavior tests, the race suite, vet, three cross-builds and a disposable macOS
ARM64 real PTY with a stub `t3` executable pass. Live T3, `t3code://new`
delivery, Obsidian delivery, Linux PTY and attachment ingress remain open.

## Agent draft recovery checkpoint

The [draft recovery handoff](handoffs/2026-12-14-terminal-agent-draft-recovery-evidence.md)
records the red/green behavior tests, race suite, vet and disposable macOS ARM64
real-PTY runs. Both the in-process PTY fixture and a temporary driver against
the rebuilt binary confirmed the draft survives relaunch with no provider
spawn, then recovered through the palette and saved only on explicit Save. An unsaved Direct/Review draft, its Undo text, review proposal,
kept conflicts, edit mode and captured revision now persist in an
`agent-drafts/` sidecar referenced from the workspace agent state. Relaunch
shows the card's unsaved indicator, a palette recovery row and contextual
recover/discard actions; it starts no provider, resumes no conversation and
writes no original Markdown. Recovery opens a provider-free panel with Save,
Undo and apply/reject. A changed disk revision keeps both versions and blocks
Save; successful Save or explicit discard removes the sidecar. The process
registry, readiness, terminal input and a live PTY remain process-local.

## Agent provider selection checkpoint

The [provider selection handoff](handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md)
closes the "provider switching UX" gap and the silent-substitution defect. A
new `agentDefaultProvider` workspace setting is editable through
`crow settings set --agent-provider`, the action menu and the palette without
starting a provider. Opening a session uses the default only when it is
available; otherwise the specific adapter reason appears in an explicit chooser
and nothing starts until the user chooses.

`p` opens the provider chooser from the agent draft focus or an ended session.
Switching is refused while a turn is running, keeps the unsaved draft, Undo,
review and joins, and appends a new session record so the previous provider's
conversation identity is preserved. `h` lists provider-scoped history for the
target; selecting an entry resumes its recorded provider and conversation, and
an unavailable provider keeps its row with a reason instead of substituting
another adapter. Opening, switching and resuming stop every other runtime for the
same target after attempting Codex conversation-ID discovery, so unrelated
targets still run concurrently but one target has one live process.

Red Go behavior assertions were observed before implementation (silent Codex
instead of the persisted default, a provider started while the chooser should be
open, a missing session chooser and a missing Settings command). The focused
tests, full Go suite, race suite, vet and three cross-builds pass. A real-PTY UI
fixture switches provider, preserves the draft and history and leaves the source
note unchanged. A disposable macOS ARM64 binary driven through a PTY with stub
providers confirmed the persisted default, the unavailable-Claude reason with no
process start, explicit OpenCode selection, provider switching and both history
rows at 120×32 and 32×16, with exactly one Codex and one OpenCode start and an
unchanged note hash.

## Automation and agent domain progress

Go packages now implement rule matching and acknowledgment, run tracking and dispatch, explicit T3 launch/draft boundaries, and ordered joins and session lifecycle models. See the [automation and agents handoff](handoffs/2026-12-14-terminal-agents-evidence.md) for exact integration entry points. Independent review reproduced and fixed active runs being lost when completed history exceeded the ledger limit. Package tests also started a disposable T3-shaped executable and script to verify that the real process adapters passed the prompt and event bytes through stdin. They contacted no live projects or providers. At that checkpoint user-facing settings, post-commit events, saved records, tracking indicators, joined-item rows, interactive PTY hosting, line-level review/apply/Undo and provider conversation-ID discovery were still missing; the agent checkpoint below now covers the interactive PTY, joins, review/apply/Undo and Codex ID discovery pieces. Automation settings and post-commit tracking remain with their tracks.

### Interactive agent UI checkpoint

The [agent UI handoff](handoffs/2026-12-14-terminal-agent-ui-evidence.md)
records the portable PTY runtime, UI panel, target identity, staging drafts,
detach/reopen/resume, prompt and file joins, unsent prefill/insertion, observed
submit consumption, Direct/Review with Undo, guarded Save and quit handling.
The full Go race suite and vet passed on macOS and Linux ARM64. An independent
PTY run on macOS ARM64 and Linux ARM64 and AMD64 confirmed that typed input
remained unsent before Enter, a fixture provider wrote to the staging draft,
and detach, reopen and the quit guard worked.
The original fixture voluntarily used the staging path. The isolation follow-up
wraps provider launch in macOS Seatbelt or Linux Bubblewrap and refuses to
launch when the wrapper is unavailable. Independent review reproduced a write
through the macOS shared temporary directory. The profile now keeps provider
temporary writes inside staging. The macOS race suite, vet and a real PTY
fixture passed after that fix, including a provider attempt to write the original
note. The full race suite, vet, and the real Bubblewrap protected-write fixture
passed in a privileged Linux ARM64 container. Bubblewrap permits reads from the read-only Linux filesystem. Linux
desktop namespace support, live providers, interactive resize and accessibility
remain unverified.

### Automation, T3 and Linkage runtime checkpoint

The [automation host](handoffs/2026-12-14-terminal-automation-host-evidence.md) supplies committed capture and filing dispatch, exact-revision acknowledgment and manual T3 tracking. The terminal now exposes those paths in the leader and full action menus, shows attached run labels, and guards keyboard and menu moves. Review tests reproduced stale board runs blocking a different task and concurrent manual starts both reaching the launcher. Attached-run checks now require the current task and revision, and overlapping starts for the same card are rejected before launch. The automation confirmation rejects a rules or script revision that changed after the prompt opened.

The [split script editor](handoffs/2026-12-14-terminal-automation-split-evidence.md) adds the requested in-app plaintext script buffer beside an interactive shell. Opening it starts nothing; `ctrl+t` starts `$SHELL` with no arguments in the scripts folder, `ctrl+s` reuses the exact-revision save, and closing a dirty buffer requires confirmation. Behavior tests and a macOS ARM64 real-PTY fixture cover save conflicts, explicit acknowledgment, typed shell input and the 32×14 layout. The shell and unsaved buffer are process-local and are not persisted across quit. The [rule controls](handoffs/2026-12-14-terminal-rule-controls-evidence.md) now add keyboard assignment, enable/disable and reordering plus missing-script creation through the same guarded split editor, with exact rules/board revision checks and no acknowledgment or dispatch.

The [Linkage integration](handoffs/2026-12-14-terminal-linkage-platform-evidence.md) added portable URL verbs, a history chooser, capture and clipboard adapters, and an optional SwiftUI-free macOS agent. Independent PTY checks on macOS ARM64, Linux ARM64 and Linux AMD64 acknowledged an Inbox rule, delivered the same Linkage store URL twice, observed one fixture script execution, explicitly started a fake T3 run, verified the movement guard, refreshed its completion and then moved the card. No live provider, clipboard, real desktop or LaunchServices registration was used. Subsequent checkpoints cover external-change events, background polling, and T3 payload selection. Live provider and Obsidian integration remain unverified.

Cross-column move hooks now emit the source Removed event followed by the destination Added event after a guarded save. A terminal behavior test decodes the two JSON events in order and checks for any extra dispatch. It passed in the full macOS and Linux ARM64 race suites. The runnable binaries in `build/` now include the provider write boundary and live workspace refresh.

## Early ingress verification

Independent CLI runs on macOS and Linux ARM64 confirmed explicit migration of a copied workspace, repeat-safe binary and XML Linkage history imports, concurrent capture deduplication, staged attachment replay, malformed manifest rejection and preservation of the source fixtures. Review reproduced three ingress issues and added regression tests. Forced migration now refuses non-terminal output files, CLI board filing checks the advisory lock and requires a marked board, and binary plist import uses the same portable Go decoder on both platforms. Final integration and installed-handler verification remain pending.

## Verified ingress milestone

The full Go race suite and vet passed on macOS and Linux ARM64 after integrating the ingress packages and the review fixes. A regression test also caught and fixed Inbox filing against a board whose column order changed before selection was committed. CLI fixture tests filed to the workspace and to the second of two identically named Obsidian columns. Rebuilt macOS ARM64, Linux ARM64 and Linux AMD64 binaries passed a PTY flow from headless capture through terminal Inbox filing and Filed history at 120×24 and 32×14. The Alfred JXA entry point delivered staged text to the portable CLI with the TUI closed. The Alfred archive passed integrity checks, the macOS URL bundle built and passed plist lint, and the Linux desktop entry passed its dry run. No URL handler or Alfred workflow was installed.

The usable ingress milestone covers terminal Inbox, headless capture, explicit migration and Linkage history/import/open. See [ingress evidence](handoffs/2026-12-14-terminal-ingress-evidence.md). Subsequent checkpoints cover the Linkage command surface, provider PTYs, automation orchestration, and board workflows. Installed OS delivery and platform permissions require separate verification before relying on the terminal builds for that workflow.
