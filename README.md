# Crow

Crow is a keyboard-first terminal app for local Markdown and Obsidian Kanban. The [terminal parity audit](docs/TERMINAL-PARITY.md) tracks the migration from the legacy macOS app, including workflows that still need terminal integration.

For contributors and new sessions, start with [AGENTS.md](AGENTS.md), [architecture](docs/ARCHITECTURE.md), and the [feature spec and TDD workflow](docs/FEATURES.md). Architectural decisions are indexed in [docs/adr](docs/adr/README.md); use the [feature spec template](docs/specs/TEMPLATE.md) for new work.

## Terminal app

The terminal app lives in the Go module under `tui/`. It uses Bubble Tea v2 for input and rendering, and Lip Gloss for its **Midnight Aviary** styling: deep ink surfaces, electric-cyan focus, violet section accents, and coral/mango status cues. The `✦ Crow` frame, colorful cards and friendly empty states remain keyboard-first and compact; explicit `▶`, `●`, `✓` and `!` markers keep selection and status readable without color. It uses the same Markdown files and the same product rules for cards, workflow placement, Obsidian Kanban boards, vault-authorized wiki links and guarded saves, without depending on the macOS app. The shared contract is [the terminal feature spec](docs/specs/2026-12-14-terminal-crow.md); the workspace and coordination decision is [ADR 013](docs/adr/013-terminal-workspace-and-coordination.md). The [Inbox-default amendment](docs/specs/2026-12-15-terminal-inbox-default-and-board-layout.md) and [ADR 022](docs/adr/022-terminal-inbox-default-and-aggregate-board-retirement.md) retire the fixed aggregate board from normal terminal navigation: the terminal opens in Inbox and uses standalone marked Kanban boards. Legacy workspace records, saved filters and headless filing remain compatible but the fixed workflow board is no longer a public destination.

Requires Go 1.26 or newer. Build and run from the repository root:

```sh
cd tui
mkdir -p ../build
go build -o ../build/crow-terminal ./cmd/crow
../build/crow-terminal /path/to/note.md /path/to/vault-folder /path/to/board.md
```

A Markdown file argument joins the terminal workspace as a note membership and remains reachable through `Ctrl+P` discovery and note detail; the terminal does not show the retired fixed aggregate board. A folder argument authorizes an Obsidian vault for link discovery; it does not add every note as a card. A Markdown file carrying the `kanban-plugin: board` or `basic` front matter marker opens explicitly as an Obsidian Kanban board. With no arguments the last terminal workspace is restored at `~/Library/Application Support/CrowTerminal/workspace.json` on macOS, or `$XDG_STATE_HOME/crow/workspace.json` (`~/.local/state/crow/workspace.json` by default) on Linux. The terminal starts in Inbox unless an explicit marked board or a resumable `currentBoardPath` applies. `CROW_WORKSPACE_PATH` overrides that path, which is useful for disposable fixtures. The terminal schema is deliberately separate; pointing it at the macOS app's workspace JSON is refused visibly and the file is left untouched.

### Installing and starting

Build once, then run the binary from a stable path. The TUI and the headless commands share one terminal workspace, so a capture made while the TUI is closed appears in Inbox on the next launch (or automatically while it is open):

```sh
mkdir -p build ~/bin
(cd tui && go build -trimpath -o ../build/crow-terminal ./cmd/crow)
cp build/crow-terminal ~/bin/crow
~/bin/crow                    # restore the terminal workspace
~/bin/crow note.md vault/     # start with explicit paths
```

Install OS routing only after the CLI works from a terminal. On macOS:

```sh
scripts/install-macos-url-handler.sh
# Move build/Crow URL Handler.app to a stable location, then open it once
# (or rerun with --register) and select Crow for crow:// and linkage://.
```

The bundle contains the portable CLI, so LaunchServices does not need a shell `PATH` or `CROW_CLI`. LaunchServices does not inherit shell variables; the bundled binary is used. An idle launch exits after a few seconds, so the installer's "open it once" step does not leave an invisible process. On Linux:

```sh
CROW_CLI="$HOME/bin/crow" scripts/install-linux-desktop.sh --install
```

This writes the per-user desktop entry and selects it for both schemes with `xdg-mime`. Without `CROW_CLI` the installer uses `build/crow-terminal`, then `build/crow`, then `crow` on PATH. Desktop dispatch comes from the desktop environment; a headless machine still uses the CLI directly.

### Startup and migration order

Use a disposable copy first. The native workspace is a migration source, not a live terminal state.

1. Copy the native state; do not point the terminal app at the live file:

   ```sh
   cp "$HOME/Library/Application Support/Crow/workspace.json" ./crow-native-copy.json
   cp "$HOME/Library/Preferences/com.linkage.Linkage.plist" ./Linkage-copy.plist  # if present
   ```

2. Preview the import, review every skipped or unresolved record, then import the copy into the terminal workspace:

   ```sh
   ./build/crow-terminal migrate-native ./crow-native-copy.json --dry-run
   ./build/crow-terminal migrate-native ./crow-native-copy.json
   ```

3. Import Linkage history from the copied preferences, then check preserved UUIDs and loops:

   ```sh
   ./build/crow-terminal link import --plist ./Linkage-copy.plist
   ./build/crow-terminal link list
   ```

4. Start the TUI and review Inbox, filed history, Linkage history, old `linkage://open?id=…` links, saved filters and boards before installing OS routing or Alfred.

5. Keep the legacy app installed read-only until the remaining items in the [parity audit](docs/TERMINAL-PARITY.md) are closed. Installed Crow handlers forward to the portable CLI and do not launch the SwiftUI app.

The destination defaults to Crow Terminal's workspace. Migration refuses to replace an existing workspace unless you explicitly use `--force`, which only permits an existing terminal workspace. The original remains readable as a migration source. Migration preserves legacy saved-filter records for compatibility and restores standalone board views and recent boards. Use `b` in Inbox to jump to a Kanban board. `Ctrl+P` searches recent boards, commands, and standalone board views (authorized notes appear once you type a query), edits a standalone board view in place, or creates a new board or column. On an Inbox or standalone board, `Space f o` explicitly opens a marked board and `Space f a` adds a Markdown file. `Space u r` opens rules from the Inbox leader; `Space r` reveals the source on a board task.

### Terminal keys

| Input | Action |
| --- | --- |
| Arrow keys or `h` `j` `k` `l` | Move focus between cards and columns |
| `Tab` / `Shift+Tab` | Next / previous column |
| `Enter` | Open the focused card or board card |
| `e` | Edit the focused note in `$VISUAL` or `$EDITOR` (default `vi`) |
| `Shift`+arrows | Move the selected card left/down/up/right |
| `Shift+H` `Shift+J` `Shift+K` `Shift+L` | Letter alternative for moving the selected card |
| `Shift+Backspace` | Standalone board: delete the focused card (linked notes are kept; locks and external-change checks apply) |
| `Space` | Bottom-right leader popup with command keys and groups (Inbox and board aware) |
| `m` | Full contextual action list |
| `i` | Inbox, including pending captures and filed history (default home screen) |
| `Ctrl+L` | Linkage history |
| `n` | New card on a standalone board; creates a backing-note card |
| `Space n a` | New agent session on a standalone board: create a linked card/note, then open Neovim + agent |
| `b` | Inbox: board-only quick jump to open, recent and discovered marked Kanban boards (archive folders and Obsidian Excluded files omitted); on a standalone board, return to Inbox |
| `a` | Inbox: add a Markdown membership, searchable in `Ctrl+P`; `Space f o` opens a marked board |
| `o` | Inbox: open the selected Linkage reference; on a standalone board, see `Space m` and `Space o` |
| `/` | Filter the focused standalone board |
| `Ctrl+P`, `Command+P` or `P` | Searchable command palette: commands, open/recent/discovered boards, board views, rules, retained drafts; authorized notes appear when you type a query |
| `r` | Reload the focused board or notes from disk |
| `?` | Keyboard and installation help |
| `Esc` | Go back, close an overlay, clear a board filter, or return to Inbox from a board |
| `q` / `Ctrl+C` | Quit |

Shift+arrows (or Shift+H/J/K/L) move the selected card; plain arrows only change focus. Command chords are left to the terminal and OS so they do not clash. Shift+Backspace deletes the focused board card using the same guarded board write and lock checks as Remove card. Terminal bracketed paste works in prompt fields, palette and filter search boxes, the split script editor, and hosted terminals.

Below captures, the Active Inbox has three card boards. **Working** and **Needs attention** show the agent's status, including completions from the last 24 hours. **Recent boards** shows board titles and locations. Each section fits one to three cards across as the terminal resizes. Navigate with arrows or `hjkl` and press `Enter` to reattach to a session or open a board. `Tab` switches to Filed history and `b` searches for boards. See the [Inbox dashboard card boards spec](docs/specs/2026-12-18-inbox-dashboard-card-boards.md).

### Persistent Neovim, agent splits and Inbox notes

The terminal app hosts real Neovim and agent CLI PTYs in a detached background process (`crow host serve`). Press `Space` twice on a standalone board card to open its note in Neovim full-screen. A plain board card is first converted to a Markdown note beside the board (`title`, `description`, `origin`, tags, dates and other `Key: value` metadata in valid YAML front matter; collisions get ` 2`, ` 3` … names) and the task becomes a wiki link while preserving checkbox state and unrelated board content. Linked notes missing or ambiguous in authorized vaults produce a recoverable error and are never created or overwritten.

Press `Space Shift+A` to open Neovim and the selected agent CLI side by side. The agent runs in the note's project folder resolved through the machine-local, human-editable `project-folders.json` beside the workspace JSON (`CROW_PROJECT_FOLDERS_PATH` overrides; schema `{"projects":{"Project":"/absolute/folder"}}`). A missing mapping prompts for that project's folder and saves it locally; an invalid configured folder is an error and never silently uses another folder. With no project front matter the note's folder is used. Every provider receives the note path and embedded `crow-board` skill as initial context; board launches also include the originating card and column. Provider permission defaults are not broadened by Crow.

On a standalone board, `Space n a` or **Command Palette → New agent session** asks for a title, creates a collision-free supporting note beside the board and an unchecked wiki-linked card at the top of the exact destination column, then opens the split. The note starts with `agent_status: input_required`, launch board/card/column/session fields and timestamps. Agents actively set `agent_status` to `input_required`, `working`, `done` or `error` with `agent_status_detail`; this is deliberately separate from aggregate workflow `status`, board position, checkbox state and OSC process activity. Use `crow card create --board <path> --column <1-based> --title <title> [--json]` for the same guarded creation headlessly, and `crow card status --status <state> [--note <path>] [--detail <text>] [--json]` for lifecycle updates. Agent sessions supply `CROW_CARD_NOTE`, `CROW_CARD_KEY`, `CROW_BOARD_PATH`, `CROW_COLUMN_KEY`, `CROW_BOARD_COLUMN`, `CROW_SESSION_KEY`, `CROW_WORKSPACE_PATH`, `CROW_SESSION_ROOT` and `CROW_CLI_PATH`; the skill is also checked in at [`.agents/skills/crow-board/SKILL.md`](.agents/skills/crow-board/SKILL.md). Creation preserves external edits and rolls back only a new unchanged note on board-save failure. Status writes preserve unrelated YAML/body/line endings and refuse locks, retained drafts, modified/conflicted Neovim buffers and concurrent edits. See [the feature spec](docs/specs/2026-12-18-agent-board-skills.md) and [ADR 030](docs/adr/030-agent-board-skill-and-lifecycle.md).

Full-screen Neovim and the editor/agent split preserve the emulator's SGR foreground/background/attributes, background-painted cells, safe hyperlinks and hardware cursor shape/visibility (including resize and reconnect); mouse click/drag/release/wheel events are forwarded to a pane whose child enabled mouse reporting, and bracketed paste follows the focused child's mode. See [the terminal session fidelity spec](docs/specs/2026-12-17-terminal-session-fidelity.md) and [ADR 028](docs/adr/028-terminal-session-rendering-fidelity.md).

Closing Crow or returning to the board does not stop these sessions; `crow host status|snapshot|stop` manages the host. Reopening Crow reconnects and restores live processes and the last-focused pane. If the host or machine died, sessions are shown as interrupted with saved files and history preserved, and `r` starts a fresh session; unsaved in-memory editor state is not claimed to survive. Editor and agent resets are independent: `ctrl+r` resets Neovim immediately, `ctrl+n` resets the agent while appending the previous conversation (provider, conversation id when captured, transcript path) to `ctrl+t` history, and `ctrl+shift+r` resets both. Codex resumes via captured rollout ids; OpenCode uses Crow-generated session ids; Pi history is transcript-only in Crow, and retained conversations can be opened through Pi; entries whose provider id cannot be captured are labelled transcript-only and are never presented as resumable. Provider activity uses reliable OSC 7501 state reports when available: `working` animates a spinner, `waiting`/`completed`/`error` are shown when reported, and unknown activity shows neutral active. Per-card status is isolated.

If disk changes while Neovim has unsaved edits, both the disk version and the unsaved Neovim buffer are preserved as conflict snapshots and shown side by side; `1` keeps Neovim, `2` keeps disk, `3` keeps both (writes the unsaved version beside the note and reloads Neovim from disk). Neither side is silently overwritten. Defaults (`ctrl+g` switch pane, `ctrl+o` return to split, `ctrl+b` return to board, `ctrl+r`/`ctrl+n`/`ctrl+shift+r` resets, `ctrl+t` history) are configurable in `keybindings.json` beside the workspace JSON or via `CROW_KEYBINDINGS_PATH`; run `?` for the current bindings.

New Inbox captures immediately create a Crow-owned Markdown note with front matter containing all available capture metadata (`title`, `origin`, `source_url`, `link`, `linkage`, `tags`, `captured`, `request_id`, `attachments`, `task_source`) in the configured capture folder, defaulting to an `Inbox` folder beside the workspace (`CROW_INBOX_FOLDER` overrides). Failed note creation keeps the Inbox item with a visible error and a safe retry (repeating the same request reuses the item/note, never duplicates). The Inbox actions can link an existing authorized-vault note instead (`noteKind: existing`) and edit either kind in Neovim in place. Moving a Crow-owned note to a board moves the file beside the board and updates wiki/embed and Markdown references across configured vaults with revision checks and rollback/recovery; moving an existing vault note leaves it in place. Copying duplicates only the card, leaving both cards linked to the original note. Destination filename collisions offer Replace, Merge (explicit resolution for each differing shared front-matter key; existing body, `---`, incoming body), Create new (unique filename) or Cancel. Inaccessible vaults or links, concurrent Obsidian edits and injected failures preserve both originals or journal a recoverable transfer instead of claiming success; see [the feature spec](docs/specs/2026-12-17-neovim-agent-inbox-notes.md) and [ADR 027](docs/adr/027-persistent-session-host-and-inbox-notes.md).

On a standalone board, press `Space m b` to move a card to an eligible board column, `Space i` to move the focused card to Inbox, `Space t` to move it to another board column (only a different board is offered), `Space n t` to create a card, or `Space f o` to open another marked board. Move to Inbox and Move to board are also in the contextual `m` actions. Cancel with `Esc` or Back returns without writing. A source/destination revision change or new lock leaves both boards intact and reports the issue. Moving to Inbox preserves the task body, links, checkbox state, indentation and line endings in structured capture data; the Inbox shows a readable title/body, and a later Inbox-to-board move reconstructs the complete task block. Linked-note sessions stay under the linked note's identity; plain task drafts, active processes, tracked automation or destination state conflicts block with an explanation, and active automation/T3 runs block both destinations. Because board card ids are line positions, transfers also remap completed automation history on every shifted card/column on both boards (and on Inbox-to-board insertion) while blocking any shifted card with agent state, a retained draft, an active run or a live process; interrupted transfers are journaled in workspace JSON and reconciled on retry or relaunch without duplicating destination cards or deleting ambiguous sources; a committed destination with a blocked source removal is shown as incomplete, and an ambiguous revision keeps the record for review. Use `Backspace` to go back a group, `Esc` to close, or arrows and `Enter` to choose a visible row. Crow lists duplicate column names with their original numbers. Board columns are sized from the actual terminal width with a readable minimum and gaps, show as many columns as fit up to the board’s own column count, and preserve the focused column across resizes and horizontal navigation.

`Space k` opens the focused card's Kanban target read-only: its own marked Kanban board when it has level-two columns, otherwise a linked board resolved from the note or task. Several targets open a numbered shortlist and the current board is never offered for a task. `Space a` shows the eligible apps for the selection — T3 Code, Obsidian only inside a vault when an installed app can handle `obsidian://`, and Open in default editor. `Space o` is the terminal equivalent of Saved views → Open boards: numbered rows switch boards, `x` closes the current board, `c` closes a chosen board, and `b` retraces board history. Closing the last board returns to Inbox (or the screen it was opened from) and never deletes the board file. The Inbox leader exposes the same Open boards group when boards are recorded, plus Files and Automations. The default Obsidian check only inspects installed application paths; `CROW_OBSIDIAN_APP` can point at a disposable bundle for isolated checks.

Inside a focused note detail, `j`/`k` scroll and `l` opens the resolved wiki-link list. `a` adds a vault note as an editable workspace membership, discoverable via `Ctrl+P`, and `o` opens a marked note as a board. A conflict view keeps both the current disk text and the retained draft; `e` reopens the draft against the current revision, `r` reloads the disk version after confirmation, and `x` discards the draft.

### Capture and Linkage

Use the portable CLI with or without the TUI running:

```sh
./build/crow-terminal capture --title "Follow up" --origin Terminal
./build/crow-terminal inbox list
./build/crow-terminal link import --plist /path/to/Linkage-copy.plist
./build/crow-terminal link list
./build/crow-terminal link prefs
./build/crow-terminal link capture --action copyMarkdown
./build/crow-terminal link relink <uuid> --path /moved/file.pdf
```

The terminal starts in Inbox: press `i` to return to it, `b` to jump directly to a Kanban board, and `Ctrl+L` for Linkage history. Captures that arrive while the TUI is active appear automatically in Inbox with a quiet notice; `r` remains available as an explicit reload. Inbox cards Copy or Move to an open/recent standalone board column through the shared leader; the original capture, note and attachment files stay intact. Insertion shifts later destination line ids, so completed task-scoped automation history on later cards/columns is remapped with its run ids while agent state, drafts, active runs and live processes on shifted cards block with the board unchanged. Captures created by moving a standalone board task to Inbox also retain structured checkbox, indentation and line-ending details so a later Move to board restores the complete task block; existing captures remain compatible. Linkage history supports fuzzy search, open, `1`–`5` copy/loop actions, a chooser, Send to Inbox and explicit relinking. The macOS Linkage importer and Linux importer both accept binary and XML preference copies, including history UUIDs, loops and hotkey preferences.

For Alfred, import the checked-in [Crow Capture workflow](<alfred/Crow Capture.alfredworkflow>) and set its **Crow terminal executable** configuration (`CROW_CAPTURE_CLI`) to the absolute path of `build/crow-terminal`. That sends captures directly to the terminal Inbox. See the [workflow source notes](alfred/CrowCapture/README.md). For OS-level `crow://` and `linkage://` links, [build the macOS URL handler](scripts/install-macos-url-handler.sh) or [preview the Linux desktop entry](scripts/install-linux-desktop.sh). [Build the macOS menu-bar/hotkey agent](scripts/install-macos-linkage-agent.sh) for global capture with a native chooser; it reads the imported hotkey pairs and opens Linkage history in the TUI. All adapters use the portable CLI. Registration, login items and hotkeys are separate explicit installation steps. See [ADR 014](docs/adr/014-terminal-ingress-and-migration.md), [ADR 015](docs/adr/015-portable-linkage-actions-and-adapters.md) and the [Linkage evidence](docs/handoffs/2026-12-14-terminal-linkage-platform-evidence.md).

### Automation and T3

Use `settings show` on the Crow CLI to see the scripts folder, project catalog, CLI path and default agent provider. `Space u s` shows automation status, `Space u r` lists every configured rule with its exact source revisions, `e` opens the plaintext `rules.yaml` in `$VISUAL`/`$EDITOR`, and `Enter`/`s` opens the selected script in an in-app split editor beside an interactive terminal; `ctrl+t` starts the shell explicitly (it gets no Crow-supplied command and runs in the scripts folder), `ctrl+s` saves through the revision-checked path, and `ctrl+\` closes the split and stops the shell. On the rules screen, `t` enables or disables the selected rule, `J`/`K` move it one position, and `c` assigns it to Inbox, a workspace column or a known board column; each change is confirmed and requires the exact reviewed rules revision. A missing script inside the automation folder can be created from the split editor with `ctrl+s`. `Space u a` asks you to acknowledge the current rules and scripts before they can run, and `Space u b` reviews stale board-column rule selectors after a heading shift so you can rebind one explicitly; the same review is in the full action menu and the palette. Rules use an isolated external draft; script edits stay in memory until saved, never overwrite a changed source, never acknowledge themselves and never dispatch; a saved revision pauses affected rules until `Space u a`. Typing in the shell is your own input and does not run the configured script. Committed Inbox arrivals and filings can trigger configured rules. The full action menu (`m`) exposes applicable automation reruns and completion.

`Space a t` opens T3 Code choices. Choose `s` to start and track a run or `d` to prepare an unsent draft, then choose **Text**, **Link** or **Full rendered text** and a configured project. Link opens an ordered chooser over the original source URL, the source file, the Obsidian location and resolved linked notes. File is not offered because T3 has no attachment ingress. `Space a t r` refreshes thread status. Active runs block moving their card. Marking a run complete stops Crow's tracking while the thread continues. Pending joins prefix the chosen payload in order and are consumed only by an accepted start or draft delivery. See the [terminal parity audit](docs/TERMINAL-PARITY.md) for pending events, provider sessions and verification limits.

### Editing, locks and limits

Editing writes the card to an isolated draft under `drafts/` beside the terminal workspace JSON, then runs the editor with the note path as one argv argument (never through a shell). Leaving the editor attempts a guarded save. The terminal compares a SHA-256 content revision while holding an advisory `flock` in the system temporary directory, preserves the existing file permissions and line-ending convention, and atomically replaces the target. If the disk changed, both the disk file and the draft are kept; the draft is recorded in workspace JSON so it survives restart and appears in the palette. Legacy workspace moves change placement only and remain compatible with headless filing. Board moves, edits, captures and removals rewrite only the owning board file and preserve its other lines, duplicate headings, nested detail lines and `%% kanban:settings` block. Removing a membership or a board card never deletes a linked note.

`CROW_LOCK_FIXTURE` points at the same development-only JSON lock array used by the macOS app. Locked cards remain readable but cannot be edited or moved; this is not a production lease integration. External editors and other programs that ignore Crow's advisory lock cannot be excluded from writing. Crow still refuses to overwrite a file whose revision changed before the guarded save, but a writer that changes the file between that check and the atomic rename can win; keep the draft and reconcile if that happens. Source saves and workspace saves both coordinate with other terminal instances. A stale workspace save is rejected. Restart to load the latest workspace before retrying the change. The terminal stores plain paths rather than macOS security-scoped bookmarks and relies on filesystem permissions. Files over 5 MB are not loaded for editing. A background poll (1 s, or 3 s above 100 sources) baselines at launch, debounces bursts and refreshes authorized notes and opened/member boards without `r`; external changes become unambiguous Added/Removed/Edited automation events, while duplicate titles, renamed/replacement tasks and unsafe shifted column identities are suppressed with a visible notice. A board rule whose stored selector no longer resolves to its recorded heading pauses as **Skipped** and is reviewed and explicitly rebound with `Space u b` after exact rules and board revision checks; the rebind writes only that rule's selector and heading, runs nothing and does not enable an unacknowledged workspace. A same-title duplicate shift and the duplicate-title/rename chooser remain open, and there is no filesystem event subscription. See [the observation handoff](docs/handoffs/2026-12-14-terminal-observation-evidence.md) and [the binding rebind handoff](docs/handoffs/2026-12-14-terminal-binding-rebind-evidence.md) for the exact limits.

The terminal uses textual focus and status cues and supports `NO_COLOR`. The [parity audit](docs/TERMINAL-PARITY.md) tracks remaining workflows, including provider sessions, the visual automation rule surface and live macOS/Linux installation checks. Linkage actions and platform adapters are implemented; their unverified live registration, permission and bookmark paths are listed in the [Linkage evidence](docs/handoffs/2026-12-14-terminal-linkage-platform-evidence.md).

### Terminal verification

`cd tui && go test -race ./... -count=1` and `go vet ./...` exercise the terminal Go implementation. The audit records the environments and interactive workflows verified independently.

Independent PTY runs of the macOS ARM64 and Linux ARM64 binaries covered normal and 32×14 terminals, focused reading, workspace moves and restart persistence, external-editor save and conflict retention, and moves between duplicate headings in a CRLF Obsidian board. The tests verified that workspace moves preserved the source note and that board moves preserved nested tasks and settings. Linux AMD64 passed the same PTY smoke test under Docker emulation. Board card transfer fixtures at 120×30 and 32×14 additionally covered Move to Inbox with structured task round-trip through Inbox-to-board and direct Move to board into duplicate columns, with unchanged linked notes and an empty final journal. See the terminal spec and [board transfer evidence](docs/specs/2026-12-16-board-card-transfers.md) for remaining limits, including ambiguous records requiring explicit review, and Obsidian plugin round-trip verification.

## Legacy macOS development reference

Select Xcode's developer directory, run `scripts/build-app.sh`, then open `build/Crow.app`. Alternatively open `Crow.xcodeproj` and run the Crow scheme. The Xcode project is generated from `project.yml` with XcodeGen; regenerate it after changing the project definition. `swift test` runs the core and store integration tests. The package uses Yams to parse YAML nodes without constructing arbitrary tagged values.

The Xcode scheme includes `CrowUITests`, which use only freshly created temporary files and an isolated workspace. Run them with `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` in an interactive macOS session configured for Xcode UI testing.

To exercise the development-only lock provider, create a JSON file containing an array such as `[{"path":"/tmp/example.md","owner":"Fixture agent","updated":"test time"}]`, and launch with `open -n --env CROW_LOCK_FIXTURE=/path/to/locks.json build/Crow.app`. Replace its contents with `[]` to release the fixture. This is not a live lock integration. Provider errors retain the last known lock and block editing and saving. `CROW_WORKSPACE_PATH` can point a development run at a separate workspace JSON file.


## Decisions

A Swift package separates document projection, workspace data, lock providers and coordinated file writes from the SwiftUI shell. Workspace data is stored as JSON in Application Support/Crow by default, with security-scoped bookmarks and independent membership IDs. Manual placement is stored outside Markdown. Saved filters remember the view from which they were created, so clearing them returns there; older filters default to All work. Saves compare a SHA-256 content revision inside a coordinated write before atomically replacing the selected file. Drafts retain their original baseline across refreshes; a conflict blocks saving until disk content is reloaded or the user explicitly reconciles against the exact compared version, and the next save checks again. The app preserves existing line-ending conventions when saving. Selected files are polled for changes; unchanged content reuses its projection. The interface uses the exported Prism theme, Sentinel mark and app icon. Focused reading currently shows Markdown source with its original line structure; editing uses the full raw source.

### Leader commands and T3 handoffs

With a card highlighted and board keyboard focus, press Space to open Crow's command menu. The menu is anchored at the bottom right of the board. `m` opens numbered column destinations; letters select a column by its first letter, duplicate initials open a numbered shortlist, and `0` opens the next page of columns. `a` opens apps: T3 Code, Obsidian when the card's file is inside an Obsidian vault, and Open in default editor. Use `o` for Obsidian and `e` for the default editor. T3 Code then offers **Start and track** (explicitly starts a run through the T3 Code CLI and shows an in-progress indicator on the card) and **Prepare draft** (opens an unsent draft), followed by **Text**, **Link** or **Full rendered text** and a project. Choosing a payload, a link or a project does not submit; only the explicit start or a draft-link delivery has a handoff side effect. `k` opens the card's Kanban target: its own board when it has level-two columns, otherwise a linked board in a board task or note. Several targets open a numbered shortlist; the row is omitted when there is no target. Escape closes the menu, Delete returns one level, Space or an outside click dismisses it, and Up/Down plus Return navigates rows. Text fields, sheets and native menus keep their normal priority. Moves use the existing workspace or board operation, so revision checks, locks and source preservation still apply.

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

The workflow source is in `alfred/CrowCapture`, and its built importable archive is tracked at `alfred/Crow Capture.alfredworkflow`; open that archive in Alfred. Rebuild it with `scripts/build-alfred-workflow.sh` after source changes. The workflow requires Alfred 5 Powerpack (keyword, Universal Actions and File Actions). It is not installed into live Alfred by this repository.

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

Column automations use `rules.yaml` (version 1) in a chosen scripts folder plus plaintext scripts. Rules bind to stable identities such as `workflow:work` or `board:<path>#<column>`, receive versioned event JSON on stdin, and run in configured order. External rule or script edits pause affected rules; the next matching event is recorded as Skipped until the changed revision is acknowledged in Settings or the Inbox menu. A board selector whose heading moved pauses its rule and is reviewed and explicitly rebound with `Space u b`; the rebind requires the exact reviewed rules and board revisions. Shell tasks remain in progress after process exit until marked complete; a rerun from the Space menu resolves the current rule, script, project and model settings. See [the column automation spec](docs/specs/2026-12-04-column-automations.md).

A rule action can also update one front matter scalar on the first linked note of an arriving board card: set `action.type: frontmatter`, required `property`, and required `value` (for example `property: project`, `value: Crow`) on an Added board-column rule. Crow resolves the first Markdown or wiki note link in the card task/details through authorized vaults only, creates or replaces the property without disturbing other front matter, comments, body text or line endings, and fails visibly without writing for missing, ambiguous, locked, dirty, malformed, unauthorized or non-Markdown targets. Successful and failed updates complete immediately and later matching rules still run. Configure the rule in `rules.yaml` (choose the board column with `Space u r` → `c`, or edit the file and acknowledge the exact revision); interactive native and terminal setup instructions and the machine-local `project-folders.json` mapping schema are in [the linked-note automation spec](docs/specs/2026-12-17-linked-note-column-automation.md). Board paths shown there are placeholders; no personal paths or rules are included in repository defaults.

Linkage history can be imported read-only from a copied preferences plist (or `CROW_LINKAGE_PLIST`). UUIDs, loops and hotkey preferences are preserved, so existing `linkage://open?id=…` links keep resolving. The terminal runtime now handles all four `linkage://` hosts, copy/loop/Inbox actions and relinking; the SwiftUI-free macOS agent supplies the menu-bar action chooser, global hotkeys and launch-at-login wiring, while Linux capture uses an explicit adapter. Live registration and permission verification remain outstanding; see [the Linkage spec](docs/specs/2026-12-04-linkage-integration.md).

T3 automation and manual starts use T3 Code’s supported CLI (`t3 thread start --json` and `t3 thread show --json`). Crow resolves the project through the T3 project catalog (id, title, path or repository), passes optional provider/model bindings, records the returned thread and run ids, and polls thread state. A terminal T3 status clears the tracked task automatically; waiting or running threads stay in progress, and an unreachable thread stays tracked as unknown. T3 Code’s `t3code://new` link remains the **Prepare draft** path, not the launch path. A manual **Start and track** records a separate manual run on the card, blocks in-app movement while it is active, and is cleared by settlement or **Mark T3 Code complete** without stopping the T3 thread. Manual handoffs compose pending joins, then the explicitly chosen Text, Link or Full rendered text payload; a board task that links a note sends the note and note joins while tracking the originating task.

### Agent sessions and joins

With a card highlighted, `Space Shift+A` opens or resumes its in-Crow agent session; lowercase
`Space a` still opens Apps. On an opened Kanban board, the focused card is the target: a card that is
a wiki link to a note opens that note's session, while a plain card opens a task-scoped session whose
draft is only that card and whose Save writes it back into the board. Close the session panel to keep
a run working in the background. Press `n` for a new conversation and `h` (from the draft focus) to reopen
an earlier one. A board task that links a vault note opens a session on that note even when the note is not
a workspace card; Save writes only the linked note and never the board task. The split panel pairs Crow's Markdown draft with the provider's real embedded terminal. Direct
apply is the default; **Review changes** waits for Apply. Only explicit `⌘S` writes the selected
Markdown file. Only that draft is editable; added references are read-only. Unsaved draft changes,
Undo, a pending Review and kept conflicts survive relaunch in a Crow-owned `agent-drafts/` sidecar
beside the terminal workspace. Relaunch starts no provider and writes nothing: the card shows an
unsaved indicator, `Ctrl+P` offers **Recover agent draft**, and `ctrl+d` discards it while keeping the
source Markdown. Saving still checks the captured revision and lock; a changed file blocks the save
and keeps both versions.

`Space j p` joins a prompt (`s` is **Write a spec**; custom prompts come from the folder in Crow
Settings). `Space j f` joins a file as read-only context. Joined items are snapshots and persist in
the workspace; remove one or clear the stack from the agent panel. Joins attach to the focused card,
including a task-scoped card on an open board. A joined prompt is inserted into the provider's composer,
where it remains editable and unsent until Return. A successful send consumes the inserted batch.
`Space a t` offers **Start and track** or **Prepare draft**, then an explicit **Text**, **Link** or **Full rendered text** payload and a project. The composed text is the joined prompts in order followed by the selected payload, with `{title}` expanded at composition time. Link lists the original source URL, source file, Obsidian location and resolved linked notes, each chosen explicitly; File remains absent. Preparing a draft prefixes the unsent T3 draft with the joins and consumes them only after the link opener accepts it; a one-shot **Restore joined prompts** action is then offered on that card. Starting a run sends the composed text through the supported CLI, consumes the joins with the confirmed tracking record, and records only the confirmed thread.

The persistent terminal session defaults to [Pi](https://github.com/earendil-works/pi) when no preference is set. Install Pi separately and use its `/login` and model selection to configure providers. Pi runs with your user permissions and does not provide its own permission sandbox. Set another CLI with `crow settings set --agent-provider codex|claude|opencode|pi`; the preference is stored in the terminal workspace and does not change existing sessions. If the configured CLI is missing, Crow reports the error and does not silently switch. Restart an existing `crow host` after updating Crow so it uses the new launcher.

The older isolated draft panel has a separate provider contract. Providers: Codex and OpenCode are supported when their CLIs are installed. Crow runs them inside a
generated outer `sandbox-exec` profile that denies reads of the original note and writes to the
original or reference files. Codex's inner sandbox is disabled because nested Seatbelt application
fails inside the outer profile; OpenCode uses `--standalone` so its server stays inside the sandbox.
Claude is shown unavailable until its CLI is installed and the adapter passes the same checks.
Provider availability and reasons appear in the explicit provider chooser. Set the default with
`crow settings set --agent-provider pi|codex|claude|opencode` (shown by `settings show`), the action
menu or the palette. A new session uses that default only when it is available; otherwise the
chooser shows the specific reason and starts nothing until you choose. From the draft focus, `p`
switches provider and `h` reopens an earlier conversation. A switch appends a new history record,
keeps the unsaved draft, Undo, Review and joins, and never rewrites the previous provider's
conversation identity; a card or task has at most one live provider process.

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

The 2026-12-11 Alfred capture slice brings `swift test` to 283 tests (0 failures) with disposable staging, attachment and workspace fixtures. It covers legacy request-id payloads, body/URL preservation, staged manifest validation, traversal/symlink rejection, multi-file all-or-nothing import, duplicate names, relaunch, filing and original-file preservation. `scripts/build-alfred-workflow.sh` validates the workflow plist and JXA entry points and updates the tracked `alfred/Crow Capture.alfredworkflow` archive; dry-run captures verified text, URL, Linkage and multi-file manifests. The workflow was not imported into live Alfred, `crow://` was not delivered to a running Crow, and native Inbox/attachment visuals remain unverified. See [ADR 011](docs/adr/011-alfred-capture-and-attachments.md) and [the feature spec](docs/specs/2026-12-11-alfred-capture.md).

The 2026-12-14 manual T3 handoff slice brings `swift test` to 305 tests (0 failures); `ManualT3Tests` now holds 22 behavior tests covering mode availability and guidance, CLI-versus-draft project eligibility, manual run identity and labels, duplicate suppression, failed and stale launches, unknown settlement, manual completion leaving rule runs active, reload/legacy decoding, the leader mode and completion rows, a real `ProcessT3CLIRunner` launch against a disposable script, and four later review regressions: a linked-note board task tracking the originating task while sending the note payload, identical task text shifting onto a recorded line without misattribution, clearable detached runs with a board-key parsing check, and session-only reporting when a confirmed launch cannot be persisted. `scripts/build-app.sh` produced `build/Crow.app`, and the UI-test bundle builds. A native UI run of the new start test connected but the leader popup did not appear (the app was reported disabled); the pre-existing `testLeaderSpaceMovesWorkspaceCardAndPreservesSource` failed identically in the same session, so native keyboard interaction remains blocked here. See [the feature spec](docs/specs/2026-12-14-manual-t3-handoff.md) and [ADR 012](docs/adr/012-manual-t3-handoff.md).

The Xcode app, compiled asset catalog and UI-test bundle build successfully. The UI suite now runs with ad-hoc signing (`CODE_SIGNING_ALLOWED=YES`, `CODE_SIGN_IDENTITY=-`); the unsigned runner hung before connecting on macOS 27. `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` executed 29 UI tests: 18 passed and one drag-and-drop test failed identically on the unmodified baseline commit. Passing tests cover explicit save, external-change draft protection, a second disk change during comparison, window-close decisions, palette opening/navigation, `⌘K` remaining Move Card Up (not the palette), `⌘⇧K` removal, Move Card Up, physical-key `⌘L` routing with the Move selected right menu command, Add Column, caret/draft restoration, dirty-draft navigation guard, Recent Board Locate/removal, standalone-view rename/removal, command search and keyboard filtering. The keyboard move sheet and filter clearing back to Backlog were exercised manually with temporary fixtures. Full and compact board windows were visually inspected against the handoff, including full and compact states with Increase Contrast and Reduce Transparency enabled and a focused state with Reduce Motion enabled; system settings were restored. With VoiceOver enabled, a temporary file was added via the native picker and an existing fixture was filtered, opened, edited and saved. A VoiceOver modifier-key conflict was corrected and rechecked. The user confirmed the initial image announcement was understandable; the later spoken card and control check instead reported Universal Control was not responding, and the user asked not to spend further time on VoiceOver.

### Obsidian Kanban boards

Add the root board Markdown to the workspace and open it as a Kanban board. Crow detects an enclosing Obsidian vault when possible; otherwise add its folder using **Vaults → Add vault…**. Add more vaults through the same menu; standalone Markdown files can be added separately with **Add files…**. Level-two headings become columns and top-level tasks become cards. Wiki links and embeds resolve against Markdown files in connected vaults without adding them to the workspace. A link first searches its originating vault, then all connected sources; ambiguous names require a path in the wiki link. Vaults are link sources, and only individually added Markdown files become aggregate workspace cards. Hidden folders and symbolic links are excluded; use **Vaults → Refresh vaults** after adding or renaming notes. Removing a vault does not delete its files. Use **Read / edit Markdown** to edit the source and explicitly save with the existing conflict protection. Return with the back button or a workspace view.

On an Obsidian board, moving a card with Command-Left / Command-H or Command-Right / Command-L writes the move to that board file immediately. The write checks the file revision and lock state. Cards are inserted at the top of the destination column.

On board screens, use Command–arrow keys or Command–H/J/K/L to move the selected card; vertical moves reorder it within its column. Command–Shift–P opens the Command Palette (`Command Palette…` in the File menu); Command–K still moves the selected card up. The palette also accepts Shift–Control–P when macOS or a remapper such as Karabiner-Elements swaps Command and Control. `scripts/build-app.sh` builds an optimized Release app.

The Command Palette searches commands, authorized Obsidian boards, sidebar views and the active board’s columns in one ranked list. It can create a zero-column board, focus or clear the active text filter, save a standalone board filter as a local view, add a column, jump to a column, and retrace board/view history. Standalone board filters last for the session; Recent Boards, standalone views and their board references persist in workspace JSON. Create New Board and Add Column only write after their normal checks; creating a board does not add it to aggregate workspace membership.

On an empty workspace, choose an existing Kanban Markdown file as the default board, or add Markdown files without choosing one. You can set or clear the default from a file card’s detail view. The default is a workspace preference; the Markdown file remains at its selected location.
