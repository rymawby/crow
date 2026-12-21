# Feature: Terminal Aviary Flight Deck UX polish

Status: implemented and verified in macOS ARM64 terminal fixtures

Date: 2026-12-21

Related: [Midnight Aviary](2026-12-18-terminal-midnight-aviary.md), [Crow in the terminal](2026-12-14-terminal-crow.md), [Inbox dashboard card boards](2026-12-18-inbox-dashboard-card-boards.md)

## Problem and outcome

The first Midnight Aviary pass established a palette, but important screens still have flat hierarchy. Standalone Kanban lanes and their cards share similar surfaces, and Jump to board is a wall of long titles, absolute paths and repeated `[Board]` labels. Make every maintained terminal screen easier and more delightful to scan while preserving the existing keyboard-first workflows.

This is a second terminal presentation amendment. It does not change Markdown semantics, workspace persistence, provider behavior or file writes.

## Scope and constraints

- Give standalone and legacy board columns deterministic, distinct accent headings that contrast with quieter card bodies. Do not infer or mutate workflow data from a heading's color.
- Rebuild the palette and Jump to board presentation around scannable result rows: meaningful icons, title/detail separation, compact kind badges, shortened paths and clear recent/unavailable states.
- Improve detail, Inbox, help/prompt/action/link screens, Linkage, rules, bindings, session history and editor/agent headers using the same section, status and metadata grammar.
- Continue using `charm.land/lipgloss/v2`; no animation, new dependency, mouse requirement or layout-only feature.
- Preserve commands, selection, filtering, ranking, background discovery, exact scrolling behavior, child PTY output and all guarded file operations.
- `NO_COLOR` must retain equivalent textual icons, markers, labels and reasons. Wide characters and long paths must not leak into neighboring cells.
- Use only disposable Markdown, vaults, workspace JSON and session/provider fixtures for tests.

## Behavior and acceptance criteria

- A board user can distinguish lane headings from cards immediately. Adjacent columns use a deterministic accent sequence with Night text on bright heading bands; card bodies remain dark and content-first. Active selection remains explicit and consistent.
- A Jump to board user can scan titles without reading an entire absolute path. Paths use safe home/middle shortening where useful, `[Board]` remains visible as a compact kind cue, recent entries say `Recent`, and unavailable entries keep their exact recovery reason before path detail.
- The general palette gives Commands, Boards, Views, Columns, Notes, Filters and Drafts distinct textual icons/kind treatments. Ranking, cursor identity, background insertion, activation and narrow-window paging are unchanged.
- The palette search field reads as a full-width input surface. Empty/search/scanning states offer a clear next action rather than decorative filler.
- Detail separates metadata and recovery notices from Markdown content with compact headings and status rows. Lock, draft, conflict, source and link information remains complete and readable.
- Inbox, Linkage, rules, bindings and session/history screens expose clear section headings, selected rows and status metadata without hiding existing actions or safety explanations.
- Every newly styled line fits its allocated width in color and monochrome at 120, 80 and 32 columns. Existing interactive tests continue to pass except assertions deliberately updated for the improved presentation.

## Design and decisions

### Aviary accent grammar

Keep Night, Elevated, Paper, Mist, Cyan, Coral, Mango and Violet. Add **Sky** `#8EB8FF` and **Mint** `#A9E5BB` for lane/result variety. Bright accent bands always use Night text. Body text remains Paper/Mist on Night/Elevated. Color never replaces a label or symbol.

- Lane headings: deterministic accents by visible column position, with optional recognizable Done/Mint and Archive/Mist treatment. Duplicate headings keep independent positions and colors.
- Result kinds: `▤` Board, `›` Command, `◆` View/Column, `▣` Note/Filter, `!` unavailable or recovery. Existing `▶` selection and `●` active-lane markers remain.
- Section headings use `✦`; metadata uses compact `Label: value` rows; alerts retain explicit `!`, `Warning:`, `Locked by` and `Draft retained:` text.
- Long paths prefer `~/…/parent/file.md` or vault-relative context over repeating the user's entire home directory. Never discard a disabled reason to make room for a path.

### Palette row concept

```text
╭ ⌕ Jump to board ───────────────────────────────────────────────╮
│ > music▏                                                       │
│ ▶ ▤ Guitar Kanban                    Recent · ~/…/Guitar.md [Board] │
│   ▤ Crow Kanban   ! File unavailable or no longer a Kanban board   │
│     ~/Projects/tiny-tools/crow/Crow Kanban.md                       │
╰──────────────────────────────────────────────────────────────────╯
```

The implementation may keep one line per result to preserve paging, but must prioritize title, reason and kind over absolute path detail. Rounded artwork is illustrative, not a requirement to change frame height.

## Test plan

- Write focused failing rendering tests for lane/card contrast, palette icons/badges/path compaction/reasons, full-width input, detail hierarchy and representative secondary screens.
- Exercise color and `NO_COLOR`, disabled and recent boards, duplicate names, wide titles, very long paths, 120×30, 80×30 and 32×14, cursor movement and activation.
- Run `gofmt`, `go vet ./...`, `go test ./... -count=1`, targeted race tests and `go build ./...` from `tui/`.
- Drive the real binary in disposable PTYs through standalone board navigation, Jump to board, general palette, detail, Inbox, Linkage/rules and a fixture-backed working surface. Confirm filtering and source bytes are unchanged.

## Evidence and remaining work

- Baseline on latest `main` before this amendment: `go test ./... -count=1` passed on 2026-12-21.
- Integration red evidence: `go test ./cmd/crow -run '^TestFlightDeckBoardAndJumpToBoardInRealPTY$' -count=1 -v` failed because the active lane and selected card both used RGB `99,230,226`; the same tour subsequently checks result icons, compact paths, narrow resizing, filtering, activation and unchanged source bytes.
- Slice red/green evidence: the Kanban tests failed on shared lane/card surfaces and missing Mist metadata; palette tests failed on missing icons/badges, full absolute paths and a non-full-width input; Inbox/detail tests failed on missing section/status hierarchy; secondary tests failed on missing availability, loop, history and collision treatments. Each DeepSeek slice reported focused green tests and package/module verification before integration.
- The first integrated real-PTY run still found the active lane and selected card sharing Cyan. The lane helper was corrected so active lanes retain their own accent and `●` while only selected cards use the Cyan fill; rendering and real-PTY assertions passed afterward. A shared-token redeclaration and a render-file merge conflict were resolved before final verification.
- Final `go test ./... -count=1` passed across the module, including existing real-PTY board/Inbox transfers, dashboard, Linkage/rules, leader, agent-board and Neovim/session flows. `go test -race ./internal/ui -run 'TestFlightDeck|TestMidnight' -count=1`, `go vet ./...`, `go build ./...`, `gofmt -l .` and `git diff --check` all passed.
- The new real-PTY tour passed at 120×30, 80×30 and 32×14 with truecolor enabled. It checked distinct lane/card cells, `▤` board rows, `[Board]` badges, compact long paths, filtering and opening a fixture board. Source bytes remained unchanged. Rendering tests cover NO_COLOR, exact widths, wide titles, recent/unavailable reasons, full-width inputs, detail/Inbox hierarchy and all secondary surfaces; existing PTYs retain functional coverage for those workflows.
- Night text on every bright accent is at least 8.01:1; Sky and Mint measure 9.09:1 and 12.71:1 respectively. Color always has a textual icon, label or selection marker alongside it.
- Remaining limits: verification used macOS ARM64 PTYs and fixture providers, not non-Apple terminal emulators or live providers. No animation or new dependency was added, and guarded writes, provider behavior and child PTY output were not changed.
