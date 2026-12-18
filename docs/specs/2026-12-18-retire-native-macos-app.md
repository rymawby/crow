# Feature: Retire the native macOS Swift/AppKit app

Status: implemented

Date: 2026-12-18

Related: [Product spec](../../SPEC.md), [ADR 032](../adr/032-retire-native-macos-app.md), [TUI-only cutover](2026-12-14-tui-only-cutover.md), [terminal baseline](2026-12-14-terminal-crow.md), [Inbox default and board layout](2026-12-15-terminal-inbox-default-and-board-layout.md) and [terminal parity audit](../TERMINAL-PARITY.md).

## Problem and outcome

Crow's supported runtime is now the Go terminal app under `tui/` on macOS and Linux. The repository still carries the retired native Swift/AppKit app: its Swift package, Xcode project, native test suites, app build script, app-only assets and design handoff, plus active contributor instructions telling people to build and verify it.

Remove the native app and its native tests so the repository has one maintained front end. Keep the portable Go TUI/CLI, supported Alfred workflow, macOS URL/Linkage adapter scripts, Linux desktop installer, explicit read-only import of legacy workspace/Linkage files and the Go fixture/interop coverage those paths need.

## Scope and constraints

- In scope: delete the native app sources, Swift package and resolved dependencies, Xcode project and project generation definition, app Info.plist, native app tests, native app build script, app-only design handoff/assets and obsolete Swift/Xcode ignore rules; add this feature spec and ADR 032; update active docs and product-spec amendments; repair references to the retired handoff.
- Out of scope: changing Go TUI behavior, workspace schema, column semantics or Go production code; changing Alfred workflow behavior; changing Linkage URL behavior; removing the thin macOS URL handler, Linkage menu-bar agent or bookmark resolver shims; deleting legacy workspace/Linkage migration support; touching real notes, workspaces, preferences, installed handlers or a live Alfred workflow.
- Existing behavior and compatibility: `crow migrate-native <copy>` and `crow link import --plist <copy>` keep reading copied legacy data read-only. The terminal workspace remains a separate versioned JSON file. The macOS URL handler and Linkage agent remain SwiftUI-free OS adapters that run the bundled portable `crow` CLI; the bookmark resolver is an optional helper for security-scoped bookmarks. The Linux entry and Alfred workflow continue to use the CLI.
- Historical records: existing feature specs, ADRs and handoff evidence are retained as history. They may mention past `swift test`, `xcodebuild`, `Crow.app` or `scripts/build-app.sh` evidence; they are not active build instructions and are not rewritten as if the native app never existed. Links to removed design files are repaired.

## Behavior and acceptance criteria

- Given the repository checkout, when inspecting tracked files, then no native app source/test/project/build artifacts remain: `Sources/`, `Tests/`, `Crow.xcodeproj/`, `Crow-Info.plist`, `Package.swift`, `Package.resolved`, `project.yml`, `scripts/build-app.sh`, `exports/` and `design-handoff/` are absent.
- Given the repository, when reading active contributor/user docs (`AGENTS.md`, `README.md`, `SPEC.md`, `docs/ARCHITECTURE.md`, `docs/FEATURES.md`, `docs/TERMINAL-PARITY.md`), then they describe the Go terminal app as the maintained front end and contain no active instructions to build or test the native Swift app, launch `Crow.app` or use the removed design handoff.
- Given the removal, when checking links in docs, then no active or historical doc links to the removed `exports/` or `design-handoff/` files.
- Given the terminal module, when running `cd tui && go test ./... -count=1` and `cd tui && go vet ./...`, then all Go tests and vet pass without changes to Go behavior. Packaging tests for the SwiftUI-free macOS shims and Linux installer remain present and pass their fast/default cases.
- Given legacy migration fixtures, when running the Go migration and Linkage tests, then copied native workspace shapes and Linkage preferences remain readable without modifying the source, and terminal workspaces remain separate. The existing Go fixture/interop coverage is preserved.
- Given a built Go CLI, when checking supported adapters, then `scripts/install-macos-url-handler.sh`, `scripts/install-macos-linkage-agent.sh`, `scripts/install-linux-desktop.sh` and `scripts/build-alfred-workflow.sh` remain available, and the macOS shims still forward to the portable CLI without SwiftUI or the retired native executable.
- Given the new decision, then this feature spec and [ADR 032](../adr/032-retire-native-macos-app.md) exist and the ADR index links them; SPEC.md states the native app is retired and terminal-only behavior governs, while historical evidence remains identifiable as historical.

## Design and decisions

The retirement is a repository/product boundary change, not a Go feature change. [ADR 032](../adr/032-retire-native-macos-app.md) records which artifacts are removed and which compatibility surfaces remain. The Go terminal and all platform/CLI behavior are unchanged. The macOS Swift shims under `tui/platform/macos/` are retained because they invoke the portable CLI and are part of the supported URL/Linkage edge; they are not the retired SwiftUI/AppKit application.

No production data or migration sources are touched. Only temporary fixtures in existing Go tests are used.

## Test plan

- Red check before implementation: verify the retired artifacts are still present and active docs still contain native build instructions; observe the check fail for those exact reasons (recorded below).
- Observable checks after implementation: assert those paths are absent, search active docs for stale native build instructions, verify no Markdown links target removed `exports/`/`design-handoff/`, and inspect `git status` for only intended deletions/edits.
- Regression/build checks: run the full Go test suite (`cd tui && go test ./... -count=1`), `go vet ./...`, `go build ./...`, cross-build Darwin/Linux binaries, and run relevant CLI smoke checks in temporary directories.
- Adapter/workflow checks: verify the Alfred workflow build script and macOS adapter build scripts still execute without the native app; keep opt-in GUI LaunchServices checks as existing coverage rather than weakening them.
- Historical doc review: confirm no active doc instructs using removed Swift build/test commands and historical handoff/spec references are clearly superseded where needed.

## Evidence and remaining work

### Red check (observed before deletion)

A pre-implementation repository check failed with:

```text
RED: retired native artifact still present: Sources
RED: retired native artifact still present: Tests
RED: retired native artifact still present: Crow.xcodeproj
RED: retired native artifact still present: Crow-Info.plist
RED: retired native artifact still present: Package.swift
RED: retired native artifact still present: Package.resolved
RED: retired native artifact still present: project.yml
RED: retired native artifact still present: scripts/build-app.sh
RED: retired native artifact still present: exports
RED: retired native artifact still present: design-handoff
RED: active docs still contain native-app build references
RED: retirement spec and ADR are missing as expected
```

### Green verification (observed 2026-12-18)

Repository check after the edits:

```text
GREEN: retired native artifacts absent, active docs updated, retirement spec/ADR present
```

Native app source/test/project/build paths, `exports/` and `design-handoff/` are absent; active docs contain no build/test instructions for the retired app, and no doc links target the removed design directories. The active docs now point to this spec, ADR 032 and terminal-only setup; historical specs/handoffs remain records and their links to the removed design handoff were replaced with retirement notes.

Go checks, from `tui/`:

```text
go test ./... -count=1          # all packages passed (cmd/crow and all internal/platform packages)
go vet ./...                    # pass
go build ./...                  # pass
GOOS=darwin GOARCH=arm64 go build -o <tmp>/crow-darwin-arm64 ./cmd/crow    # pass
GOOS=linux  GOARCH=arm64 go build -o <tmp>/crow-linux-arm64  ./cmd/crow    # pass
GOOS=linux  GOARCH=amd64 go build -o <tmp>/crow-linux-amd64  ./cmd/crow    # pass
```

No Go files were changed; the workspace, migration, Linkage, capture/staging, board, automation and platform tests ran unchanged, preserving legacy fixture/interoperability coverage.

Supported adapter/workflow checks:

- `scripts/install-macos-url-handler.sh` and `scripts/install-macos-linkage-agent.sh` built disposable temp bundles with the bundled `crow` CLI and `CrowBookmarkResolver`; `otool -L` on the URL handler showed no SwiftUI linkage.
- `scripts/install-linux-desktop.sh` dry-run with a temp-built `CROW_CLI` selected both `x-scheme-handler/crow` and `x-scheme-handler/linkage` and quoted the CLI path.
- `scripts/build-alfred-workflow.sh` validated the workflow and rebuilt the archive successfully; the archive bytes changed due to zip metadata/timestamps while source files were unchanged, so the tracked archive was restored to its original content to avoid an unrelated binary diff.

### Limits

- No Go behavior changed; this slice does not add new Go domain behavior and does not validate the Go column work being implemented in parallel.
- Live LaunchServices registration, live Alfred import, real security-scoped bookmark resolution and GUI authoring of the macOS shims remain outside this slice and keep their existing handoff limitations. The opt-in GUI packaging tests are not required to pass in a headless/non-interactive environment; the disposable temp-bundle builds above verify the adapter build path without registering schemes or launching a GUI app.
- Historical specs and handoffs still contain past Swift test/build evidence by design; active docs and the new spec/ADR are authoritative for what can be built now.
- The optional macOS SwiftUI-free shims still require `swiftc` from the Xcode Command Line Tools; the retired native app, its Xcode project and `swift test` are gone.
