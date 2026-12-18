# Working on Crow

Read [SPEC.md](SPEC.md), including later amendments, and the relevant feature spec before changing behavior. Feature specs describe the requested behavior; [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) describes the current implementation and known gaps. When they conflict, investigate the implementation and use the latest explicit product decision; do not silently assume an old exclusion overrides a later amendment. Update the spec or record the discrepancy when requirements change.

For every new feature, start with a separate spec using [docs/specs/TEMPLATE.md](docs/specs/TEMPLATE.md) and the process in [docs/FEATURES.md](docs/FEATURES.md). Work test-first: identify observable behavior, write meaningful failing tests, run and observe the failure, implement the smallest change, then run the relevant tests and refactor. Do not claim red/green evidence if it was not observed. Keep architecture decisions in [docs/adr](docs/adr/README.md), adding or superseding an ADR when a consequential decision changes.

## Safety and design

- Never use or modify real notes for tests. Create disposable Markdown files and vaults in a temporary directory, with `CROW_WORKSPACE_PATH` pointing to an isolated workspace. Avoid launching a test instance against the user's saved workspace.
- Markdown files remain independent sources. Removing a card or workspace membership must not delete a linked note. Preserve unrelated text, line endings, and externally made changes; use the coordinated, revision-checked file repository and lock checks for writes.
- Preserve the difference between workspace cards (one selected file per card) and an explicitly opened Obsidian Kanban board (top-level tasks are cards within that board file). Duplicate column headings are valid.
- For Crow board/card work in an agent session, follow the [crow-board skill](.agents/skills/crow-board/SKILL.md). Use `agent_status` for agent lifecycle, preserve workflow `status`, and use the guarded `crow card create/status` commands instead of hand-editing board files.
- Use Prism tokens and Sentinel assets from the approved handoff in [exports/crow-macos-design](exports/crow-macos-design/README.md); verify UI changes in the native app at normal and smaller sizes. Keep keyboard, scrolling, reduced-motion and accessibility behavior in mind.
- Don't treat a passing build or test as proof of interactive behavior. Exercise affected native user paths with temporary fixtures; report exactly what passed, what was blocked, and any remaining limitations. For performance changes use a representative fixture and measure or clearly describe the limits of the evidence.

## Commands and layout

- `swift test` runs core and store tests; `scripts/build-app.sh` creates the optimized `build/Crow.app`. Open `Crow.xcodeproj` and run the Crow scheme for development. The Xcode project is generated from `project.yml` with XcodeGen.
- Native UI tests: `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` in an interactive macOS session. UI automation may require system authentication; distinguish a runner timeout from a passing test.
- `Sources/CrowCore` contains parsing, workspace models, safe file I/O, vault and wiki logic; `Sources/CrowApp` contains the SwiftUI app and store; `Tests/CrowCoreTests` and `Tests/CrowUITests` contain tests. See the architecture document before extending them.
- Build and run details and current operational caveats are in [README.md](README.md). Keep docs aligned with actual behavior and verification; do not erase unresolved issues simply because a feature compiles.
