# Feature: Retire the native macOS Swift/AppKit app and macOS helper adapters

Status: implemented

Date: 2026-12-18

Related: [Product spec](../../SPEC.md), [ADR 033](../adr/033-retire-native-macos-app.md), [TUI-only cutover](2026-12-14-tui-only-cutover.md), [terminal baseline](2026-12-14-terminal-crow.md), [Inbox default and board layout](2026-12-15-terminal-inbox-default-and-board-layout.md) and [terminal parity audit](../TERMINAL-PARITY.md).

## Problem and outcome

Crow's supported runtime is the Go terminal app under `tui/` on macOS and Linux. The repository previously retired the native Swift/AppKit app, then still carried SwiftUI-free AppKit/Foundation URL-handler, Linkage menu-bar/hotkey agent and bookmark-resolver helpers with macOS app-bundle installers and packaging tests. Those helpers kept `swiftc`/Xcode Command Line Tools requirements and macOS app packaging in a Go-only repository.

Finish the Go-only cleanup: remove the native app artifacts and all remaining Swift/AppKit URL, bookmark, Linkage app helpers, their installers and native/macOS packaging tests. Preserve the portable Go TUI/CLI on macOS and Linux, compatible Go imports and platform packages, Alfred capture through the CLI, the Linux desktop entry/installer, explicit external adapter hooks and explicit read-only import of legacy workspace/Linkage files.

## Scope and constraints

- In scope: delete the native app sources, Swift package and resolved dependencies, Xcode project and project generation definition, app Info.plist, native app tests, native app build script, app-only design handoff/assets and obsolete Swift/Xcode ignore rules; delete `tui/platform/macos/` (`CrowURLHandler`, `CrowLinkageAgent`, `CrowBookmarkResolver` and plists); delete `scripts/install-macos-url-handler.sh`, `scripts/install-macos-linkage-agent.sh`, `tui/platform/install/macos_packaging_test.go` and the Linkage login-item removal test; update active docs and product-spec amendments to disclose user-facing removals; record the decision as ADR 033 without colliding with the existing name-binding ADR 032.
- Out of scope: changing Go TUI/CLI behavior, workspace schema, column semantics or Go production code; changing Alfred workflow behavior or the tracked archive; changing Linux desktop installer behavior; removing Go platform packages or their import paths (`bookmarks`, `capture`, `clipboard`); removing portable commands, flags or legacy migration support; touching real notes, workspaces, preferences, installed handlers/apps or a live Alfred workflow.
- Existing behavior and compatibility: `crow migrate-native <copy>` and `crow link import --plist <copy>` keep reading copied legacy data read-only. The terminal workspace remains a separate versioned JSON file. The portable CLI still exposes `handle-url`, `capture-url`, `capture`, `link` and `linkage` commands on macOS and Linux. `CROW_LINKAGE_CAPTURE_CMD` remains the explicit capture adapter hook and `CROW_BOOKMARK_RESOLVER` remains an explicit hook for a user-supplied external bookmark resolver; no resolver binary is bundled. Alfred uses the portable CLI through `CROW_CAPTURE_CLI`; the Linux desktop entry/installer remains.
- User-facing removals disclosed in docs: no maintained Crow installer registers a macOS `crow://`/`linkage://` LaunchServices handler, menu-bar item, global hotkey, login item or bundled bookmark resolver. Imported Linkage hotkey preferences remain visible through `crow link prefs`/migration but are not registered globally. Already-installed old apps or third-party handlers are not deleted or changed.
- Historical records: existing feature specs, ADRs and handoff evidence are retained as history. They may mention past `swift test`, `xcodebuild`, `Crow.app`, `scripts/build-app.sh`, macOS helper installers or installed app-bundle checks; they are not active build/installation instructions and are not rewritten as if those components never existed. Notes on the packaging and Linkage handoffs identify removed macOS helper evidence as historical. Links to removed design/helper files are repaired or clarified.

## Behavior and acceptance criteria

- Given the repository checkout, when inspecting tracked files, then no native app or Swift helper artifacts remain: `Sources/`, `Tests/`, `Crow.xcodeproj/`, `Crow-Info.plist`, `Package.swift`, `Package.resolved`, `project.yml`, `scripts/build-app.sh`, `exports/`, `design-handoff/`, `tui/platform/macos/`, `scripts/install-macos-url-handler.sh`, `scripts/install-macos-linkage-agent.sh` and `tui/platform/install/macos_packaging_test.go` are absent, and no Swift files remain.
- Given the repository, when reading active contributor/user docs (`AGENTS.md`, `README.md`, `SPEC.md`, `docs/ARCHITECTURE.md`, `docs/FEATURES.md`, `docs/TERMINAL-PARITY.md`, `tui/platform/README.md`, `alfred/CrowCapture/README.md`, the TUI-only cutover spec and this spec), then they describe the Go terminal app as the maintained front end, disclose the macOS URL handler/menu-bar/hotkey/login-item/bookmark-helper removals, contain no active instructions to build/test the native Swift app or macOS helper installers, and identify removed macOS bundle evidence as historical.
- Given the removal, when checking links in docs, then no active or historical doc links to the removed `exports/`, `design-handoff/` or `tui/platform/macos/` files. Alfred notes direct users to `CROW_CAPTURE_CLI` and state that an unset CLI needs a user-supplied `crow://` handler.
- Given the decision records, then [ADR 033](../adr/033-retire-native-macos-app.md) is the retirement ADR and the ADR index links it; [ADR 032](../adr/032-name-based-automation-bindings.md) remains the name-based automation binding ADR with its references intact; no link points to the old `032-retire-native-macos-app.md` path.
- Given the terminal module, when running `cd tui && go test ./... -count=1`, `go vet ./...`, `go build ./...` and Darwin/Linux cross-builds, then all pass without Go production-code or import changes. Linux installer tests remain and macOS app-bundle packaging/login-item tests are gone.
- Given legacy migration fixtures, when running the Go migration and Linkage tests, then copied native workspace shapes and Linkage preferences remain readable without modifying the source, and terminal workspaces remain separate.
- Given a built Go CLI and repository edge scripts, then `scripts/install-linux-desktop.sh` and `scripts/build-alfred-workflow.sh` remain available and functional; the Go platform packages (`platform/bookmarks`, `platform/capture`, `platform/clipboard`, `platform/install`) keep their import paths and fast tests.

## Design and decisions

The cleanup is a repository/product boundary change, not a Go feature change. [ADR 033](../adr/033-retire-native-macos-app.md) records which artifacts are removed, which compatibility surfaces remain and why, and supersedes the macOS helper adapter provisions in ADRs 014 and 015 and the previously retained adapter instructions in the TUI-only cutover spec. The Go terminal, portable CLI, Linux desktop entry and Alfred CLI workflow are unchanged. The Go bookmark package stays as an explicit resolver hook rather than being removed with the Swift resolver binary.

No production data or migration sources are touched. Only temporary fixtures in existing Go tests are used.

## Test plan

- Red check before implementation: verify the remaining Swift helpers, installer scripts, macOS packaging test and duplicate retirement ADR are present; observe the check fail for those exact reasons (recorded below).
- Observable checks after implementation: assert those paths are absent, search active docs for stale removed-adapter instructions and claims, verify ADR 033 exists and ADR 032 name-binding references are unchanged, and inspect `git status` for only intended deletions/edits.
- Regression/build checks: run the full Go test suite (`cd tui && go test ./... -count=1`), targeted race tests, `go vet ./...`, `go build ./...`, Darwin/Linux cross-builds and focused Linux installer tests.
- Adapter/workflow checks: verify the Alfred workflow build script still executes; verify only the Linux installer remains among OS desktop installers; keep Go platform package tests.
- Historical doc review: confirm no active doc instructs using removed Swift/macOS helper build or install commands and historical handoff/spec references are clearly superseded where needed.

## Evidence and remaining work

### Red checks (observed before deletion)

First retirement slice:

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

Go-only cleanup slice:

```text
RED: present tui/platform/macos/CrowURLHandler.swift
RED: present tui/platform/macos/CrowLinkageAgent.swift
RED: present tui/platform/macos/CrowBookmarkResolver.swift
RED: present tui/platform/macos/Info.plist
RED: present tui/platform/macos/CrowLinkageAgentInfo.plist
RED: present scripts/install-macos-url-handler.sh
RED: present scripts/install-macos-linkage-agent.sh
RED: present tui/platform/install/macos_packaging_test.go
RED: present docs/adr/032-retire-native-macos-app.md
KEEP: name binding ADR 032 present
```

### Green verification (observed 2026-12-18)

Native app source/test/project/build paths, `exports/`, `design-handoff/`, `tui/platform/macos/`, both macOS helper installers, `tui/platform/install/macos_packaging_test.go` and the login-item removal test are absent. The old `032-retire-native-macos-app.md` path is absent while `032-name-based-automation-bindings.md` remains; retirement links point to `033-retire-native-macos-app.md`. No Swift files remain. Active docs disclose the user-facing macOS URL handler, menu-bar/global-hotkey agent, launch-at-login and bundled bookmark-resolver removals, describe the Go CLI/Linux desktop/Alfred CLI/external-hook surfaces that remain, and mark removed macOS bundle checks as historical.

Go checks, from `tui/`:

```text
go test ./... -count=1          # all packages passed (cmd/crow, internal/* and platform/*)
go test ./platform/install -count=1 -v
  PASS: TestLinuxInstallerFindsDocumentedBuildOutput
  PASS: TestLinuxInstallerQuotesCLIAndRegistersBothSchemes
go test -race ./platform/... ./internal/linkage ./internal/cli -count=1  # pass
go vet ./...                    # pass
go build ./...                  # pass
GOOS=darwin GOARCH=arm64 go build -o <tmp>/crow-darwin-arm64 ./cmd/crow    # pass
GOOS=linux  GOARCH=arm64 go build -o <tmp>/crow-linux-arm64  ./cmd/crow    # pass
GOOS=linux  GOARCH=amd64 go build -o <tmp>/crow-linux-amd64  ./cmd/crow    # pass
```

No Go production files were changed; platform package import paths (`platform/bookmarks`, `platform/capture`, `platform/clipboard`, `platform/install`), CLI behavior and fixture/interoperability tests remain intact. Only the macOS packaging test file and the removed Linkage login-item test were deleted from the test suite.

Edge script checks:

- `bash -n scripts/install-linux-desktop.sh scripts/build-alfred-workflow.sh` passed.
- `scripts/build-alfred-workflow.sh` validated the workflow and rebuilt `alfred/Crow Capture.alfredworkflow`; because zip metadata changed the tracked archive bytes, the archive was restored to its original content to avoid an unrelated binary diff.
- The Linux installer tests above cover the documented `build/crow-terminal` fallback, quoted CLI paths and both MIME scheme defaults in disposable directories.

### Limits

- No Go runtime behavior changed; this slice does not add new Go domain behavior and does not validate Go board/automation work being implemented in parallel.
- There is no maintained macOS LaunchServices handler, menu-bar agent, global hotkey/login-item installer or bundled bookmark resolver. Live third-party macOS handler wiring, real external bookmark resolution, live Alfred import, Linux desktop-session dispatch and GUI permission flows remain unverified and are documented platform limits.
- Historical specs, ADRs and handoffs still contain past Swift test/build, macOS app-bundle and helper-installer evidence by design; active docs and ADR 033 are authoritative for what remains supported.
- No real notes, workspaces, preferences, installed handlers/apps or live Alfred workflows were modified or deleted.
