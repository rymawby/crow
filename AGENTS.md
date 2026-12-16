# Working on Crow

Agents may edit any file in this repository as needed to complete the user's task.

Read [SPEC.md](SPEC.md), including later amendments, and the relevant feature spec before changing behavior. Feature specs describe the requested behavior; [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) describes the current implementation and known gaps. When they conflict, investigate the implementation and use the latest explicit product decision; do not silently assume an old exclusion overrides a later amendment. Update the spec or record the discrepancy when requirements change.

Crow is maintained as a terminal application in the Go module under `tui/`, on macOS and Linux. The native Swift/AppKit app, Xcode project, native tests and the remaining Swift/AppKit URL, Linkage menu-bar and bookmark helpers were retired by [the retirement spec](docs/specs/2026-12-18-retire-native-macos-app.md) and [ADR 033](docs/adr/033-retire-native-macos-app.md). There is no maintained macOS handler/menu-bar/hotkey/bookmark installer or `swiftc` build in this repository. Historical native feature specs and handoffs remain as records, not active build instructions.

For every new feature, start with a separate spec using [docs/specs/TEMPLATE.md](docs/specs/TEMPLATE.md) and the process in [docs/FEATURES.md](docs/FEATURES.md). Work test-first: identify observable behavior, write meaningful failing tests, run and observe the failure, implement the smallest change, then run the relevant tests and refactor. Do not claim red/green evidence if it was not observed. Keep architecture decisions in [docs/adr](docs/adr/README.md), adding or superseding an ADR when a consequential decision changes.

## Safety and design

- Never use or modify real notes for tests. Create disposable Markdown files and vaults in a temporary directory, with `CROW_WORKSPACE_PATH` pointing to an isolated workspace. Avoid launching a test instance against the user's saved workspace.
- Markdown files remain independent sources. Removing a card or workspace membership must not delete a linked note. Preserve unrelated text, line endings, and externally made changes; use the coordinated, revision-checked file repository and lock checks for writes.
- Preserve the difference between workspace cards (one selected file per card) and an explicitly opened Obsidian Kanban board (top-level tasks are cards within that board file). Duplicate column headings are valid.
- For Crow board/card work in an agent session, follow the [crow-board skill](.agents/skills/crow-board/SKILL.md). Use `agent_status` for agent lifecycle, preserve workflow `status`, and use the guarded `crow card create/status` commands instead of hand-editing board files.
- Keep terminal-appropriate Prism cues, `NO_COLOR` support and textual focus/status indicators. Verify interactive changes in a real PTY at normal and narrow widths, including resize, scanning, reduced-motion/accessibility behavior where applicable.
- Don't treat a passing build or test as proof of interactive behavior. Exercise affected terminal user paths with temporary fixtures and report exactly what passed, what was blocked, and any remaining limitations. For performance changes use a representative fixture and measure or clearly describe the limits of the evidence.

## Commands and layout

- `cd tui && go test ./... -count=1` runs the Go behavior suite; `go test -race ./... -count=1` runs race checks; `go vet ./...` checks the module.
- Build the terminal from `tui/`: `go build -o ../build/crow-terminal ./cmd/crow`. The Linux desktop entry installs through `scripts/install-linux-desktop.sh`; the Go TUI/CLI works directly on macOS and Linux with portable `handle-url`/`capture`/`link` commands. The Alfred workflow source lives in `alfred/CrowCapture` and rebuilds with `scripts/build-alfred-workflow.sh`; it targets the portable CLI through `CROW_CAPTURE_CLI`. macOS URL handlers, menu-bar/hotkey agents and bundled bookmark resolvers were removed in the Go-only cleanup.
- Go packages under `tui/internal/` own projection, standalone boards, guarded writes, workspace/drafts, migration, Inbox/capture/filing, Linkage, automation, T3 handoff, session host and terminal UI. `tui/platform/` holds Go OS-edge packages (clipboard, capture, external bookmark resolver hook and Linux desktop template) only.
- Historical docs in `docs/specs/`, `docs/handoffs/` and `docs/adr/` describe earlier native and terminal work; active setup and behavior are in `README.md`, `docs/ARCHITECTURE.md` and the latest specs. See [README.md](README.md) for build, run, migration, adapter and verification instructions.
