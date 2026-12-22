# Crow

Crow is a keyboard-first terminal app for local Markdown and Obsidian Kanban on macOS and Linux. The [terminal parity audit](docs/TERMINAL-PARITY.md) tracks terminal coverage and remaining limits; the retired native macOS app and native tests are recorded in the [retirement spec](docs/specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md).

For contributors and new sessions, start with [AGENTS.md](AGENTS.md), [architecture](docs/ARCHITECTURE.md), and the [feature spec and TDD workflow](docs/FEATURES.md). Architectural decisions are indexed in [docs/adr](docs/adr/README.md); use the [feature spec template](docs/specs/TEMPLATE.md) for new work.

## Terminal app

The terminal app lives in the Go module under `tui/` and is the sole maintained Crow front end. It uses Bubble Tea v2 for input and rendering, and Lip Gloss for **Aviary Flight Deck** styling: bright deterministic Kanban lane accents over quiet cards, icon/kind palette rows with compact paths, full-width search fields, and clear section/status hierarchy across Inbox, detail, Linkage, rules and sessions. Agent-aware cards add live status surfaces: blue for no/unknown activity, green for working, orange for needs input, red for errors and yellow for completion. Every selected card—regardless of agent status—uses the turquoise Night-on-Cyan highlight with `▶` and bold rows; status colors return when selection moves away. Explicit focus and status markers keep every screen readable without color. The design and verification contracts are [the Flight Deck spec](docs/specs/2026-12-21-terminal-aviary-flight-deck.md), [agent-status card backgrounds](docs/specs/2026-12-21-agent-status-card-backgrounds.md) and [obvious card selection](docs/specs/2026-12-21-obvious-card-selection-highlight.md). It uses the same Markdown files and the same product rules for cards, workflow placement, Obsidian Kanban boards, vault-authorized wiki links and guarded saves. The shared contract is [the terminal feature spec](docs/specs/2026-12-14-terminal-crow.md); the workspace and coordination decision is [ADR 013](docs/adr/013-terminal-workspace-and-coordination.md). The [Inbox-default amendment](docs/specs/2026-12-15-terminal-inbox-default-and-board-layout.md) and [ADR 022](docs/adr/022-terminal-inbox-default-and-aggregate-board-retirement.md) retire the fixed aggregate board from normal terminal navigation: the terminal opens in Inbox and uses standalone marked Kanban boards. Legacy workspace records, saved filters and headless filing remain compatible but the fixed workflow board is no longer a public destination.

Requires Go 1.26 or newer. Build and run from the repository root:

```sh
cd tui
mkdir -p ../build
go build -o ../build/crow-terminal ./cmd/crow
../build/crow-terminal /path/to/note.md /path/to/vault-folder /path/to/board.md
```

A Markdown file argument joins the terminal workspace as a note membership and remains reachable through `Ctrl+P` discovery and note detail; the terminal does not show the retired fixed aggregate board. A folder argument authorizes an Obsidian vault for link discovery; it does not add every note as a card. A Markdown file carrying the `kanban-plugin: board` or `basic` front matter marker opens explicitly as an Obsidian Kanban board. With no arguments the last terminal workspace is restored at `~/Library/Application Support/CrowTerminal/workspace.json` on macOS, or `$XDG_STATE_HOME/crow/workspace.json` (`~/.local/state/crow/workspace.json` by default) on Linux. The terminal starts in Inbox unless an explicit marked board or a resumable `currentBoardPath` applies. `CROW_WORKSPACE_PATH` overrides that path, which is useful for disposable fixtures. The terminal schema is deliberately separate; pointing it at a legacy native workspace JSON is refused visibly and the file is left untouched.

### Installing and starting

Build once, then run the binary from a stable path. The TUI and the headless commands share one terminal workspace, so a capture made while the TUI is closed appears in Inbox on the next launch (or automatically while it is open):

```sh
mkdir -p build ~/bin
(cd tui && go build -trimpath -o ../build/crow-terminal ./cmd/crow)
cp build/crow-terminal ~/bin/crow
~/bin/crow                    # restore the terminal workspace
~/bin/crow note.md vault/     # start with explicit paths
```

Install OS routing only after the CLI works from a terminal. On Linux:

```sh
CROW_CLI="$HOME/bin/crow" scripts/install-linux-desktop.sh --install
```

This writes the per-user desktop entry and selects it for both schemes with `xdg-mime`. Without `CROW_CLI` the installer uses `build/crow-terminal`, then `build/crow`, then `crow` on PATH. Desktop dispatch comes from the desktop environment; a headless machine still uses the CLI directly.

The macOS URL handler installer, Linkage menu-bar/global-hotkey agent, launch-at-login item and bundled bookmark resolver were removed in the Go-only cleanup. Crow no longer installs a macOS `crow://`/`linkage://` handler or registers global hotkeys. Use the portable CLI directly (`crow capture`, `crow handle-url`, `crow link ...`), configure Alfred with `CROW_CAPTURE_CLI`, or point a third-party URL handler/resolver at the portable CLI; already-installed old apps are not deleted. See the [retirement spec](docs/specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md).

### Startup and migration order

Use a disposable copy first. A legacy native workspace from the retired macOS app is a migration source, not live terminal state.

1. Copy the legacy state; do not point the terminal app at the live file:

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

The destination defaults to Crow Terminal's workspace. Migration refuses to replace an existing workspace unless you explicitly use `--force`, which only permits an existing terminal workspace. The original remains readable as a migration source. Migration preserves legacy saved-filter records for compatibility and restores standalone board views and recent boards. Use `b` in Inbox to jump to a Kanban board. `Ctrl+P` searches recent boards, commands, and standalone board views (authorized notes appear once you type a query), edits a standalone board view in place, or creates a new board or column. On an Inbox or standalone board, `Space f o` explicitly opens a marked board and `Space f a` adds a Markdown file. `Space u r` opens rules from the Inbox leader; `Space r` reveals the source on a board task.

### Terminal keys

| Input | Action |
| --- | --- |
| Arrow keys or `h` `j` `k` `l` | Move focus between cards and columns |
| `Tab` / `Shift+Tab` | Next / previous column |
| `Enter` | Open the focused card or board card; reconnect that card's existing live agent session when one is active |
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

A compact labelled **Active** strip sits directly beneath the title on every Crow screen (including Inbox, boards, detail, dialogs and split/full-screen sessions). The selected standalone board's `Do` and `In Progress` columns (case-insensitive, trimmed, including duplicate headings) supply the ordered tabs for cards whose uniquely linked note has one live, non-interrupted persistent host agent session; repeated links deduplicate and identical titles stay distinct by canonical note identity. Unlinked/missing/ambiguous/interrupted/exited cards are excluded with reasons in the **Active tabs…** list (also in the Command Palette), never auto-started. The applied board remains selected while navigating to Inbox/detail/dialogs/sessions; opening another board replaces the source. Tabs show `1:`–`9:` shortcuts for the first nine; extra tabs remain reachable by cycling and the list. **Shift+Command+[** / **]** cycle (wrapping; from a non-tab screen left selects last/right first), **Shift+Command+1…9** jump, and clicking a tab or entering from the list attaches to that exact live session without starting, resetting or stopping a provider or losing pane focus/buffers. Configurable alternatives in `keybindings.json` (`previousTab`, `nextTab`, `tabList`; defaults `ctrl+alt+p`/`ctrl+alt+n`/`ctrl+alt+a`) make every session reachable on Linux and terminals that intercept or cannot transmit Command/Super chords; physical terminal/multiplexer delivery of Super chords is not universal. Dirty/conflict and modal guards block or defer switches, stale/disconnected host or board state marks the strip unavailable until an authoritative refresh recovers, and the strip consumes one top row (session PTY sizes/cursor and mouse coordinates account for it). See [the active tabs spec](docs/specs/2026-12-23-active-agent-session-tabs.md).

### Persistent Neovim, agent splits and Inbox notes

The terminal app hosts real Neovim and agent CLI PTYs in a detached background process (`crow host serve`). Press `Space` twice on a standalone board card to open its note in Neovim full-screen. A plain board card is first converted to a Markdown note beside the board (`title`, `description`, `origin`, tags, dates and other `Key: value` metadata in valid YAML front matter; collisions get ` 2`, ` 3` … names) and the task becomes a wiki link while preserving checkbox state and unrelated board content. Linked notes missing or ambiguous in authorized vaults produce a recoverable error and are never created or overwritten.

Press `Space Shift+A` to open Neovim and the selected agent CLI side by side. When a selected board or workspace card already has exactly one live, non-interrupted attached agent session (including one waiting for input), pressing `Enter` queries the existing live session host (never trusting a cached snapshot as proof of liveness) and reconnects to that same split without starting a duplicate, preserving pane focus and draft state. Cards without a live session keep the normal card detail behavior; unavailable host state or interrupted/ambiguous session state shows an actionable notice instead of attaching a different session, and `Enter` inside prompts/modals keeps its existing action. The agent runs in the note's project folder resolved through the machine-local, human-editable `project-folders.json` beside the workspace JSON (`CROW_PROJECT_FOLDERS_PATH` overrides; schema `{"projects":{"Project":"/absolute/folder"}}`). A missing mapping prompts for that project's folder and saves it locally; an invalid configured folder is an error and never silently uses another folder. With no project front matter the note's folder is used. Every provider receives the note path and embedded `crow-board` skill as initial context; board launches also include the originating card and column. Provider permission defaults are not broadened by Crow.

On a standalone board, `Space n a` or **Command Palette → New agent session** asks for a title, creates a collision-free supporting note beside the board and an unchecked wiki-linked card at the top of the exact destination column, then opens the split. The note starts with `agent_status: input_required`, launch board/card/column/session fields and timestamps. Agents actively set `agent_status` to `input_required`, `working`, `done` or `error` with `agent_status_detail`; this is deliberately separate from aggregate workflow `status`, board position, checkbox state and OSC process activity. Use `crow card create --board <path> --column <1-based> --title <title> [--json]` for the same guarded creation headlessly, and `crow card status --status <state> [--note <path>] [--detail <text>] [--json]` for lifecycle updates. Agent sessions supply `CROW_CARD_NOTE`, `CROW_CARD_KEY`, `CROW_BOARD_PATH`, `CROW_COLUMN_KEY`, `CROW_BOARD_COLUMN`, `CROW_SESSION_KEY`, `CROW_WORKSPACE_PATH`, `CROW_SESSION_ROOT` and `CROW_CLI_PATH`; the skill is also checked in at [`.agents/skills/crow-board/SKILL.md`](.agents/skills/crow-board/SKILL.md). Creation preserves external edits and rolls back only a new unchanged note on board-save failure. Status writes preserve unrelated YAML/body/line endings and refuse locks, retained drafts, modified/conflicted Neovim buffers and concurrent edits. See [the feature spec](docs/specs/2026-12-18-agent-board-skills.md) and [ADR 030](docs/adr/030-agent-board-skill-and-lifecycle.md).

For the in-progress conversational flow, **Leader → New → Card with agent** (`Space n w`) or **Command Palette → New card with agent** opens a request composer without requiring a selected card. The provider starts in the board folder and is instructed to name and create a linked card and note, then associate the same conversation. The initial request is retained in Crow's private session state. `crow card complete --result <text> [--verification <text>] [--limitations <text>]` explicitly records completed implementation and moves its uniquely linked card to a unique existing Done column; it does not infer completion from an idle agent. Missing/ambiguous destinations, locks and unsafe line-keyed board state fail closed. The flow has fake-provider PTY coverage; actual-provider interpretation, project-folder selection, uncertain-operation reconciliation and optional Jira `twg` use remain unverified or incomplete. See [the intake spec](docs/specs/2026-12-21-agent-led-card-session-intake.md).

For end-to-end card orchestration, `crow card move --to <existing-heading> [--note PATH] [--board PATH] [--expected SHA256] [--json]` performs guarded movement between unique existing columns (for example Spec to Do) with idempotent already-in-destination behavior, preserving task details and line endings. Optional note front matter keys `orchestrator`, `implementer` and `verifier` map to `{harness, provider, model}` and take precedence over `roles.json` beside the workspace (or `CROW_ROLES_PATH`, also reported by `crow settings show`), then shipped defaults (Codex `openai-codex`/`gpt-6.1-terra` for orchestrator/verifier; OpenCode `opencode-go`/`deepseek-v4.1-flash` for implementer). `crow card roles --note PATH --json` reports resolved identities and provenance; invalid/incomplete mappings or unavailable capabilities fail closed with no silent substitution. Example `roles.json` (the file also accepts only the roles you want to override; missing roles use shipped defaults):

```json
{
  "version": 1,
  "roles": {
    "orchestrator": {"harness": "codex", "provider": "openai-codex", "model": "gpt-6.1-terra"},
    "verifier": {"harness": "codex", "provider": "openai-codex", "model": "gpt-6.1-terra"},
    "implementer": {"harness": "opencode", "provider": "opencode-go", "model": "deepseek-v4.1-flash"}
  }
}
```

```yaml
# Optional per-card front matter override; present keys must be complete.
verifier:
  harness: codex
  provider: openai-codex
  model: gpt-6.1-terra
```

`crow orchestration adapters --json` advertises harness capabilities, and `crow orchestration run create|bind|show|list|phase|evidence|start|status|output|cancel|resume|reconcile|merge|no-merge` persists private recoverable run records (role snapshot, worktree/branch/bound commit, durable thread state, accepted evidence, merge state). Separate CLI processes share durable harness lifecycle state under the session root: `status`/`output` inspect running or completed results, `cancel` requests termination and reports success only after the worker confirms the process group is gone (returning an error and marking `uncertain` instead of signalling unverified persisted process ids if the worker is dead or unresponsive), and `resume` refreshes the adapter's actual status before deciding whether a live thread already exists before launching again where supported. Merging requires a bound immutable run target plus accepted verifier evidence for that bound commit; caller merge arguments cannot retarget the repository, branch or commit. The merge runs only against clean local `main` without push, force or reset. Uncertain starts/merges require reconciliation rather than duplicate launches or replays. Actual authenticated harness executions were not yet exercised; see [the feature spec](docs/specs/2026-12-22-board-orchestration.md) and [ADR 035](docs/adr/035-board-orchestration-roles-and-merge.md).

Full-screen Neovim and the editor/agent split preserve the emulator's SGR foreground/background/attributes, background-painted cells, safe hyperlinks and hardware cursor shape/visibility (including resize and reconnect); mouse click/drag/release/wheel events are forwarded to a pane whose child enabled mouse reporting, and bracketed paste follows the focused child's mode. See [the terminal session fidelity spec](docs/specs/2026-12-17-terminal-session-fidelity.md) and [ADR 028](docs/adr/028-terminal-session-rendering-fidelity.md).

To apply a changed default provider to an existing card, press `Ctrl+B` to return to the board and open the card's actions with `m`. **Restart agent with default provider** stops that card's agent and starts a conversation with the provider shown in the action. Crow keeps Neovim open and stores the previous conversation in session history. The regular `Ctrl+N` reset keeps the session's current provider.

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

For Alfred, import the checked-in [Crow Capture workflow](<alfred/Crow Capture.alfredworkflow>) and set its **Crow terminal executable** configuration (`CROW_CAPTURE_CLI`) to the absolute path of `build/crow-terminal`. That sends captures directly to the terminal Inbox through the portable CLI without needing a URL registration. See the [workflow source notes](alfred/CrowCapture/README.md). For OS-level `crow://` and `linkage://` links, the [Linux desktop entry](scripts/install-linux-desktop.sh) remains available; on macOS the URL handler and Linkage menu-bar/global-hotkey agent were removed, so use `crow handle-url`/`crow link` directly or a third-party handler. Imported Linkage hotkey preferences remain visible in `crow link prefs` and migration, but Crow no longer registers menu-bar or global hotkeys. See [ADR 014](docs/adr/014-terminal-ingress-and-migration.md), [ADR 015](docs/adr/015-portable-linkage-actions-and-adapters.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md); the [Linkage evidence](docs/handoffs/2026-12-14-terminal-linkage-platform-evidence.md) and [packaging handoff](docs/handoffs/2026-12-15-terminal-packaging-acceptance-evidence.md) are historical records.

### Automation and T3

Board rules use `column: 'board:/path/to/Board.md'` and `columnName: Backlog`. Crow follows the unique heading when cards or lines above it change. Older numeric selectors that already record a heading also follow its name. Use `Space u b` to review bindings that need a unique heading assigned. See the [column binding spec](docs/specs/2026-12-18-automation-column-names.md).

Use `settings show` on the Crow CLI to see the scripts folder, project catalog, CLI path, default agent provider and roles config path. `Space u s` shows automation status, `Space u r` lists every configured rule with its exact source revisions, `e` opens the plaintext `rules.yaml` in `$VISUAL`/`$EDITOR`, and `Enter`/`s` opens the selected script in an in-app split editor beside an interactive terminal; `ctrl+t` starts the shell explicitly (it gets no Crow-supplied command and runs in the scripts folder), `ctrl+s` saves through the revision-checked path, and `ctrl+\` closes the split and stops the shell. On the rules screen, `t` enables or disables the selected rule, `J`/`K` move it one position, and `c` assigns it to Inbox, a workspace column or a known board column; each change is confirmed and requires the exact reviewed rules revision. A missing script inside the automation folder can be created from the split editor with `ctrl+s`. `Space u a` asks you to acknowledge the current rules and scripts before they can run, and `Space u b` reviews stale board-column rule selectors after a heading shift so you can rebind one explicitly; the same review is in the full action menu and the palette. Rules use an isolated external draft; script edits stay in memory until saved, never overwrite a changed source, never acknowledge themselves and never dispatch; a saved revision pauses affected rules until `Space u a`. Typing in the shell is your own input and does not run the configured script. Committed Inbox arrivals and filings can trigger configured rules. The full action menu (`m`) exposes applicable automation reruns and completion.

`Space a t` opens T3 Code choices. Choose `s` to start and track a run or `d` to prepare an unsent draft, then choose **Text**, **Link** or **Full rendered text** and a configured project. Link opens an ordered chooser over the original source URL, the source file, the Obsidian location and resolved linked notes. File is not offered because T3 has no attachment ingress. `Space a t r` refreshes thread status. Active runs block moving their card. Marking a run complete stops Crow's tracking while the thread continues. Pending joins prefix the chosen payload in order and are consumed only by an accepted start or draft delivery. See the [terminal parity audit](docs/TERMINAL-PARITY.md) for pending events, provider sessions and verification limits.

To add a T3 Code destination, add a catalog entry to `~/Library/Application Support/Crow/t3-projects.json` on macOS (or `~/.config/crow/t3-projects.json` on Linux, or set `CROW_T3_PROJECTS_PATH`):

```json
[
  {"id": "crow", "title": "crow", "repository": "rymawby/crow", "path": "/Users/you/Projects/crow", "provider": "codex", "model": "gpt-6.1-terra"},
  {"id": "local", "title": "Local only", "repository": null, "path": "/Users/you/Projects/local"}
]
```

The **Prepare draft** link uses optional `owner/name` repository identity. **Start and track** and automation Build rules target T3's supported CLI (`t3 thread start --json` and `t3 thread show --json`) with a catalog `path` or real T3 project id; `provider` and `model` are optional defaults. A catalog entry without a repository can still be started from the CLI, but cannot be a draft target. Front matter can override project, provider and model per card. When no provider accompanies an explicit model, Crow uses T3's default. File attachments are not offered because T3 prompt links have no attachment parameter. Crow's `crow://add-card` URL is for Inbox capture, not a T3 attachment ingress.

### Editing, locks and limits

Editing writes the card to an isolated draft under `drafts/` beside the terminal workspace JSON, then runs the editor with the note path as one argv argument (never through a shell). Leaving the editor attempts a guarded save. The terminal compares a SHA-256 content revision while holding an advisory `flock` in the system temporary directory, preserves the existing file permissions and line-ending convention, and atomically replaces the target. If the disk changed, both the disk file and the draft are kept; the draft is recorded in workspace JSON so it survives restart and appears in the palette. Legacy workspace moves change placement only and remain compatible with headless filing. Board moves, edits, captures and removals rewrite only the owning board file and preserve its other lines, duplicate headings, nested detail lines and `%% kanban:settings` block. Removing a membership or a board card never deletes a linked note.

`CROW_LOCK_FIXTURE` points at a development-only JSON lock array. Locked cards remain readable but cannot be edited or moved; this is not a production lease integration. External editors and other programs that ignore Crow's advisory lock cannot be excluded from writing. Crow still refuses to overwrite a file whose revision changed before the guarded save, but a writer that changes the file between that check and the atomic rename can win; keep the draft and reconcile if that happens. Source saves and workspace saves both coordinate with other terminal instances. A stale workspace save is rejected. Restart to load the latest workspace before retrying the change. The terminal stores plain paths rather than macOS security-scoped bookmarks and relies on filesystem permissions. Files over 5 MB are not loaded for editing. A background poll (1 s, or 3 s above 100 sources) baselines at launch, debounces bursts and refreshes authorized notes and opened/member boards without `r`; external changes become unambiguous Added/Removed/Edited automation events, while duplicate titles, ambiguous task renames or replacements are suppressed with a visible notice. A board rule whose heading is missing or duplicated pauses and is reviewed and explicitly rebound with `Space u b` after exact rules and board revision checks; the rebind writes only that rule's selector and heading, runs nothing and does not enable an unacknowledged workspace. Crow uses polling to detect changes. See [the observation handoff](docs/handoffs/2026-12-14-terminal-observation-evidence.md) and [the binding rebind handoff](docs/handoffs/2026-12-14-terminal-binding-rebind-evidence.md) for the exact limits.

The terminal uses textual focus and status cues and supports `NO_COLOR`. The [parity audit](docs/TERMINAL-PARITY.md) tracks remaining workflows, including provider sessions, the visual automation rule surface and live macOS/Linux installation checks. Linkage actions and platform adapters are implemented; their unverified live registration, permission and bookmark paths are listed in the [Linkage evidence](docs/handoffs/2026-12-14-terminal-linkage-platform-evidence.md).

### Terminal verification

`cd tui && go test ./... -count=1`, `go test -race ./... -count=1` and `go vet ./...` exercise the terminal Go implementation. The audit records the environments and interactive workflows verified independently.

Independent PTY runs of the macOS ARM64 and Linux ARM64 binaries covered normal and 32×14 terminals, focused reading, workspace moves and restart persistence, external-editor save and conflict retention, and moves between duplicate headings in a CRLF Obsidian board. The tests verified that workspace moves preserved the source note and that board moves preserved nested tasks and settings. Linux AMD64 passed the same PTY smoke test under Docker emulation. Board card transfer fixtures at 120×30 and 32×14 additionally covered Move to Inbox with structured task round-trip through Inbox-to-board and direct Move to board into duplicate columns, with unchanged linked notes and an empty final journal. See the terminal spec and [board transfer evidence](docs/specs/2026-12-16-board-card-transfers.md) for remaining limits, including ambiguous records requiring explicit review, and Obsidian plugin round-trip verification.

## Compatibility, platform adapters and migration

The native Swift/AppKit app, Swift package, Xcode project, native tests, native build script and app-only design handoff were retired on 2026-12-18. The remaining Swift/AppKit URL handler, Linkage menu-bar/global-hotkey agent, launch-at-login item and bundled bookmark resolver, their installer scripts, and macOS app-bundle packaging tests were then removed as well; see the [retirement spec](docs/specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md). Historical native feature specs and handoffs remain as records of past evidence, not active build or installation instructions.

Copied legacy workspace JSON and Linkage preferences remain explicit read-only import sources through `crow migrate-native` and `crow link import`; the terminal workspace schema stays separate and never rewrites legacy files. Go fixture and interop tests for legacy workspace shapes, Linkage imports, capture staging, duplicate headings, revisions and locks remain in `tui/`.

The maintained adapters are Go-only: the Linux desktop entry/installer, the Alfred workflow through `CROW_CAPTURE_CLI`, the portable `crow` TUI/CLI on macOS and Linux, and the explicit `CROW_BOOKMARK_RESOLVER` hook for a user-supplied external bookmark resolver. No macOS app-bundle handler, menu-bar agent, global hotkey/login-item installer or bundled bookmark resolver ships with Crow, and no installed app is removed automatically. Live Linux desktop dispatch, real Alfred import, third-party macOS handler registration and external bookmark resolution keep their documented verification limits in [the packaging handoff](docs/handoffs/2026-12-15-terminal-packaging-acceptance-evidence.md) and [the Linkage evidence](docs/handoffs/2026-12-14-terminal-linkage-platform-evidence.md); the macOS bundle checks recorded there are historical.
