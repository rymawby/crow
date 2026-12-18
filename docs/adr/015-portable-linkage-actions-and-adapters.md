# 015 — Portable Linkage actions and explicit platform adapters

Date: 2026-12-14

Status: accepted; the macOS SwiftUI-free URL shim, AppKit menu-bar/hotkey agent and bundled bookmark resolver described below were removed by [ADR 033](033-retire-native-macos-app.md) on 2026-12-18. Portable Linkage actions, Linux adapters and explicit relink guidance remain in force; macOS has no bundled global-hotkey or menu-bar installer.

Related: [014 — Portable terminal ingress, capture receipts and native migration](014-terminal-ingress-and-migration.md), [010 — URL capture, Inbox, column automations and Linkage](010-url-capture-inbox-automations.md), [the Linkage contract](../specs/2026-12-04-linkage-integration.md).

## Context

ADR 014 kept Linkage's action chooser, clipboard copy actions, frontmost-app capture, global hotkeys, menu-bar item, bookmark resolution and launch-at-login native-only. The TUI-only cutover now requires those user paths in the portable runtime, or an explicit statement of the platform limit. Linkage's persisted UUIDs, loops and hotkey records must stay usable.

## Decision

- `internal/linkage` owns URL parsing for `open`, `capture`, `store` and `history`, the five Linkage actions, repeat-safe history recording, loop union and fuzzy search. It stays free of Bubble Tea and OS calls.
- Clipboard, frontmost-app capture and bookmark resolution are interfaces in `internal/linkage`. Implementations live under `platform/` and are injected by the CLI/TUI. Tests use fakes; no test reads a real clipboard, application, permission or preference.
- macOS keeps a SwiftUI-free URL shim as the only LaunchServices handler. A separate AppKit menu-bar agent registers the imported keycode/modifier pairs, offers explicit capture actions with a native chooser and can be installed as a LaunchAgent. A small Foundation helper resolves security-scoped bookmarks when `CROW_BOOKMARK_RESOLVER` points at it.
- Linux accepts capture only through an explicit `CROW_LINKAGE_CAPTURE_CMD` JSON adapter. Crow does not guess a browser, client or frontmost app. Clipboard tools are selected explicitly in order (`wl-copy`/`wl-paste`, `xclip`, `xsel`).
- A moved file is recovered explicitly with `crow link relink <id> --path <file>`, preserving UUID and loops. Without a bookmark resolver, records stay visible and unresolved rather than being dropped or silently rewritten.
- Registration stays an explicit installer action. Development and tests never register URL schemes, load login items, register hotkeys or modify production preferences.

## Consequences

- Portable actions cover more of Linkage than ADR 014, but the native chooser and automation prompts are now produced by a small AppKit agent, not the terminal UI. A TUI running in the foreground cannot itself be the frontmost capture source.
- Bundle identifiers, AppleScript dictionaries and permission prompts remain macOS-specific and are verified only by compilation plus injected-script tests until a signed interactive run occurs.
- Bookmark data still is not decoded in Go; the helper is an additional binary and must be deployed with the shim or configured explicitly.
- Linux has no global hotkey or menu-bar equivalent; history remains a TUI action and capture requires a user-supplied adapter.
- Installed applications must still be built, signed and registered by the user. This decision does not claim live installation verification.
