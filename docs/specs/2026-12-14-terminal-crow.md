# Feature · Crow in the terminal

Status: implemented and verified on macOS ARM64 and Linux ARM64/AMD64 for the scoped daily workflow; startup/home and board width interpretation amended 2026-12-15

Date: 2026-12-14

Related: [Product spec](../../SPEC.md), [safe writes](../adr/002-safe-markdown-writes.md), [card creation](2026-12-03-add-kanban-card.md), [palette](2026-12-02-command-palette.md), [leader key](2026-12-01-leader-key.md), and the [Inbox-default and board-layout amendment](2026-12-15-terminal-inbox-default-and-board-layout.md).

> Later amendment (2026-12-15): the terminal app now starts in Inbox unless an explicit/resumable standalone board applies, returns from the last standalone board to Inbox (or its originating screen), retires the fixed aggregate board from normal public keyboard/palette/menu routes while retaining workspace records and headless compatibility, and sizes standalone board columns from actual terminal width up to the board's column count. See [the amendment](2026-12-15-terminal-inbox-default-and-board-layout.md) and [ADR 022](../adr/022-terminal-inbox-default-and-aggregate-board-retirement.md); the earlier workspace-first presentation described below is retained as implementation history.

## Problem and outcome

Use the same Markdown notes and Obsidian Kanban files from an interactive terminal on macOS and Linux. Start with the daily workflow of finding, reading, editing, creating and moving cards.

## Scope and constraints

- Bubble Tea v2 in a standalone Go module under `tui/`. Markdown is the point of interoperability. Use a separate terminal workspace schema and default path. Honor an explicit `CROW_WORKSPACE_PATH` for isolated fixtures, and reject native Swift workspace files visibly without replacing them.
- Preserve the product distinction between selected notes in the aggregate workspace and cards parsed from an explicitly opened Obsidian board. Vault indexing authorizes discovery and wiki resolution only. Skip symlinks and hidden directories.
- Native-only surfaces such as Alfred, LaunchServices routing, Linkage import and embedded AppKit agent sessions are outside this terminal release. Track any missing portable functionality explicitly. Never launch automations or agent work implicitly from a terminal board mutation.
- Keep approved Prism cues in terminal-appropriate styles, retain textual focus and status indicators and support no-color use. Do not run animations.

## Behavior and acceptance criteria

- Launch with an empty workspace or explicitly selected paths. Add, remove and reopen Markdown memberships and authorized vaults. Persist workflow placement, ordering and the last view. Removing membership never deletes a source note.
- Show workspace notes using Crow frontmatter semantics and the workflow in SPEC.md. Browse and filter the board with keyboard controls, with discoverable help and a searchable palette. Scroll to follow focus on wide and narrow terminals. Show empty columns, missing notes and recoverable errors.
- Explicitly open recognized Obsidian Kanban files and navigate back. Respect marked frontmatter, duplicate headings, nested subtasks and board settings. Search authorized paths, resolve wiki links with originating-vault precedence and report ambiguous or missing links.
- Support text and backing-note capture, explicit focused editing and moving cards vertically and horizontally. Workspace movement changes placement only. Obsidian card changes target the owning board and preserve untouched Markdown, line endings and linked notes. Card removal is explicit and preserves linked files. Reuse proven fixture shapes from the Swift tests.
- Respect existing Crow advisory locks. Serialize cooperating terminal saves across processes, validate revision immediately before atomic write, preserve source permissions and keep an edit recoverable after conflict. Document limits when external writers ignore terminal coordination. Avoid shell interpretation of notes and sanitize terminal control characters in all displayed user content.

## Design and decisions

Use arrow keys and H/J/K/L for navigation, terminal-friendly movement bindings, Enter for focus/edit, Space for contextual actions, Escape for back, and an obvious palette binding. Editing may use an external terminal editor with an isolated draft and a guarded save. Document keys and installation in the root README. Record the terminal workspace and coordination decision in an ADR.

Use the later movement amendment in SPEC.md for keyboard moves. A card moving across columns enters at the top. A vertical move exchanges the card with its adjacent neighbor. Obsidian columns are identified by position in the current document revision so two columns with the same name remain separate.

Treat original Markdown and the selected path as the sources of truth. Validate a mutation against the displayed revision, including when the file is refreshed on demand. Opening a board, inspecting a wiki link or discovering a vault path must never modify its source.

## Test plan

Start each major behavior with a failing Go test and record the observed failure before implementing. Exercise board parsing and mutation, metadata, workspace roundtrip and native-workspace rejection, revision and lock protection, vault ambiguity, terminal key dispatch and viewport resizing. Use only temporary files. Run Go tests, race checks and builds on both targets. Drive the real binary from a PTY at normal and narrow dimensions with fixture files and check persistence after restart.

## Evidence and remaining work

### Test-first red evidence (observed 2026-12-14)

The Go module and behavioral tests were written first with domain stubs so the failures were assertions, not only compile errors. Commands and representative observed failures:

```text
cd tui && go test ./...
--- FAIL: TestCRLFFrontMatterAndFencedContentProjectCorrectly
    projection_test.go:8: title = "", want "CRLF title"
--- FAIL: TestEditAndRemovePreserveOtherCardsAndLinkedNoteReferences
    kanban_test.go:23: the card no longer exists at that position
--- FAIL: TestSaveRejectsExternalChangeAndPreservesBothVersions
    file_test.go:19: the file changed on disk; the draft was kept
--- FAIL: TestCRLFIsPreservedWhenEditorUsesLF
    file_test.go:128: PreservingLineEndings(...) = "one\ntwo\n", want "one\r\ntwo\r\n"
--- FAIL: TestResolutionGivesOriginVaultPrecedence
    vaults_test.go:46: references = []vaults.Reference(nil), want three
--- FAIL: TestEnterOpensDetailAndEscapeReturnsToBoard
    model_test.go:24: focus = (*ui.Card)(nil), want Alpha
--- FAIL: TestShiftMoveWritesWorkspacePlacementOnly
    panic: runtime error: index out of range [0] with length 0
```

The `workspace`, `locks` and `display` tests passed in that first run because those simple implementations were written with their tests; the behavioral red evidence above covers projection, board transforms, guarded saves, vault resolution and the terminal model.

### Green verification

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # 81 tests, 0 failures
go test -race ./... -count=1                # pass
go test ./... -count=1 -v | grep -c '^=== RUN'
87                                          # 81 tests + 6 marker subtests
GOOS=linux GOARCH=amd64 go build -o /tmp/crow-terminal-linux ./cmd/crow
GOOS=darwin GOARCH=arm64 go build -o /tmp/crow-terminal-darwin ./cmd/crow
```

Coverage by behavior:

- Projection parity with the Swift fixtures: CRLF front matter and fences, fence length, inline/multiline code spans, escaped hashtags, URL fragments, body hashtags, invalid/unknown metadata, custom YAML tags and non-string keys, malformed front matter, empty files, title/preview/tag fallbacks. Tests live in `tui/internal/markdown/projection_test.go`.
- Board parsing and transforms: fenced headings ignored, duplicate columns, nested tasks, task payload indentation, inline edit rejection, replace/remove block preservation, horizontal and vertical moves, CRLF and final-line-without-newline moves, task insertion and add-column before `%% kanban:settings`. Tests live in `tui/internal/markdown/kanban_test.go`; marker detection is in `marker_test.go`.
- Guarded writes: SHA-256 revision mismatch leaves disk untouched, second external change still blocks, empty-file save, 0640 permissions retained, mixed CRLF/LF/CR endings, >5 MB rejection, atomic SHA-256 revision, and two cooperating goroutines serialized by the target lock. Tests live in `tui/internal/safeio/file_test.go`.
- Workspace: schema round-trip including ordering, overrides, last view, open boards, vaults, draft records and new-card folder; native macOS workspace rejection without modification; unknown-schema rejection; missing/empty start; duplicate IDs and paths rejected; default paths and `CROW_WORKSPACE_PATH`; removal never touches the source; path-idempotent add. Tests live in `tui/internal/workspace/workspace_test.go`.
- Vaults and links: hidden directories and symlinks excluded, origin-vault precedence, cross-vault fallback, duplicate-name ambiguity, local `[[#heading]]`, embeds/aliases/fragments, heading and `^block` excerpts. Tests live in `tui/internal/vaults/vaults_test.go`.
- Link navigation: stable authorized ambiguity choices with relative vault labels, chooser cancellation, local and cross-note heading/block fragments, heading-column and block-card fragments in linked boards, and Back restoring view, card selection, detail and scroll. Board fragment location ignores fenced content. Tests live in `tui/internal/ui/link_navigation_test.go`; candidate and fragment unit tests live in `tui/internal/vaults/vaults_test.go` and `tui/internal/markdown/kanban_test.go`.
- Terminal behavior: Enter detail and Escape back; workspace move writes placement only and persists; board move/remove/settings/linked-note preservation; external board change blocks a move; vertical and horizontal viewport following at narrow and wide sizes; filtering and clearing; editor save refresh/no draft and note CRLF/permission preservation; note and board conflicts retaining drafts; draft recovery after restart and after an external board line shift; fixture lock blocking edit and move with owner visible; palette view/board/authorized-note/draft search; new backing note capture; board capture and duplicate heading labels; missing membership visible and removable; empty workspace; vault removal retaining files; no-color output without ANSI; control-character sanitization; editor argv passed without a shell. Tests live in `tui/internal/ui/model_test.go`, `workflow_test.go` and `editor_test.go`.

### PTY checks (observed 2026-12-14)

A stdlib Python `pty` harness drove `/tmp/crow-terminal-darwin` with `TERM=xterm-256color`, `NO_COLOR=1`, disposable notes, a marked board, a disposable workspace JSON and a temporary `$EDITOR` script. Window sizes were 120×32 and 32×14.

- Workspace: title and cards rendered; Enter showed the focused note body; Escape returned to the board; two Right presses and `Shift+L` moved a Work card to Done, persisted `override: done` in workspace JSON and showed the move message; `Ctrl+P` plus “Backlog” selected the Backlog view and persisted `lastView: Backlog`; `q` exited. Relaunching the same workspace with no path arguments restored the Backlog view, and `v` twice reached Done with the moved card still there.
- Board: launching with the marked file opened the board; `Shift+L` moved `One` from To do to the top of Done in the file; the `%% kanban:settings` block and remaining cards were unchanged.
- Editing: Enter on a Work card, then `e`, ran the real `$EDITOR` script. The script replaced the draft; the terminal performed the guarded save, printed “Saved beta.md.” in the card view, removed the draft record and left no retained draft. The transcript also had the expected front-matter-derived projection change after the editor removed the front matter.
- Narrow size: the 32×14 run rendered the title, one visible column, the focused card and the footer without a crash or control-character leak.

### Independent verification (observed 2026-12-14)

- Independent red/green tests reproduced and fixed a write despite a lock arriving while the editor was open, acceptance of invalid UTF-8 on save, workspace moves entering the destination at its bottom, stale workspace saves overwriting another session, and a workspace record accepting an original note as a disposable draft. An additional red/green test reproduced and fixed duplicate backing notes on a retry after workspace registration failed. The revised suite has 87 top-level tests and 93 runs including subtests.
- Agent draft recovery starts red on the missing durable draft contract and passes after a Crow-owned sidecar and workspace record are added. The behavior suite covers Direct/Review/Undo, kept conflicts, stale-revision Save blocking, explicit discard and invalid paths; a real macOS ARM64 PTY fixture produced the draft, relaunched with zero provider starts, recovered it through the palette and saved it. See [the recovery handoff](../handoffs/2026-12-14-terminal-agent-draft-recovery-evidence.md).
- Real PTY runs on macOS ARM64 and on a Linux ARM64 container with disposable fixtures passed at 120×28 and 32×14. The checks exercised focused reading, narrow layout, keyboard capture, workspace-only placement and restart persistence, external-editor saves, conflict drafts kept on disk, and moving a task with a nested subtask between two identically named columns while preserving CRLF and settings. The Linux AMD64 binary passed the same smoke test under Docker emulation.
- One macOS run with 500 generated Markdown files measured 1.23 s from spawning the binary with all 500 paths to the first rendered note count, and 0.25 s for restart from the saved workspace. Reload took 0.05–0.08 s from key input to confirmation. These measurements cover small local files and one machine.
- The pre-existing Swift suite passed all 305 tests before the terminal implementation was integrated.

### Limits and outstanding work

- External writers that ignore Crow's advisory lock can still write between the revision check and the rename. Crow preserves the draft and refuses a known-stale save, but it cannot prevent a non-cooperating writer from winning the final race. Concurrent terminal sessions reject stale workspace saves and require restart before retrying.
- Startup and explicit `r` still read every membership and rebuild the vault index on the main goroutine. A new background observation scan reads authorized notes and opened/member boards every 1 s (3 s above 100 sources) and derives debounced external Added/Removed/Edited changes; a 500-note warm scan measured 21.5 ms on this machine. There is no per-file event subscription, so latency and idle I/O follow the poll period. Vault indexing still runs on the main goroutine.
- Only fixture locks (`CROW_LOCK_FIXTURE`) exist. No production provider, lease renewal or automatic lock clearing is implemented.
- The terminal uses plain paths, not security-scoped bookmarks. macOS sandboxed access, bookmark renewal and Linux/macOS permission differences beyond POSIX bits (ACLs, ownership, extended attributes) are unverified.
- The actual Obsidian Kanban plugin round trip, non-Apple terminal emulators, IME/wide-character grapheme handling, multiline paste and mouse interaction were not exercised. Section/block embeds resolve and display an excerpt. Activating a link with a heading or `^block` fragment now scrolls the focused note to that line or focuses the matching linked-board column/card; a duplicate heading fragment uses its first occurrence, and a fragment inside a board's fenced content is ignored. See [the link navigation handoff](../handoffs/2026-12-14-terminal-link-navigation-evidence.md).
- Terminal filtering supports live search, workflow views, persisted multi-field saved filters and standalone board views. The palette now edits every existing aggregate criterion or a standalone view's name/text in place with a stable ID, seeded fields, cancel/validation, view and selection preservation; see [the criteria editing handoff](../handoffs/2026-12-14-terminal-criteria-editing-evidence.md). The native Swift criteria editor and duplicate same-parent label detail remain pending.
- Backing-note capture works in the workspace. Board capture currently creates text tasks; the linked-note composer, automatic continuation from a zero-column board, and creating missing wiki targets on explicit activation remain pending. If workspace registration fails after creating a backing note, the note remains in the capture folder. The prompt shows the saved path and retries registration with the same file.
- Ambiguous links open an explicit chooser limited to authorized candidates in stable path order, with relative vault labels. The chosen path is not written back into the source, so the same ambiguity returns on the next activation. A path-qualified wiki link remains the durable way to disambiguate.
- Conflict reconciliation is manual: the view shows both disk and draft, and `e` reopens the draft against the latest revision. There is no line-level diff/merge, and exiting the recovery editor without changes intentionally keeps the draft instead of saving.
- Draft files and records remain until a successful save or explicit discard; there is no automatic cleanup or expiry.
- Large-file handling is a hard 5 MB load/edit limit. There is no confirmation path, lazy card rendering or asynchronous import.
- No animation, light theme, mouse controls, native file picker, VoiceOver equivalent, Alfred capture, LaunchServices routing, Linkage import, embedded agent session or T3 automation surface exists in this early terminal note; later terminal slices now provide capture, Linkage, agents and automation. External observation classifies a stale board-column selector and pauses its rule, and the terminal review (`Space u b`) explicitly rebinds it after exact rules/board revision checks; the rules screen (`Space u r`) now offers enable/disable, assignment and ordering plus missing-script creation, while a general match/action editor, a same-title duplicate shift and the duplicate-title/rename ambiguity chooser remain open. See [the observation handoff](../handoffs/2026-12-14-terminal-observation-evidence.md), [the binding rebind handoff](../handoffs/2026-12-14-terminal-binding-rebind-evidence.md) and [the rule controls handoff](../handoffs/2026-12-14-terminal-rule-controls-evidence.md).
- Agent provider selection is explicit and provider-scoped: a durable default setting drives new
  sessions, an unavailable default shows its specific reason instead of falling back, and `p`/`h`
  switch provider or reopen an earlier conversation while keeping the unsaved draft and joins. The
  chooser has no live Codex/OpenCode/Claude run, Linux PTY repeat or accessibility pass yet; switching
  is refused while a turn is marked running. See the
  [provider selection handoff](../handoffs/2026-12-14-terminal-agent-provider-selection-evidence.md).
- Installing/packaging is limited to `go build`; there is no signed binary, Homebrew formula or Linux package.


### Prism styling and Command movement

- The board uses Lip Gloss Prism surfaces for the header, workflow lanes and cards. Selection remains visible in plain text when color is disabled. The empty workspace shows shortcuts for adding a note, opening an existing board and creating a card.
- Command+arrows and Command+H/J/K/L (Super or Meta terminal encodings) are the primary card-movement shortcuts; Shift+arrows and uppercase Shift+H/J/K/L remain portable fallbacks when a terminal intercepts Command. Plain arrows navigate. On standalone boards Command+Backspace (Super/Meta) and Ctrl+Backspace delete the focused card through the guarded, lock-checked board removal path while keeping linked notes; see [the Command card keys spec](2026-12-15-terminal-command-card-keys.md).

The new behavior tests failed before implementation for Command/Super movement, Meta-decoded movement, focus-surface styling and empty workspace actions. The full suite passed after the changes. PTY runs of all three rebuilt binaries verified Command-style modified arrows and Shift+arrows at 120 and 32 columns, Prism background output, preserved focus and unchanged source Markdown. macOS also passed the CSI-u Super arrow sequence. These checks sent terminal sequences directly and do not establish which shortcuts a particular emulator forwards from physical keys.
