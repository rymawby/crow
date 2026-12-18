# Feature · Crow as a terminal-only application

Status: implemented; native implementation retired 2026-12-18 by [the native app retirement spec](2026-12-18-retire-native-macos-app.md) and [ADR 032](../adr/032-retire-native-macos-app.md)

Date: 2026-12-14

Related: [Product spec](../../SPEC.md), [terminal baseline](2026-12-14-terminal-crow.md), and every feature contract in this directory. Later amendments take precedence.

## Problem and outcome

Use only Crow's Go terminal runtime for everyday Crow workflows on macOS and Linux, including captures made while the terminal UI is closed. Existing Markdown, Obsidian boards, Alfred workflows, and old Linkage references should remain usable.

## Scope and constraints

- Make the terminal app the shipped user interface and entry point. A thin macOS URL-registration bridge or equivalent Linux desktop handler may forward requests to the same portable CLI. Neither launches or depends on the native SwiftUI app. The Swift implementation, native tests and app-only design handoff have been retired; see [the native app retirement spec](2026-12-18-retire-native-macos-app.md) and [ADR 032](../adr/032-retire-native-macos-app.md). The narrow SwiftUI-free macOS platform adapters remain CLI helpers.
- Treat the existing Swift requirements and fixtures as the authority for portable behavior. Translate native gestures and presentation into terminal equivalents. Alfred, LaunchServices, Finder bookmarks and native/global hotkeys need platform-specific adapters. On Linux provide equivalent terminal commands, and report platform-specific operations explicitly.
- Native workspace data can only be imported explicitly into a separate terminal workspace. Original workspace, Markdown, attachment files and Linkage preferences remain intact. Resolve platform-bound bookmarks where supported, and keep unresolved records visible. Never test on production notes or preferences.
- Keep one durable capture destination shared by the TUI and background CLI. Preserve URL, Inbox, staging, Linkage UUID, receipt, attachment, idempotency, authorization and board-write contracts. Do not reuse the native JSON as writable terminal state.

## Behavior and acceptance criteria

- An installed macOS deep-link handler routes old Crow and Linkage URLs without SwiftUI. Alfred title, text, URL and selected-file captures arrive in the same Inbox as portable CLI capture. Captures work with the TUI closed. The Linux path accepts captures through the CLI and registers URL schemes where a desktop dispatcher is available. Incomplete captures remain recoverable.
- The TUI exposes Inbox active/filed history, attachments, both filing destinations, Linkage history import and link opening. Preserve old UUIDs, loop data and hotkey preferences, include unavailable targets, and avoid duplicate notes, Inbox rows or attachments on retry.
- Continue parity for core board and editor workflows, saved filters and standalone views, vault links, keyboard actions, column automations, joined items/prompts, embedded or terminal-native agent sessions, and both manual T3 handoff modes. Keep explicit submission and user-approved script boundaries.
- Every spec has an audit entry citing implemented behavior, test evidence and remaining work. Scope exclusions take explicit product/platform justification. No claim of full cutover until all applicable behavior is tested and a macOS/Linux installation can use the TUI without SwiftUI.
- Preserve this branch's existing uncommitted Go and documentation work. No PR, pushes, app uninstall, production-data changes or live handler registration during development.

## Design and decisions

Use a Go CLI for headless ingress, with platform routing kept at the OS edge. Keep capture state independent of interactive board layout and safely coordinate multiple processes. Keep the device-local platform adapter separate from portable domain rules. Use TDD and ADRs for consequential persistence, process and migration decisions.

## Test plan

Write behavior-first Go tests and observe red before implementation. Exercise migration from disposable copies, closed-UI capture, replay, concurrency, staging and attachment rollback, path authorization, Linkage resolution, guarded filing into both board modes, and the portable workflows listed in the audit. Verify actual user paths on macOS and Linux with fixture data and stubbed external automation and agent providers.

## Evidence and remaining work

The [terminal parity audit](../TERMINAL-PARITY.md) records the product spec and every feature contract. Packaging and installation acceptance is recorded in the [packaging handoff](../handoffs/2026-12-15-terminal-packaging-acceptance-evidence.md). With disposable workspaces and temp app copies, installed macOS and Linux URL delivery, repeat-safe capture and Linkage retries, incomplete-capture recovery, quoted CLI paths and the absence of a SwiftUI process were verified. Default LaunchServices selection and the scheme chooser, live Alfred import, Linkage agent hotkeys/login item/permissions, real security-scoped bookmarks and a full Linux desktop session remain unverified.

The native Swift/AppKit app, Swift package, Xcode project, native tests, native build script and app-only design handoff were removed on 2026-12-18; the portable Go terminal app and thin SwiftUI-free CLI adapters are the maintained implementation. See [the retirement feature spec](2026-12-18-retire-native-macos-app.md), [ADR 032](../adr/032-retire-native-macos-app.md) and its verification evidence.
