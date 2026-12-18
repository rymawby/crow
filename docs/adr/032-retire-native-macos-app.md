# 032 — Retire the native macOS Swift/AppKit app and native tests

Status: accepted

Date: 2026-12-18

Supersedes the native SwiftUI/AppKit product decision in [ADR 005](005-native-ui-and-locks.md) (while retaining its development fixture lock provider) and the statement in [ADR 013](013-terminal-workspace-and-coordination.md) that the macOS app remains the native surface. It also supersedes the instruction in [the TUI-only cutover spec](../specs/2026-12-14-tui-only-cutover.md) to preserve the Swift implementation as reference code. The terminal workspace, coordination, ingress, adapter and migration decisions in ADRs 013, 014, 015, 022 and later records remain in force.

## Context

Crow's terminal runtime under `tui/` now owns the supported macOS/Linux workflow: Markdown projection, guarded and revision-checked file writes, standalone Obsidian Kanban boards, Inbox capture and filing, Alfred capture through the portable CLI, Linkage import/actions, T3 handoff, column automation, detached Neovim/agent sessions and the Inbox dashboard. Its workspace is deliberately separate from the legacy native JSON; existing native workspaces and Linkage preferences are imported explicitly from copied files.

The retired native Swift/AppKit app still lived in the repository beside the Go module. Keeping its Swift package, Xcode project, native tests, native build script and app-only design export leaves stale setup instructions, suggests a second shipped front end and creates maintenance and toolchain expectations that the supported product no longer has. Some thin macOS Swift shims are different: they are bounded OS adapters that forward explicit URL/Linkage operations to the portable `crow` CLI and do not implement Crow's app UI or file logic.

## Decision

1. Remove the native app implementation, native build and packaging, and native tests from the repository: `Sources/`, `Tests/`, `Crow.xcodeproj/`, `Crow-Info.plist`, `Package.swift`, `Package.resolved`, `project.yml` and `scripts/build-app.sh`.
2. Remove the app-only visual export and design-study assets (`exports/` and `design-handoff/`). Prism styling remains implemented in Go for the terminal; the removed handoff remains available only in git history.
3. The standalone Go module under `tui/` is the sole maintained front end and domain runtime on macOS and Linux. Its TUI and headless commands share the terminal workspace. This decision changes no Go behavior, schema or column semantics.
4. Keep the minimal SwiftUI-free platform adapters under `tui/platform/macos/` (`CrowURLHandler`, `CrowLinkageAgent`, `CrowBookmarkResolver`) and their installers. They are optional OS-edge helpers that invoke the portable CLI, require only `swiftc` from the Xcode Command Line Tools when installed, and are not the retired native app. Keep the Linux desktop installer/entry.
5. Keep the Alfred workflow source, tracked `.alfredworkflow` archive and build script; it already sends captures to the portable CLI. Keep the portable CLI platform and packaging tests, including checks that the URL handler forwards URLs without launching a native app or linking SwiftUI.
6. Keep explicit read-only migration compatibility: copied legacy workspace JSON remains importable through `crow migrate-native`, and Linkage preferences through `crow link import`. Go fixture and interop tests for native workspace shapes, captured attachments, duplicate headings, revisions and locks remain. Legacy native JSON is never used as writable terminal state.
7. Update active contributor and user documentation (`AGENTS.md`, `README.md`, `SPEC.md`, `docs/ARCHITECTURE.md`, `docs/FEATURES.md`, `docs/TERMINAL-PARITY.md`) to describe the terminal-only repository, record the retirement in a feature spec and amend conflicting product language. Historical feature specs, ADRs and handoff evidence remain historical records; they may mention old Swift tests/builds where they document past evidence, but must not be presented as active build instructions. Remove dead links to the retired visual export.
8. Do not touch user notes, real workspaces, Linkage preferences, installed handlers, real Alfred workflows or Go column work.

## Consequences

- Contributors and users no longer build or test a Swift package, Xcode project or `Crow.app`; `swift test`, `xcodebuild` and `scripts/build-app.sh` are not supported workflows.
- The Go terminal binary is required for interactive Crow workflows on macOS and Linux. Optional macOS URL/menu-bar integration still builds the narrow portable-CLI shims with `swiftc` when a user chooses to install that adapter.
- Existing terminal workspaces, standalone boards, Inbox records, Linkage history, automation rules, Alfred captures and migration fixtures keep working without a native runtime.
- The legacy SwiftUI accessibility/UI verification record is historical. Active verification is Go behavior tests, platform packaging tests and disposable PTY fixtures, with the remaining platform limits documented in the terminal specs and handoffs.
- Removing source and design files is destructive only to repository history at HEAD; git retains the prior implementation and handoff for reference.
