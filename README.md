# Crow — development build

Crow is a native local Markdown board built against `SPEC.md`. The verification limits for the development build are recorded below.

For contributors and new sessions, start with [AGENTS.md](AGENTS.md), [architecture](docs/ARCHITECTURE.md), and the [feature spec and TDD workflow](docs/FEATURES.md). Architectural decisions are indexed in [docs/adr](docs/adr/README.md); use the [feature spec template](docs/specs/TEMPLATE.md) for new work.

## Build and run

Select Xcode's developer directory, run `scripts/build-app.sh`, then open `build/Crow.app`. Alternatively open `Crow.xcodeproj` and run the Crow scheme. The Xcode project is generated from `project.yml` with XcodeGen; regenerate it after changing the project definition. `swift test` runs the core and store integration tests. The package uses Yams to parse YAML nodes without constructing arbitrary tagged values.

The Xcode scheme includes `CrowUITests`, which use only freshly created temporary files and an isolated workspace. Run them with `xcodebuild -project Crow.xcodeproj -scheme Crow -destination 'platform=macOS,arch=arm64' test` in an interactive macOS session configured for Xcode UI testing.

To exercise the development-only lock provider, create a JSON file containing an array such as `[{"path":"/tmp/example.md","owner":"Fixture agent","updated":"test time"}]`, and launch with `open -n --env CROW_LOCK_FIXTURE=/path/to/locks.json build/Crow.app`. Replace its contents with `[]` to release the fixture. This is not a live lock integration. Provider errors retain the last known lock and block editing and saving. `CROW_WORKSPACE_PATH` can point a development run at a separate workspace JSON file.

## Decisions

A Swift package separates document projection, workspace data, lock providers and coordinated file writes from the SwiftUI shell. Workspace data is stored as JSON in Application Support/Crow by default, with security-scoped bookmarks and independent membership IDs. Manual placement is stored outside Markdown. Saved filters remember the view from which they were created, so clearing them returns there; older filters default to All work. Saves compare a SHA-256 content revision inside a coordinated write before atomically replacing the selected file. Drafts retain their original baseline across refreshes; a conflict blocks saving until disk content is reloaded or the user explicitly reconciles against the exact compared version, and the next save checks again. The app preserves existing line-ending conventions when saving. Selected files are polled for changes; unchanged content reuses its projection. The interface uses the exported Prism theme, Sentinel mark and app icon. Focused reading currently shows Markdown source with its original line structure; editing uses the full raw source.

## Verification and outstanding work

Automated core and store tests cover metadata, file identity, filtering, workspace state, cancellation, partial read failure, large batches, file permissions and save-conflict behavior. Native manual checks used temporary fixtures: three separate files including matching basenames, duplicate import, explicit save, external-change comparison, fixture locks, move/delete/Locate recovery, permission denial and restored access, saved-filter relaunch, a 500-card import, filtering, long-column scrolling and per-view scroll restoration. Later builds added additional UI and safety changes, including a Command-K card and command search, after some of those checks.

The Xcode app, compiled asset catalog and UI-test bundle build successfully. Six native UI tests passed together for explicit save, external-change draft protection, a second disk change during comparison, command search, the window-close draft decision, and keyboard filtering, opening, editing and saving. The keyboard move sheet and filter clearing back to Backlog were exercised manually with temporary fixtures. Full and compact board windows were visually inspected against the handoff, including full and compact states with Increase Contrast and Reduce Transparency enabled and a focused state with Reduce Motion enabled; system settings were restored. With VoiceOver enabled, a temporary file was added via the native picker and an existing fixture was filtered, opened, edited and saved. A VoiceOver modifier-key conflict was corrected and rechecked. The user confirmed the initial image announcement was understandable; the later spoken card and control check instead reported Universal Control was not responding, and the user asked not to spend further time on VoiceOver. A subsequent UI-test runner timed out while enabling automation mode before the new filter regression could run.

### Obsidian Kanban boards

Add the root board Markdown to the workspace and open it as a Kanban board. Crow detects an enclosing Obsidian vault when possible; otherwise add its folder using **Vaults → Add vault…**. Add more vaults through the same menu; standalone Markdown files can be added separately with **Add files…**. Level-two headings become columns and top-level tasks become cards. Wiki links and embeds resolve against Markdown files in connected vaults without adding them to the workspace. A link first searches its originating vault, then all connected sources; ambiguous names require a path in the wiki link. Vaults are link sources, and only individually added Markdown files become aggregate workspace cards. Hidden folders and symbolic links are excluded; use **Vaults → Refresh vaults** after adding or renaming notes. Removing a vault does not delete its files. Use **Read / edit Markdown** to edit the source and explicitly save with the existing conflict protection. Return with the back button or a workspace view.

On an Obsidian board, moving a card with Command-Left / Command-H or Command-Right / Command-L writes the move to that board file immediately. The write checks the file revision and lock state. Cards are inserted at the top of the destination column.

On board screens, use Command–arrow keys or Command–H/J/K/L to move the selected card; vertical moves reorder it within its column. Command–Shift–K opens command search. `scripts/build-app.sh` builds an optimized Release app.

On an empty workspace, choose an existing Kanban Markdown file as the default board, or add Markdown files without choosing one. You can set or clear the default from a file card’s detail view. The default is a workspace preference; the Markdown file remains at its selected location.
