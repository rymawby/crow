# Feature: Neovim editing, persistent agent sessions and Inbox notes

Status: implemented with scoped verification on macOS ARM64 (Linux and live provider turns remain unverified)

Date: 2026-12-17

Related: [Product brief](../../../SPEC.md), [terminal Crow](2026-12-14-terminal-crow.md),
[embedded Neovim split](2026-12-16-embedded-nvim-agent-split.md),
[board agent cues](2026-12-16-board-agent-cues.md),
[Inbox transfers](2026-12-15-inbox-kanban-transfers.md),
[ADR 027](../adr/027-persistent-session-host-and-inbox-notes.md).

## Problem and outcome

A card's Markdown note is the shared work product for direct editing and agent-assisted work.
Neovim and a supported agent CLI must be real interactive processes in Crow's terminal UI, and
they must survive board navigation, closing Crow and reopening Crow. New Inbox captures become
portable Markdown notes immediately, and moving a Crow-owned Inbox note to a board moves the file
while keeping every reference consistent.

## Inventory performed before implementation

- **Card kinds:** standalone Obsidian Kanban cards (`markdown.Board`, top-level task lines with
  optional indented details) and explicitly selected Markdown note memberships (`workspace.File`;
  the fixed aggregate board is retired from normal navigation but retained for compatibility).
  Inbox items are captures; an item may link a Crow-owned note or an existing authorized vault
  note.
- **Leader bindings:** `Space` opens the context-filtered leader. Existing direct keys (`e`, `m`,
  `i`, `b`, `/`, `ctrl+p`, `ctrl+l`) remain. `Space Space` is added for editing the selected card's
  note in Neovim; `Space Shift+A` remains the agent-session entry point (host-backed by default).
- **Agent providers:** Codex and OpenCode are supported when installed; Claude remains reported
  unavailable until its adapter is verified. The new host does not force `approval_policy="never"`,
  `--auto` or nested-sandbox bypass flags, so each provider keeps its own permission controls.
  The legacy isolated-draft adapter remains available for existing tests/injected starters.
- **Operating systems:** macOS ARM64 is exercised interactively; code is portable Go with Unix
  domain sockets and PTYs for macOS/Linux.
- **Inbox sources:** `crow://add-card`, CLI `crow capture`, Alfred staged captures and the TUI
  `n` composer all share `internal/ingress`. Every new capture now creates a Crow-owned Markdown
  note in the configured folder (default beside the workspace in `Inbox/`, overridable with
  `CROW_INBOX_FOLDER` or the workspace capture folder).
- **Storage:** `crow.terminal.workspace.v1` JSON beside source Markdown. Session host metadata lives
  in a separate `sessions/state.json` beside the workspace; the host socket is in the system temp
  directory to respect Unix socket path limits.
- **Obsidian links:** vault indexing skips hidden directories and symlinks and resolves wiki links
  with originating-vault precedence. Note moves now scan authorized vaults for wiki links/embeds
  and Markdown links, preserving aliases, fragments and link style.

## Scope and constraints

- In scope: persistent session host; full-screen Neovim from double leader; Neovim + agent split;
  pane focus/resize; reset editor/agent/both; per-card activity cues; project folder mapping;
  unlinked board card conversion; immediate Inbox notes; move/copy/collision/merge/link rewrite;
  concurrent unsaved Neovim/agent conflict preservation.
- Out of scope: mouse support in panes, ANSI colour fidelity inside Crow's rendered terminals
  (**superseded for persistent session panes by the
  [terminal session fidelity amendment](2026-12-17-terminal-session-fidelity.md)**; the legacy
  isolated-draft panel keeps its previous rendering), production lock provider, live Obsidian
  plugin round trip, Claude adapter verification.
- Compatibility: existing workspace JSON decodes with empty new fields. Existing Inbox records
  without a note remain readable; the first successful retry/filing creates/links a note.
  Existing legacy agent draft tests continue to use an injected starter path.

## Design decisions

### Session host and lifetimes

`internal/sessions` runs a small Crow-managed background host (`crow host serve`) owning real
PTY processes through `internal/agents`. The TUI is a client over a newline-delimited JSON Unix
socket. Requests: snapshot, open editor, open agent, focus, set mode, input, resize, reset,
resume history, resolve conflict, shutdown. Closing the TUI disconnects only; the detached host
keeps processes alive. Reopening Crow reconnects and restores live panes and last focus. If the
host/machine died, startup marks persisted running sessions **interrupted**, preserves saved files
and history, and requires an explicit fresh start; no unsaved state is claimed.

Sessions are keyed by canonical note path (`note:<canonical path>`); the card identity is stored
alongside for display and per-card cues. A board conversion creates the note before starting a
session, so refreshes and line shifts cannot attach the session to another card. One agent and
one editor process exist per note key.

Neovim runs with the user's normal configuration and `--listen <short temp socket>` on the real
note path. It is full-screen or one pane of the split. The agent CLI runs in the resolved working
folder with the note's full path in `CROW_CARD_NOTE` and as an initial context prompt when the
working folder differs from the note folder. Split dimensions are sent from the TUI; both PTYs are
resized. Input goes only to the focused pane.

Default keys (configurable in `keybindings.json` beside the workspace JSON or
`CROW_KEYBINDINGS_PATH`): leader `space`, edit card `leader leader` (`space space`), agent entry
`space A`, pane switch `ctrl+g`, return to board while sessions keep running `ctrl+b`, return to
split from full-screen editor `ctrl+o`, reset editor immediately `ctrl+r`, reset agent with
history retention `ctrl+n`, combined reset `ctrl+shift+r`, session history `ctrl+t`. Escape and
normal editing keys go to the focused pane.

Provider activity is parsed only from reliable OSC 7501 state reports emitted by Codex/OpenCode
(`state=working|idle|blocked|clear|error`). Without a report a live session shows neutral active,
never a guessed spinner. `working` shows an animated spinner; `idle` after work is completed;
idle before work/blocked/clear is waiting for input; error/nonzero exit is error. Status is stored
per session key and never shared across cards.

Reset editor kills and restarts Neovim immediately on the same note with no confirmation. Reset
agent appends the stopped conversation to history (provider, conversation id when known, time
window, captured raw transcript path) and starts a new conversation; history is accessible in the
TUI (`ctrl+t`) and via host API. Codex conversations are discovered from rollout files and resumed
with `codex resume <id>`; OpenCode uses Crow-generated `--session` ids and resumes by id; providers
whose id cannot be captured keep only the transcript and are labelled transcript-only, never
claimed resumable.

### Concurrent edits

The host observes the note's content revision while Neovim is live. When the disk changes it asks
the running Neovim (`nvim --server ... --remote-expr`) for the buffer text and modified state. If
disk equals the buffer it is Neovim's own save and the baseline advances. If Neovim is unmodified
the baseline advances and Neovim is asked to check the file. If Neovim has unsaved edits and disk
differs, the host writes both the disk version and the Neovim buffer to Crow's conflict snapshots
under `sessions/conflicts/`, keeps the disk file untouched and presents both versions. The user
chooses keep editor, keep disk, or keep both; nothing silently overwrites either side.

### Project folders

Front matter `project` resolves through a machine-local human-editable JSON file beside the
workspace (`project-folders.json`, or `CROW_PROJECT_FOLDERS_PATH`). Schema:
`{"projects":{"Project Name":"/absolute/folder"}}`; a flat `{name: folder}` file is also accepted
on read. Missing mapping prompts for that project's folder and saves it; a mapping that is invalid
or missing on disk is a recoverable error and never falls back to another folder. No project uses
the note's folder.

### Board conversion and front matter

A plain board card becomes a note beside the board. The filename uses `cardcreation.SafeFilename`
plus the first free ` 2`, ` 3` suffix; the original title is retained in frontmatter. Front matter
mapping for board cards: `title` (original text), `description` (full indented detail text),
`origin` (an `Origin:` detail line if present, otherwise `board`), `tags` (hashtags and any
`tags:` metadata), `status` from checkbox only if explicitly present as metadata is preserved,
`checked` boolean, `date`/`created` when present in details, and every other `Key: value` detail
line as its own key (unrecognized keys kept). Values are emitted through YAML nodes so quoting and
types remain valid. Body repeats title/description in readable Markdown. The board task block is
replaced with `[[Note name]]` preserving the original bullet/checkbox prefix, position, line
endings and all unrelated board content. If board save fails, the newly created note is removed
and the card is left unchanged.

Inbox capture front matter preserves `title`, `origin`, `source_url`, `link`, structured
`linkage`, `tags` (body hashtags), `captured` timestamp, `request_id`, `attachments` (name, path,
size, image flag) and `task_source` when present. The readable body is the existing capture
backing text. If note creation fails, the Inbox item is still committed with a visible error and
retry; retrying reuses the same Inbox item/request and never duplicates it.

### Inbox note ownership, moves, copies and collisions

Captures create Crow-owned notes (`noteKind: "crow"`). An Inbox action can link an existing
authorized vault note instead (`noteKind: "existing"`), editing it in place. Moving a Crow-owned
note to a board moves it into that board's folder and links the board task to it; moving an
existing note leaves the file where it is. Copying either kind inserts the task only and leaves
the original note, so every copy points at the same note.

If the destination filename exists when moving a Crow-owned note, the user chooses Replace,
Merge, Create new, or cancels. Merge combines frontmatter and prompts for every differing value
for the same key; body order is existing body, Markdown horizontal rule (`---`), incoming body.
Cancel changes nothing.

### Referenced link rewrite transaction

The move scans every configured vault root recursively for Markdown files (skipping hidden
directories and symlinks per vault policy). Supported forms: `[[name]]`, `[[name|alias]]`,
`[[name#fragment]]`, embeds, path-qualified wiki targets without `.md`, and Markdown links
`[text](path.md)`, `()>`, and percent-encoded paths resolving to the old file. Only references
resolving to the exact old note path are changed; `.md` extension, aliases, fragments, embeds and
link style are preserved. An unreadable vault root/file stops the move before any change and
explains what needs attention; inaccessible vaults are not silently skipped.

The transaction writes a durable plan into the Inbox pending transfer before touching files:
source/destination content and revisions, and planned link file before/after revisions. It
writes the destination first, then updates each link file by re-reading fresh content and applying
the replacement on top of the current text with a revision-checked save. If Obsidian already
updated a link it is recognized as satisfied and not duplicated. The board is saved with its
reviewed revision; then the source note is removed and workspace state is finalized. Any failure
rolls back destination, already-updated links and board (or records a recoverable partial failure
in the pending journal while preserving both originals). Interrupted transfers are reconciled on
retry/relaunch; committed board revisions finish linking/recovery without duplicating tasks.

## Test plan

- Failing behavior tests first for every package: session host ops/lifetimes/projects/keys,
  token/OSC status/conflict/reset/history; UI double leader, conversion, split focus/resize,
  reconnect/interruption, project prompt; capture notes/metadata/retry/ownership; filing
  collision replace/merge/new/cancel, move vs copy, link rewrite, concurrent edit detection and
  injected failures; real PTY tests with real Neovim and a fake/real agent CLI in temporary
  vaults/workspaces.
- Isolated fixtures only: `t.TempDir`, `CROW_WORKSPACE_PATH`, `CROW_PROJECT_FOLDERS_PATH`,
  `CROW_KEYBINDINGS_PATH`, `CROW_SESSION_ROOT`; no real notes.
- Manual/PTY verification of compiled `crow` binary: double Space opens real Neovim full-screen on
  a disposable note, edits save, split shows real Neovim + agent fixture, focus/resize, detach and
  relaunch reconnect, resets, conflict with real Neovim, Inbox capture/move/collision/merge.

## Concrete metadata mapping (documented against actual source formats)

### Board card -> note front matter

| Source field | Front matter / body mapping |
| --- | --- |
| Task text | `title` (exact trimmed text; body `# <title>`) |
| Indented detail lines | `description` (full joined detail text, preserved in body) |
| `Origin: value` detail line | `origin` (lowercase); if absent, `origin: board` |
| `tags: [a, b]`, `tags: a, b` or hashtags in text/details | `tags` list (deduplicated case-insensitively) |
| `date:` / `created:` / `updated:` / `due:` lines | matching lowercase key with string value |
| `project:` / `status:` / `source:` / `source_url:` / `url:` lines | matching canonical lowercase key (`url` -> `source_url`) |
| Any other `Key: value` detail line | same key preserved verbatim in front matter (unknown/unrecognized keys retained) |
| Checkbox state | preserved in the board task prefix (`- [ ]`/`- [x]`/`*`) before `[[Note]]`; not copied as status |
| Card position / detail block | task block replaced at same source line with `[[Note name]]`; unrelated lines/settings unchanged |

### Inbox capture -> note front matter

`title`, `origin`, `source_url`, `link` (raw Linkage URL), `linkage` (`pluginID`, `payload` map), `tags` (body/title hashtags), `captured` (RFC 3339 UTC), `request_id`, `attachments` (`name`, `path`, `byteCount`, `isImage`), `task_source` (`prefix`, `checked`, `title`, `firstLineEnding`, `details`) and `note_kind` are emitted through YAML nodes; the body is the existing readable backing text. All string-like values are typed `!!str` and quoted when needed for valid YAML, so titles like `001` or values containing `: ` do not change type or split.

## Verification evidence (observed 2026-12-17, macOS ARM64, nvim 0.12.5, codex-cli 0.178.0, opencode v2.4.4)

Red-first evidence before implementation was observed as failing/undefined test builds for the new behavior tests (for example `Capture` had no `NoteContent`, `sessions` had no host API, `filing` had no `ConvertBoardCard`/`ToBoardWithOptions`/`NoteCollisionError`, UI had no collision/session handlers); concrete assertion-level failures were then used during implementation for the multi-prompt merge diff, stale conversion rollback, concurrent Obsidian rewrite, injected workspace failure, and real-Neovim conflict query. No red/green evidence is claimed for assertions not actually run.

Commands observed green after implementation:

```text
cd tui
gofmt -l .                         # no output
go vet ./...                       # pass
go test ./... -count=1             # all packages pass
go test ./internal/sessions ./internal/projects ./internal/ui ./internal/filing ./internal/ingress ./internal/cli -count=1
go test ./cmd/crow -run 'TestDoubleLeaderRealNeovim|TestPersistentSplitAgentActivity' -count=1 -v
```

Real-PTY and real-editor coverage (temporary vaults/workspaces only):

- `cmd/crow/sessions_pty_test.go` builds the real `crow` binary and drives it from PTYs. `TestDoubleLeaderRealNeovimEditSaveAndQuitReturnsToBoardInARealPTY` converts an unlinked `- [x] Plan the launch` board card, verifies front matter (`title`, `description`, `origin`), real Neovim editing/save, automatic return to the board on quit, and linked-note bytes.
- `TestPersistentSplitAgentActivityHistoryAndConflictInARealPTY` uses real Neovim plus a PATH-installed fake Codex CLI in a disposable vault/project folder. It verifies configurable `ctrl+y` pane switching, external project folder and note path context, waiting/working/completed OSC activity and per-card board cue, `ctrl+b` detach with live processes, Crow UI quit/relaunch reattaching the same host/processes with restored editor focus (single agent start), `ctrl+n` reset retaining transcript history shown under `ctrl+t` as transcript-only (fake CLI exposes no resumable id), immediate `ctrl+r` editor reset, real unsaved-Neovim vs disk-change conflict showing both versions, `3` keep-both preserving disk and writing a local conflict copy, and clean host stop.
- `internal/sessions/real_nvim_test.go` verifies against real Neovim that an unsaved insert buffer is snapshotted as the local conflict version while external disk text is preserved as the disk version.
- Host behavior tests (`internal/sessions/sessions_test.go`) cover editor reuse and full-screen/split transitions, independent input focus/resize to both PTYs, editor/agent/both resets, OpenCode generated-session resume and transcript history, Codex history capture via finder, OSC activity isolation/neutral/error, interrupted-host fresh start preserving focus/mode/history, conflict keep-both, and keybinding file overrides.
- UI behavior tests (`internal/ui/session_test.go`) cover double-leader conversion and missing-link refusal, agent split/reconnect/focus/multiple-card isolation, project prompt/save/external context/invalid folder, conflict UI and resets/history, collision merge/cancel flow, Inbox retry and existing-note link actions, and custom board/split/combined-reset bindings.
- Filing/ingress/capture tests cover immediate capture notes with full front matter, capture failure retention and idempotent retry, owned-note move vs existing-note leave-in-place and copy, replace/merge/new/cancel collisions including explicit shared-key resolution and body rule order, vault-wide wiki/Markdown reference rewrite preserving aliases/fragments/embeds/concurrent Obsidian edits, inaccessible-vault fail-closed, rollback on board/workspace failure, and committed/uncommitted journal recovery without duplicate tasks.

### Limitations and remaining work

- Only macOS ARM64 was exercised directly in this pass; the code uses Unix sockets and PTYs and compiles/tests on the module but Linux/macOS-specific socket/process behavior was not re-run in a Linux container.
- Live Codex/OpenCode turns were not driven with authenticated real provider CLIs; provider launch args/context/resume and OSC parsing were verified with a real PTY fixture and unit tests, and existing provider CLI versions were inventoried. Claude remains unavailable until its adapter is installed/verified.
- Codex conversation ids are discovered from rollout files on reset; when discovery cannot find one (as with the fixture CLI), history is retained and shown as transcript-only rather than claimed resumable. Provider-side history retention/transcript fidelity beyond the captured raw PTY log depends on the provider.
- ~~The session host renders ANSI-stripped terminal frames with a visible cursor and pane focus cue in Crow; full colour fidelity inside panes and mouse interaction are not reproduced. Cursor overlay indexes runes, not display cells, so wide graphemes remain approximate.~~ Superseded for persistent session full-screen/split panes by the [terminal session fidelity amendment](2026-12-17-terminal-session-fidelity.md) (styled cells/backgrounds, hardware cursor, mouse forwarding, exact pane resize and reconnect); the legacy isolated-draft panel remains ANSI-stripped.
- Reference rewriting is limited to configured vault roots, supported wiki/embed and Markdown relative/angle/percent-encoded links, and exact old-path matches; symlinks and hidden directories are skipped per vault policy. Bare duplicate basenames across different vaults cannot always be disambiguated without a path and are not silently rewritten to a guessed target.
- Truly concurrent writers that ignore advisory locks/expected revisions can still win the final atomic rename; Crow preserves snapshots/drafts and rolls back what it can, and records partial failures in the pending journal for explicit review.
- Existing legacy `newMarkdown=true` without any capture folder keeps the old pending-folder prompt; normal captures now create notes immediately in the configured/default Crow application folder.

### 2026-12-18 Pi amendment

The persistent session default and provider choices are amended by [the Pi CLI spec](2026-12-18-pi-agent-cli.md) and [ADR 031](../adr/031-pi-terminal-agent.md). Explicit provider settings and existing histories remain intact.
