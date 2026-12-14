# Crow — development build

Crow is a native local Markdown board built against `SPEC.md`. The verification limits for the development build are recorded below.

For contributors and new sessions, start with [AGENTS.md](AGENTS.md), [architecture](docs/ARCHITECTURE.md), and the [feature spec and TDD workflow](docs/FEATURES.md). Architectural decisions are indexed in [docs/adr](docs/adr/README.md); use the [feature spec template](docs/specs/TEMPLATE.md) for new work.

## Build and run

Select Xcode's developer directory, run `scripts/build-app.sh`, then open `build/Crow.app`. Alternatively open `Crow.xcodeproj` and run the Crow scheme. The Xcode project is generated from `project.yml` with XcodeGen; regenerate it after changing the project definition. `swift test` runs the core and store integration tests. The package uses Yams to parse YAML nodes without constructing arbitrary tagged values.

The Xcode scheme includes `CrowUITests`, which use only freshly created temporary files and an isolated workspace. Run them with `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` in an interactive macOS session configured for Xcode UI testing.

To exercise the development-only lock provider, create a JSON file containing an array such as `[{"path":"/tmp/example.md","owner":"Fixture agent","updated":"test time"}]`, and launch with `open -n --env CROW_LOCK_FIXTURE=/path/to/locks.json build/Crow.app`. Replace its contents with `[]` to release the fixture. This is not a live lock integration. Provider errors retain the last known lock and block editing and saving. `CROW_WORKSPACE_PATH` can point a development run at a separate workspace JSON file.

## Decisions

A Swift package separates document projection, workspace data, lock providers and coordinated file writes from the SwiftUI shell. Workspace data is stored as JSON in Application Support/Crow by default, with security-scoped bookmarks and independent membership IDs. Manual placement is stored outside Markdown. Saved filters remember the view from which they were created, so clearing them returns there; older filters default to All work. Saves compare a SHA-256 content revision inside a coordinated write before atomically replacing the selected file. Drafts retain their original baseline across refreshes; a conflict blocks saving until disk content is reloaded or the user explicitly reconciles against the exact compared version, and the next save checks again. The app preserves existing line-ending conventions when saving. Selected files are polled for changes; unchanged content reuses its projection. The interface uses the exported Prism theme, Sentinel mark and app icon. Focused reading currently shows Markdown source with its original line structure; editing uses the full raw source.

### Leader commands and T3 handoffs

With a card highlighted and board keyboard focus, press Space to open Crow's command menu. The menu is anchored at the bottom right of the board. `m` opens numbered column destinations; letters select a column by its first letter, duplicate initials open a numbered shortlist, and `0` opens the next page of columns. `a` opens apps: T3 Code, Obsidian when the card's file is inside an Obsidian vault, and Open in default editor. Use `o` for Obsidian and `e` for the default editor. T3 Code then offers **Start and track** (explicitly starts a run through the T3 Code CLI and shows an in-progress indicator on the card) and **Prepare draft** (opens an unsent draft). `k` opens the card's Kanban target: its own board when it has level-two columns, otherwise a linked board in a board task or note. Several targets open a numbered shortlist; the row is omitted when there is no target. Escape closes the menu, Delete returns one level, Space or an outside click dismisses it, and Up/Down plus Return navigates rows. Text fields, sheets and native menus keep their normal priority. Moves use the existing workspace or board operation, so revision checks, locks and source preservation still apply.

Opened boards are listed under **Saved views → Open boards** on the left. The list and the active board are saved in the workspace JSON, so they survive relaunch. Selecting a row switches to that board and the `×` control closes it. Closing the current board opens the last remaining board, or returns to the workspace. If you quit while on a workspace view, that view is restored while the open-board list remains. The first launch after this change seeds the list from the existing default board; once you close a board, it will not reopen automatically. Closing an entry never deletes the board file.

### New cards

`⌘N` and `Space n t` start a text card with the field focused. `Space n m` asks for a title, creates an empty Markdown note, and inserts a card that links to it. The New group works without a highlighted card and targets the active column; with no active column it uses the first visible column. A zero-column board opens Add Column first and resumes the requested card afterwards. Escape cancels without creating a card or file.

On the aggregate workspace, a text card creates a backing note in the capture folder, named from its first line. The first run asks for that folder; a collision gets the first free numeric suffix. A Markdown-file card proposes the next free name and waits for acceptance before creating anything. On an opened Obsidian board, text cards stay in the board file and Markdown-file cards create the note at the owning vault root (or the capture folder for a standalone board outside a vault). Cards are inserted at the top of the destination column and Crow stays on the board.

Saved missing wiki links remain literal. An explicit open or link action creates the empty target on demand and refuses absolute paths or paths that escape the authorized root. If a note is saved but the board or membership update fails, the composer keeps the draft and retries with the same note rather than creating a duplicate.

Leader rows are context-filtered: a row appears only when the focused card can run it now. Inapplicable or unavailable actions are omitted rather than shown as disabled placeholders — for example Open as Kanban board for a non-board card and File because T3 prompt links have no attachment ingress. A parent group is omitted when it has no applicable rows. T3 Code itself stays visible for a selected card; its Start and Prepare draft choices explain missing CLI or project configuration instead of disappearing. Missing capabilities are documented here and in the feature spec instead of being advertised as dead keys.

### Inbox, URL capture and column automations

Crow registers `crow://add-card` and accepts optional `title`, `origin`, `link`, `body`, `url`, `newMarkdown`, `requestId` and `staged` query values. Every accepted request lands in Inbox, independent of the visible board. A complete request saves silently; a missing title opens the New Card · Inbox composer with the supplied origin/link retained. Repeat delivery with the same `requestId` and payload resolves to the same Inbox row across relaunch; a different payload is rejected. `newMarkdown=true` creates one empty backing note in the capture folder and stores the Linkage reference in Inbox metadata. `body` preserves selected text; `url` accepts only HTTP(S) and is distinct from a Linkage `link`. `staged` is an opaque hand-off token used by the Alfred workflow; see below.

The Inbox sidebar destination lists Active and Filed items. Filing to a workflow column creates or reuses a backing note and normal workspace membership; filing while an Obsidian board is open uses that board's guarded task insertion. A failed destination write leaves the item active and creates no Filed history. Inbox origin, body, web URL, Linkage reference and attachments survive filing. Rows expose Open/Reveal for each durable attachment; filing writes image/file Markdown links into a new or still-empty backing note and leaves later user edits alone.

### Alfred capture

The workflow source is in `alfred/CrowCapture`; build the installable archive with `scripts/build-alfred-workflow.sh`, then open `build/Crow Capture.alfredworkflow` in Alfred. The workflow requires Alfred 5 Powerpack (keyword, Universal Actions and File Actions). It is not installed into live Alfred by this repository.

- Type `crow A title` and choose **Capture “A title”** or **Capture as new Markdown note**.
- Select text, a URL, an image or other files anywhere, open Universal Actions (or File Actions for files), and choose **Capture in Crow**.
- Selected files are copied into Crow's app-owned staging folder as one Inbox card with one attachment per file. Unsupported/folder/missing selections are reported; a multi-file failure commits nothing.
- Complete captures are silent and preserve the current selection/draft. Errors appear as an Alfred notification.

The workflow writes `capture.json` under `~/Library/Application Support/Crow/Capture Staging` (or the configured staging folder) and opens `crow://add-card?staged=<uuid>`. Crow validates the token, rejects traversal/symlinks/unsafe names, copies files into `~/Library/Application Support/Crow/Capture Attachments` with size and SHA-256 verification, and removes the staged copy after commit. Originals are never modified or deleted. Attachments survive relaunch and filing. Capture text and files never appear in URLs, shell arguments or logs. Limits: 20 files, 50 MB per file, 200 MB total, 1 MB text. See [the feature spec](docs/specs/2026-12-11-alfred-capture.md) and [ADR 011](docs/adr/011-alfred-capture-and-attachments.md).

Configuration: **Capture origin** defaults to `Alfred`. Leave **Staging folder** empty unless Crow is launched with `CROW_CAPTURE_STAGING_PATH`; then set the same absolute path in the workflow. `CROW_CAPTURE_ATTACHMENTS_PATH` overrides the attachment store.

macOS LaunchServices delivers `crow://` to one registered Crow instance, not necessarily the frontmost or the one matching your workspace. Do not run a second development/test instance that registers the same scheme during normal capture. Launch test instances with `CROW_DISABLE_CAPTURE_URL=1` so they ignore captures instead of writing them into an isolated workspace:

```sh
open -n --env CROW_WORKSPACE_PATH=/tmp/crow-test/workspace.json   --env CROW_DISABLE_CAPTURE_URL=1 build/Crow.app
```

Check `pgrep -fl Crow` before relying on URL delivery. Settings → Capture shows the staging and attachment roots used by that instance.

Column automations use `rules.yaml` (version 1) in a chosen scripts folder plus plaintext scripts. Rules bind to stable identities such as `workflow:work` or `board:<path>#<column>`, receive versioned event JSON on stdin, and run in configured order. External rule or script edits pause affected rules; the next matching event is recorded as Skipped until the changed revision is acknowledged in Settings or the Inbox menu. Shell tasks remain in progress after process exit until marked complete; a rerun from the Space menu resolves the current rule, script, project and model settings. See [the column automation spec](docs/specs/2026-12-04-column-automations.md).

Linkage history can be imported read-only from a copied preferences plist (or `CROW_LINKAGE_PLIST`). UUIDs, loops and hotkey preferences are preserved, so existing `linkage://open?id=…` links keep resolving. Global capture hotkeys, the menu-bar capture chooser and Linkage plugins are not implemented yet; see [the Linkage spec](docs/specs/2026-12-04-linkage-integration.md).

T3 automation and manual starts use T3 Code’s supported CLI (`t3 thread start --json` and `t3 thread show --json`). Crow resolves the project through the T3 project catalog (id, title, path or repository), passes optional provider/model bindings, records the returned thread and run ids, and polls thread state. A terminal T3 status clears the tracked task automatically; waiting or running threads stay in progress, and an unreachable thread stays tracked as unknown. T3 Code’s `t3code://new` link remains the **Prepare draft** path, not the launch path. A manual **Start and track** records a separate manual run on the card, blocks in-app movement while it is active, and is cleared by settlement or **Mark T3 Code complete** without stopping the T3 thread.

### Agent sessions and joins

With a card highlighted, `Space Shift+A` opens or resumes its in-Crow agent session; lowercase
`Space a` still opens Apps. On an opened Kanban board, the focused card is the target: a card that is
a wiki link to a note opens that note's session, while a plain card opens a task-scoped session whose
draft is only that card and whose Save writes it back into the board. Close the session panel to keep
a run working in the background. Use **New session** to start a fresh conversation and **History** to reopen an earlier
one. The split panel pairs Crow's Markdown draft with the provider's real embedded terminal. Direct
apply is the default; **Review changes** waits for Apply. Only explicit `⌘S` writes the selected
Markdown file. Only that draft is editable; added references are read-only.

`Space j p` joins a prompt (`s` is **Write a spec**; custom prompts come from the folder in Crow
Settings). `Space j f` joins a file as read-only context. Joined items are snapshots and persist in
the workspace; remove one or clear the stack from the agent panel. Joins attach to the focused card,
including a task-scoped card on an open board. A joined prompt is inserted into the provider's composer,
where it remains editable and unsent until Return. A successful send consumes the inserted batch.
`Space a t` offers **Start and track** or **Prepare draft**, then its payload/project choosers. Preparing a draft prefixes the unsent T3 draft with joined prompts and file links; after macOS accepts the link, the included joins are consumed and a one-shot **Restore joined prompts** action is offered on that card. Starting a run sends the composed text through the supported CLI and records only the confirmed thread.

Providers: Codex and OpenCode are supported when their CLIs are installed. Crow runs them inside a
generated outer `sandbox-exec` profile that denies reads of the original note and writes to the
original or reference files. Codex's inner sandbox is disabled because nested Seatbelt application
fails inside the outer profile; OpenCode uses `--standalone` so its server stays inside the sandbox.
Claude is shown unavailable until its CLI is installed and the adapter passes the same checks.
Provider availability and reasons appear in Settings (`⌘,`).

### Adding a command or app adapter

The command declarations live in `LeaderUIState.registry` and `LeaderUIState.appNodes` in `Sources/CrowApp/CrowApp.swift`, validated by `LeaderRegistry` in `Sources/CrowCore/LeaderRegistry.swift`. Add a sibling group or action with a unique key and stable action ID, add a branch for it in `ContentView.handleLeader`, and add a behavior test before enabling it. Dynamic menu rows (destinations, payloads, links and projects) are built and dispatched from the same `LeaderRow` array in `LeaderUIState.rows`, so a visible row and its key cannot diverge. Keep the action handler pointed at an existing operation and revalidate the card or board revision before dispatching.

To add a T3 Code destination, add a catalog entry to `~/Library/Application Support/Crow/t3-projects.json` (or point `CROW_T3_PROJECTS_PATH` at another JSON file) and relaunch Crow:

```json
[
  {"id": "crow", "title": "crow", "repository": "rymawby/crow", "path": "/Users/you/Projects/crow", "provider": "codex", "model": "gpt-6.1-terra"},
  {"id": "local", "title": "Local only", "repository": null, "path": "/Users/you/Projects/local"}
]
```

The **Prepare draft** link uses the optional `owner/name` repository identity. **Start and track** and automation Build rules use the same catalog but target T3’s supported CLI with `path` (or a real T3 project id); `provider` and `model` are optional defaults. A catalog entry without a repository can still be started from the CLI, but cannot be a draft target. Front matter can override the project, provider and model per card. When no provider accompanies an explicit model, Crow uses T3’s default. The supported `t3 thread start/show` CLI starts a run, returns its thread/run ids and reports settlement; Crow does not claim a launch from a draft link. File attachments are not offered because T3 prompt links have no attachment parameter. Crow's `crow://add-card` URL is for Inbox capture, not a T3 attachment ingress.

## Verification and outstanding work

Automated core and store tests cover metadata, file identity, filtering, workspace state, cancellation, partial read failure, large batches, file permissions and save-conflict behavior. Native manual checks used temporary fixtures: three separate files including matching basenames, duplicate import, explicit save, external-change comparison, fixture locks, move/delete/Locate recovery, permission denial and restored access, saved-filter relaunch, a 500-card import, filtering, long-column scrolling and per-view scroll restoration. Later builds added additional UI and safety changes, including the Command Palette, standalone board recents/views, board text filters and Add Column, after some of those checks. The Command Palette behavior suite and the New Card feature are covered by `swift test` (176 tests total); native New Card checks used a disposable vault and isolated `CROW_WORKSPACE_PATH` to exercise `Space n t`, `Space n m`, `⌘N`, Escape, empty-column insertion and a 900×560 window. Native checks also covered opening the palette with `⌘⇧P`, fuzzy matching, disabled reasons, create/open, focus filter, independent board filters, Jump to Column, saved board views, Back history, Recent Board Locate/removal and standalone-view rename/removal. The zero-column Add Column resume path, the first workspace capture-folder picker, filter-hidden creation feedback and missing-link activation have behavior-test evidence but were not completed through native keyboard automation. Native Replace confirmation, VoiceOver reading order/Increase Contrast and the Obsidian plugin round trip still need verification. The Obsidian Kanban plugin was not found in accessible vault configuration during this pass.

The capture/Inbox/automation slice adds 37 behavior tests (214 total) and native process checks with disposable fixtures: URL delivery on warm and cold launch, one persisted Inbox row across retries, native menu filing to Backlog with destination automation, external rule edit → Skipped → acknowledgment → resumed run, Linkage import preserving UUIDs/loops/hotkeys, and a real Build filing that started a T3 thread and settled it from the CLI status. See [ADR 010](docs/adr/010-url-capture-inbox-automations.md) and the four 2026-12-04 feature specs. That automation session had no visible Crow window, so Inbox/settings visuals, Space popup, VoiceOver and window-size checks remain outstanding.

The 2026-12-11 Alfred capture slice brings `swift test` to 283 tests (0 failures) with disposable staging, attachment and workspace fixtures. It covers legacy request-id payloads, body/URL preservation, staged manifest validation, traversal/symlink rejection, multi-file all-or-nothing import, duplicate names, relaunch, filing and original-file preservation. `scripts/build-alfred-workflow.sh` validates the workflow plist and JXA entry points and produces `build/Crow Capture.alfredworkflow`; dry-run captures verified text, URL, Linkage and multi-file manifests. The workflow was not imported into live Alfred, `crow://` was not delivered to a running Crow, and native Inbox/attachment visuals remain unverified. See [ADR 011](docs/adr/011-alfred-capture-and-attachments.md) and [the feature spec](docs/specs/2026-12-11-alfred-capture.md).

The 2026-12-14 manual T3 handoff slice brings `swift test` to 305 tests (0 failures); `ManualT3Tests` now holds 22 behavior tests covering mode availability and guidance, CLI-versus-draft project eligibility, manual run identity and labels, duplicate suppression, failed and stale launches, unknown settlement, manual completion leaving rule runs active, reload/legacy decoding, the leader mode and completion rows, a real `ProcessT3CLIRunner` launch against a disposable script, and four later review regressions: a linked-note board task tracking the originating task while sending the note payload, identical task text shifting onto a recorded line without misattribution, clearable detached runs with a board-key parsing check, and session-only reporting when a confirmed launch cannot be persisted. `scripts/build-app.sh` produced `build/Crow.app`, and the UI-test bundle builds. A native UI run of the new start test connected but the leader popup did not appear (the app was reported disabled); the pre-existing `testLeaderSpaceMovesWorkspaceCardAndPreservesSource` failed identically in the same session, so native keyboard interaction remains blocked here. See [the feature spec](docs/specs/2026-12-14-manual-t3-handoff.md) and [ADR 012](docs/adr/012-manual-t3-handoff.md).

The Xcode app, compiled asset catalog and UI-test bundle build successfully. The UI suite now runs with ad-hoc signing (`CODE_SIGNING_ALLOWED=YES`, `CODE_SIGN_IDENTITY=-`); the unsigned runner hung before connecting on macOS 27. `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` executed 29 UI tests: 18 passed and one drag-and-drop test failed identically on the unmodified baseline commit. Passing tests cover explicit save, external-change draft protection, a second disk change during comparison, window-close decisions, palette opening/navigation, `⌘K` remaining Move Card Up (not the palette), `⌘⇧K` removal, Move Card Up, physical-key `⌘L` routing with the Move selected right menu command, Add Column, caret/draft restoration, dirty-draft navigation guard, Recent Board Locate/removal, standalone-view rename/removal, command search and keyboard filtering. The keyboard move sheet and filter clearing back to Backlog were exercised manually with temporary fixtures. Full and compact board windows were visually inspected against the handoff, including full and compact states with Increase Contrast and Reduce Transparency enabled and a focused state with Reduce Motion enabled; system settings were restored. With VoiceOver enabled, a temporary file was added via the native picker and an existing fixture was filtered, opened, edited and saved. A VoiceOver modifier-key conflict was corrected and rechecked. The user confirmed the initial image announcement was understandable; the later spoken card and control check instead reported Universal Control was not responding, and the user asked not to spend further time on VoiceOver.

### Obsidian Kanban boards

Add the root board Markdown to the workspace and open it as a Kanban board. Crow detects an enclosing Obsidian vault when possible; otherwise add its folder using **Vaults → Add vault…**. Add more vaults through the same menu; standalone Markdown files can be added separately with **Add files…**. Level-two headings become columns and top-level tasks become cards. Wiki links and embeds resolve against Markdown files in connected vaults without adding them to the workspace. A link first searches its originating vault, then all connected sources; ambiguous names require a path in the wiki link. Vaults are link sources, and only individually added Markdown files become aggregate workspace cards. Hidden folders and symbolic links are excluded; use **Vaults → Refresh vaults** after adding or renaming notes. Removing a vault does not delete its files. Use **Read / edit Markdown** to edit the source and explicitly save with the existing conflict protection. Return with the back button or a workspace view.

On an Obsidian board, moving a card with Command-Left / Command-H or Command-Right / Command-L writes the move to that board file immediately. The write checks the file revision and lock state. Cards are inserted at the top of the destination column.

On board screens, use Command–arrow keys or Command–H/J/K/L to move the selected card; vertical moves reorder it within its column. Command–Shift–P opens the Command Palette (`Command Palette…` in the File menu); Command–K still moves the selected card up. The palette also accepts Shift–Control–P when macOS or a remapper such as Karabiner-Elements swaps Command and Control. `scripts/build-app.sh` builds an optimized Release app.

The Command Palette searches commands, authorized Obsidian boards, sidebar views and the active board’s columns in one ranked list. It can create a zero-column board, focus or clear the active text filter, save a standalone board filter as a local view, add a column, jump to a column, and retrace board/view history. Standalone board filters last for the session; Recent Boards, standalone views and their board references persist in workspace JSON. Create New Board and Add Column only write after their normal checks; creating a board does not add it to aggregate workspace membership.

On an empty workspace, choose an existing Kanban Markdown file as the default board, or add Markdown files without choosing one. You can set or clear the default from a file card’s detail view. The default is a workspace preference; the Markdown file remains at its selected location.
