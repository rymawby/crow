# Feature: External links with Linkage

Status: specified, implementation pending

Date: 2026-12-04

Related: [URL capture](2026-12-04-add-card-url-scheme.md), [Inbox](2026-12-04-inbox.md), and the Linkage source checkout at `/Users/rymawby/Projects/tiny-tools/linkage`.

## Problem and outcome

Crow replaces standalone Linkage for external capture and opening. Bring its features into Crow so users can capture references outside Crow and attach them to incoming cards. A file location in a capture URL is a Linkage reference.

## Scope and constraints

Use Linkage's README and implementation as the behavior reference. The import covers its configurable global capture and history hotkeys (defaults **⌘⇧C** and **⌘⇧L**), native action chooser, searchable history, Finder, browser, Outlook and Obsidian plugins, copy actions, loops, and `linkage://` capture, store, open and history operations. Expose the existing capture and history actions in a Crow menu-bar item and preserve the launch-at-login preference where macOS permits. Crow takes over existing `linkage://` URLs and imports Linkage history, loops and hotkey preferences. Preserve stored UUIDs so links already copied into other apps keep resolving. Preserve Finder bookmark behavior and honor macOS permission prompts.

## Behavior and acceptance criteria

- A capture hotkey acquires the supported frontmost app's selection and opens the chooser. The history hotkey opens the keyboard-navigable history experience.
- A Linkage reference attached to an Inbox card persists and can be opened through the corresponding plugin on explicit user action.
- Given a moved Finder file whose bookmark still resolves, the reference opens the moved file. Missing files, unsupported sources and denied permissions have distinct feedback.
- Permission to open a reference does not itself authorize writing its target.

## Design and decisions

Use Linkage's chooser and history as interaction references and Crow's Prism handoff where embedded in Crow. Offer an explicit, repeat-safe import. Read the original store without modifying it, preserve UUIDs and loops, merge by UUID without overwriting newer Crow entries, and report unresolved bookmarks for user relinking. Show actionable feedback if standalone Linkage still owns a hotkey or URL registration and direct the user to quit it and choose Crow as handler as needed. Add **Send to Inbox** as a separate chooser action that uses the same capture pipeline.

## Test plan

Write failing reference and URL round-trip tests first. Use isolated Linkage history plus disposable Crow and Finder fixtures. Verify hotkeys, permission failures, opening a moved file, native URL delivery and migration from standalone Linkage, including old URLs and customized hotkeys.

## Evidence and remaining work

Inspected Linkage's README, URL handler and default hotkey settings. Compatibility, migration and native integration are pending.
