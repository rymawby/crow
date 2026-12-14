# Platform adapters for Crow

Crow's portable Go runtime owns capture, Linkage history, clipboard actions and
URL parsing. These thin adapters only touch operating-system surfaces; none
starts SwiftUI or writes notes. Development tests use injected fakes and never
register URL schemes, load login items or read the real clipboard.

## macOS URL routing

```sh
scripts/install-macos-url-handler.sh            # build only, not registered
scripts/install-macos-url-handler.sh --register # explicitly refresh LaunchServices
```

`build/Crow URL Handler.app` contains a SwiftUI-free AppKit `CrowURLHandler`,
the portable `crow` binary and `CrowBookmarkResolver`. It forwards `crow://` and
`linkage://` to `crow handle-url`. The shim sets `CROW_BOOKMARK_RESOLVER` to the
bundled resolver so imported Finder bookmarks can reopen moved files.

LaunchServices does not inherit the shell environment. The bundled `crow` is
therefore the normal CLI; `CROW_CLI` only applies when the handler is launched
with that variable in its environment (for example a direct launch or
`launchctl setenv`). A launch with no URL exits after five idle seconds, so the
installer's "open it once" registration step does not leave an invisible
accessory process running.

## macOS menu bar, hotkeys and launch at login

```sh
scripts/install-macos-linkage-agent.sh                    # build only
scripts/install-macos-linkage-agent.sh --install          # copy to ~/Applications
scripts/install-macos-linkage-agent.sh --install --login-item
scripts/install-macos-linkage-agent.sh --remove-login-item
```

`build/Crow Linkage Agent.app` is an AppKit menu-bar agent. It offers explicit
capture actions (copy linkage, Markdown, containing folder, file, loop, Send to
Inbox) and a history item that opens the TUI at the Linkage screen. It reads
custom keycode/modifier pairs from
`~/Library/Application Support/Crow/LinkageAgent.json`, written from
`crow link prefs --agent-json` during explicit installation. Defaults are
⌘⇧C for capture and ⌘⇧L for history. The config-writing command inherits the
calling shell; a login-item launch does not, so the agent reads the default
workspace.

Automation permission is requested by macOS the first time; denial is reported
with the exact System Settings path. The agent does not register URLs itself
(the URL shim remains the single handler) and does not grant permissions.

## macOS bookmark helper

`CrowBookmarkResolver <base64-bookmark>` resolves one security-scoped bookmark
and prints its path. Set `CROW_BOOKMARK_RESOLVER` to its absolute path outside
the bundled apps. Without a resolver, bookmarks stay visible and Crow reports
the entry as unresolved with `crow link relink <id> --path <file>` guidance.

## Linux

```sh
scripts/install-linux-desktop.sh            # dry run: prints the entry and commands
scripts/install-linux-desktop.sh --install  # writes the user entry and xdg-mime defaults
```

Without `CROW_CLI` the installer uses `build/crow-terminal`, then `build/crow`,
then `crow` on PATH. The entry selects Crow for `x-scheme-handler/crow` and
`x-scheme-handler/linkage`. Linux has no portable frontmost-app query or global
hotkey registration. Capture uses an explicit adapter:

```sh
CROW_LINKAGE_CAPTURE_CMD="/path/to/capture-adapter --json" crow link capture --action copyLinkage
```

The adapter prints either `{"pluginID":"url","payload":{...}}` or a flat
`{"url":…,"path":…,"title":…}` object. Crow does not guess a browser or client.
Clipboard actions use `wl-copy`/`wl-paste`, then `xclip`, then `xsel`; a missing
tool reports an installation hint. Moved files are recovered explicitly with
`crow link relink <id> --path <file>`, preserving the UUID and loops.

Load `platform/macos/Info.plist` or the desktop template only through the
scripts so the CLI path and executable bit are set. Never register schemes or
hotkeys during development tests.

## Verified installation paths and limits

`tui/platform/install` holds fast installer tests and opt-in macOS tests
(`CROW_PACKAGING_TESTS=1`). The macOS tests build disposable, uniquely
identified app copies and deliver URLs with `open -a`; they do not register a
scheme or change the default handler. The Linux checks use a disposable
container, a private HOME/XDG tree, `gio open` and no network.

Verified: exact URL forwarding (including nested `linkage://` and literal plus),
repeat-safe capture with `requestId`, repeat-safe Linkage store/open, incomplete
capture recovery, a CLI path containing spaces, both MIME defaults, and no
SwiftUI process or SwiftUI linkage in the installed bundles. Removing the
Linkage login item no longer needs a Swift/Go toolchain.

Not verified: LaunchServices default-handler selection or the scheme chooser,
live Alfred import, launching the Linkage agent or registering its hotkeys, a
login item, Automation/Accessibility permission prompts, real security-scoped
bookmark resolution, a full Linux desktop session beyond GIO, distribution
signing/notarization, and macOS `linkage://history` or incomplete-capture alert
interaction. The handler deduplicates the same URL delivered twice within one
short-lived process; use a caller `requestId` when two identical captures are
intended.
