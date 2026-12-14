# Feature: External links with Linkage

Status: partially implemented — portable history import, UUID/loop preservation, hotkey preference capture, all four `linkage://` hosts, terminal chooser/history, copy/loop/Inbox actions, explicit relinking, macOS menu-bar/hotkey/launch-at-login adapters and Linux explicit capture adapters; live LaunchServices/hotkey registration and production permission/move verification remain pending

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

### Observed evidence (2026-12-06)

- `swift test` (214 tests, 0 failures) covers v3 and legacy v2 history decoding, UUID and loop preservation, repeat-safe merge with a newer Crow entry winning, `linkage://open?id=` resolution after migration, distinct invalid versus valid-but-unavailable references, moved Finder bookmark resolution, and reading a copied Linkage preferences plist without modifying its bytes.
- Native migration used a copied `Linkage.plist` passed through `CROW_LINKAGE_PLIST`. The real app’s Linkage menu import persisted the entry with its original UUID (`53BAE4F1-…`), plugin/title, both customized hotkey records and the launch-at-login preference into workspace JSON. Re-running import was repeat-safe.
- `build/Crow.app` registers both `crow` and `linkage` URL schemes in its Info.plist. Old `linkage://open?id=…` URLs are parsed against imported history and resolve without relying on path-only identity; opening a reference is a separate user action.
- Standalone Linkage now exposes **Send to Crow Inbox** as action 6 for every supported reference type. It records/reuses the Linkage entry, then opens `crow://add-card` with the title, origin `Linkage`, the `linkage://open?id=…` reference and a stable request id (`linkage-<uuid>-<title hash>`), so replacing the action is idempotent while a changed title can create a new capture.
- Remaining work on the Crow side: this build does not yet implement Linkage’s global capture/history hotkeys, Crow menu-bar capture, action chooser, history browser, Finder/browser/Outlook/Obsidian capture plugins or launch-at-login registration. Standalone Linkage still owns those native capture/hotkey surfaces; its new Send to Crow Inbox action hands captures to Crow. Crow imports and displays hotkey preferences but does not register them as global shortcuts. Native opening of an external reference could not be visually confirmed because this automation session reports no Crow windows.

### Terminal implementation (2026-12-14)

The TUI-only cutover replaces the native Linkage surfaces with portable equivalents, keeping the original Linkage store read-only.

- `tui/internal/linkage` now parses all four hosts (`open`, `capture`, `store`, `history`), applies Linkage's action vocabulary and aliases, records captures repeat-safely by reference, preserves UUIDs and loops, and prepares the five clipboard actions plus Crow's **Send to Inbox**. History search is fuzzy over title, plugin, target and UUID.
- The terminal Linkage screen supports open, direct `1`–`5` actions, an action chooser, `s` Send to Inbox, `/` search, `i` import and explicit relinking. Unavailable, denied and bookmark-only references report distinct reasons with `crow link relink <id> --path <file>` guidance.
- `crow link capture|store|copy|loop|relink|prefs` and `linkage://capture|store|open|history` share the same portable core. A headless capture without an action records the entry and reports how to choose an action; it does not invent a chooser.
- macOS adapters: a SwiftUI-free menu-bar/global-hotkey agent forwards explicit actions and presents a native action chooser after capture; an optional bookmark resolver reopens moved Finder files. Both are built by scripts and are never registered automatically.
- Linux uses an explicit `CROW_LINKAGE_CAPTURE_CMD` JSON adapter, never guesses a browser/client, and relinks moved files by path.

Remaining gaps are recorded in [the terminal Linkage/platform evidence handoff](../handoffs/2026-12-14-terminal-linkage-platform-evidence.md), including live LaunchServices, global-hotkey, permission, Outlook/Obsidian and launch-at-login verification.
