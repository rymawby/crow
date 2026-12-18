# Terminal Linkage and platform adapters — implementation evidence

Date: 2026-12-14

Track: TUI-only cutover, Linkage parity and OS-edge adapters.

> Packaging follow-up (2026-12-15): the [packaging acceptance handoff](2026-12-15-terminal-packaging-acceptance-evidence.md) verifies `linkage://store`/`open` forwarding through a temp installed bundle, repeat-safe history, and no SwiftUI linkage or process. Live registration/default selection, the agent hotkeys/login item and real capture permissions remained unverified.
>
> Historical note (2026-12-18): the macOS Swift helpers, menu-bar/hotkey agent, bookmark resolver and their installers documented below were removed by [ADR 033](../adr/033-retire-native-macos-app.md) in the Go-only cleanup. Commands and results below are retained as past evidence, not active installation instructions; portable Linkage actions, Go platform packages and the external resolver hook remain.

Owned paths: `tui/internal/linkage`, `tui/internal/ui/linkage.go`, new Linkage UI tests, `tui/platform/clipboard`, `tui/platform/capture`, `tui/platform/bookmarks`, macOS shim/agent/resolver sources, URL installer scripts, and the existing `runLink` / Linkage branch of `runHandleURL` in `tui/internal/cli`.

Not changed: `runCapture`, automation flags, native SwiftUI app sources, production notes, workspaces or preferences, URL/LaunchServices registration, global hotkeys, login items, git history. No commit, push or PR.

## Test-first red evidence (observed before implementation)

Typed stubs compiled and returned zero values, so the first failures were assertions rather than missing symbols.

```text
cd tui && go test ./internal/linkage ./platform/... -count=1
--- FAIL: TestParseActionAcceptsLinkageVocabulary
    action_test.go:41: ParseAction("folder") = "", false; want "copyFolder", true
    action_test.go:46: ParseAction("6") accepted an unknown action
--- FAIL: TestCopyProducesExactClipboardPayloadsAndFolderEntry
    action_test.go:73: copy linkage = linkage.CopyResult{Entry:{ID:""...}}
--- FAIL: TestRecordDeduplicatesByReferenceAndPreservesUUIDAndLoops
    action_test.go:123: first record = []linkage.Entry(nil), ..., false
--- FAIL: TestLoopUsesIDURLFromRawOrMarkdownClipboard
    action_test.go:156: "linkage://open?id=..." target = ""
--- FAIL: TestParseURLCoversOpenCaptureStoreAndHistory
    request_test.go:20: open = linkage.URLRequest{Kind:""...}, <nil>
--- FAIL: TestDescribeWithResolvesABookmarkOnlyWhenTheStoredPathIsGone
    bookmark_test.go:35: resolved = ..., Available:false, Problem:"The linked file could not be found."
--- FAIL: TestRelinkKeepsUUIDAndLoopsButReplacesTheStoredTarget
    bookmark_test.go:101: relinked reference = {path:".../gone.md", bookmark:"..."}
--- FAIL: TestConfiguredCaptureCommandParsesReferenceJSON
    capture_test.go:49: configured provider is nil
--- FAIL: TestMacUsesPbcopyAndPbpaste
    clipboard_test.go:35: no system clipboard tool was found
--- FAIL: TestHelperResolvesBookmarkData
    bookmarks_test.go:36: resolve = "", <nil>
```

## Green verification

```text
cd tui
gofmt -l .                                  # no output
go vet ./...                                # pass
go test ./... -count=1                      # all packages ok, 393 test functions run
go test -race ./... -count=1                # all packages ok
GOOS=linux GOARCH=amd64 go build ./cmd/crow # pass
GOOS=linux GOARCH=arm64 go build ./cmd/crow # pass
go build ./cmd/crow                         # darwin/arm64, --version -> crow terminal 0.2.0
```

New/updated Go tests cover:

- `internal/linkage`: Linkage action vocabulary/aliases, exact linkage/Markdown/file-URL payloads, folder entries, Finder-only enforcement, repeat-safe recording with UUID/loop preservation, bidirectional loops from raw and Markdown clipboard text, fuzzy search ranking, `open/capture/store/history` parsing and rejection, URL builders, bookmark resolution with injected resolver, actionable missing/denied/bookmark-only reasons, explicit relinking, and `Send to Inbox` request IDs.
- `platform/clipboard`: macOS `pbcopy`/`pbpaste`, Linux `wl-copy`/`wl-paste` then `xclip`, missing-tool guidance, exact stdin preservation.
- `platform/capture`: explicit Linux JSON command adapter, flat and plugin-shaped references, malformed output, fixed macOS Finder/browser scripts, unknown bundle `ErrNoPlugin`, Automation denial guidance, Obsidian/Outlook clipboard fallbacks without guessing.
- `platform/bookmarks`: no resolver without explicit configuration, helper invocation, relink guidance on failure.
- `internal/ui`: Linkage search and copy, chooser availability, direct loop shortcut, stable Send to Inbox, relink prompt, bookmark-based open, missing-reference guidance, preserved hotkey/launch preferences.
- `internal/cli`: capture/store/copy/loop/relink/prefs, injected clipboard/capturer/bookmark resolver, handle-url capture/store/open, Finder-only action rejection, exact agent hotkey output.

## Platform adapter compilation

```text
swiftc -typecheck -framework AppKit -framework Carbon tui/platform/macos/CrowLinkageAgent.swift   # pass
swiftc -typecheck -framework Foundation tui/platform/macos/CrowBookmarkResolver.swift            # pass
swiftc -typecheck -framework AppKit -framework Carbon tui/platform/macos/CrowURLHandler.swift    # pass
plutil -lint tui/platform/macos/CrowLinkageAgentInfo.plist tui/platform/macos/Info.plist        # OK
bash -n scripts/install-macos-linkage-agent.sh scripts/install-macos-url-handler.sh scripts/install-linux-desktop.sh
```

With `CROW_WORKSPACE_PATH` pointed at a disposable fixture, both macOS installers were built into a temporary directory:

```text
build/Crow URL Handler.app/Contents/MacOS/{crow,CrowURLHandler,CrowBookmarkResolver}
build/Crow Linkage Agent.app/Contents/MacOS/{crow,CrowLinkageAgent,CrowBookmarkResolver}
bundled crow --version -> crow terminal 0.2.0
```

They were **not** registered with LaunchServices, copied to `~/Applications`, loaded as a login item, or launched. A build-only agent run writes no `LinkageAgent.json`; config is written only with `--install`, `--login-item` or `--write-config`. The verification run initially wrote that file from the fixture and it was removed; no pre-existing production file was overwritten.

## CLI and PTY evidence

Fixture: a disposable XML plist with three v3 entries, two looped UUIDs, customized ⌘⇧C/⌘⇧L hotkeys and `launchAtLogin=true`. Import and CLI paths:

```text
crow link import --plist fixtures/Linkage.plist   -> Imported 3 Linkage entries (3 new).
crow link list                                    -> UUID, title, available/unavailable rows
crow link prefs                                   -> capture ⇧⌘C · history ⇧⌘L · launchAtLogin true
crow link prefs --agent                           -> --capture-keycode 8 --capture-modifiers 1179648 ...
crow link relink B3B2…0002 --path notes.md        -> UUID and loops kept
crow handle-url linkage://history                 -> exit 1 with ctrl+l guidance
crow link capture                                 -> exit 1; unknown frontmost app reported as no plugin
crow handle-url linkage://store?...copyFolder     -> exit 1; Finder-only action rejected for a URL
```

`link capture` on macOS returned `no Linkage plugin can capture the frontmost app: com.t3tools.t3code`; this exercised the no-plugin error path only. No Finder/browser selection was captured.

A stdlib Python PTY harness ran the macOS ARM64 binary at 100×30 with disposable workspace/staging/attachment paths and `NO_COLOR=1`:

```text
{'screen': True, 'file': True, 'url': True, 'loops': True, 'prefs': True,
 'search_count': True, 'search_result': True, 'search_cleared': True,
 'chooser': True, 'finder_only_disabled': True, 'relink_offered': True,
 'send_inbox': True, 'no_panic': True}
```

The transcript showed the Linkage screen with imported titles, both loop directions, preserved hotkeys and launch-at-login, fuzzy search narrowing to `1 of 3`, Escape clearing the search, the action chooser (including the Finder-only folder item disabled for a URL), and Send to Inbox reporting `Captured to Inbox` then `That capture already exists` on repeat. Relinking is covered by the UI test for an unavailable Finder entry; the chooser offers it only when the reference is unavailable. A second launch with `CROW_START_SCREEN=linkage` opened the Linkage screen directly.

## Requirements status and exact gaps

Implemented and directly tested:

- All four `linkage://` hosts share `internal/linkage`: open resolves preserved UUIDs, store records URL/path references with optional title/action, capture routes through an injected frontmost-app adapter, history reports terminal guidance headlessly.
- Terminal Linkage history: fuzzy search, open, direct 1–5 actions, action chooser, Send to Inbox, relinking, import, workspace persistence.
- Copy linkage/Markdown/containing-folder/file, loop-to-clipboard, and explicit actionable clipboard failures.
- UUID, loop and hotkey/launch preference preservation through import, merge, relink and repeated captures.
- Portable `crow link capture|store|copy|loop|relink|prefs` and handle-url routing with injected adapters.
- SwiftUI-free macOS URL shim with bundled bookmark resolver; separate AppKit menu-bar agent with action chooser, configurable Carbon hotkeys, history launch via Terminal and optional LaunchAgent installer.
- Linux explicit capture provider contract, clipboard tool order, relink path and desktop-entry dry run.

Not implemented or not verified:

- No LaunchServices registration or real `open "linkage://…"`/`"crow://…"` delivery was exercised. Warm/cold launch and the macOS scheme chooser remain unverified.
- The menu-bar agent was compiled and typechecked, but not launched. Carbon hotkey registration, menu interaction, Automation/Accessibility prompts, LaunchAgent load/unload and login behavior remain unverified.
- Frontmost capture was tested only with injected script output. Finder, Safari/Chrome/Arc/Edge/Brave, classic/New Outlook and Obsidian were not exercised against real applications. Outlook and Obsidian rely on clipboard fallbacks and explicit permission guidance.
- The bookmark resolver was compiled and tested through a fake resolver, but not against a real security-scoped bookmark or a moved file. Without `CROW_BOOKMARK_RESOLVER`, records stay unresolved with relink guidance.
- Clipboard actions were tested with fakes. Real `pbcopy`/`wl-copy`/`xclip` execution was not exercised. **Copy file** puts a `file://` URL on the text clipboard; it does not reproduce Linkage's pasteboard file promise.
- Linux desktop registration and a real desktop dispatcher were not installed or exercised. Linux has no global hotkey/menu-bar equivalent; capture requires `CROW_LINKAGE_CAPTURE_CMD`.
- The headless `link capture` without `--action` records the entry and prints guidance; it does not present a terminal prompt. The macOS agent presents its own native chooser. With the TUI foregrounded, the portable capturer correctly sees the terminal app rather than the previous app.
- `linkage://history` cannot open the TUI from a headless handler; it exits with `ctrl+l` guidance. The agent's history item opens Terminal at the Linkage screen.
- Live URL default-app state, production preferences and standalone Linkage ownership conflicts were not inspected. The spec's actionable "quit standalone Linkage/choose Crow" guidance is reported by the agent/CLI messages but not resolved automatically.
- No distribution signing, notarization, Homebrew formula or Linux package was added. The macOS apps are ad-hoc signed only by the build scripts.

## Exact user paths to re-verify interactively

1. Build and install the URL shim, select it for both schemes, then open an old `linkage://open?id=…` from Finder/Obsidian and a `crow://add-card?title=…` URL while Crow is closed.
2. Build/install the Linkage agent with customized hotkeys and a login item; verify ⌘⇧C capture from Finder and each browser, the native chooser, copy/loop/Send to Inbox, then deny and re-grant Automation to check messages.
3. Import a Finder bookmark, move the file, and verify opening through the shim's bundled resolver and through `crow link relink`.
4. Run the Linux desktop dry run, install explicitly on a disposable account, deliver both schemes, and test `CROW_LINKAGE_CAPTURE_CMD`, wayland/X11 clipboard, and relinking.
