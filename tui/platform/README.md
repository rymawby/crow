# Platform adapters for Crow

Crow's portable Go runtime owns capture, Linkage history, clipboard actions and
URL parsing. `tui/platform/` holds Go-only OS-edge packages (`capture`,
`clipboard`, `bookmarks` and the Linux desktop template/installer). No Swift,
AppKit, menu-bar, hotkey or packaged macOS app helper remains in the repository.

## macOS URL, menu-bar, hotkey and bookmark removals

The macOS SwiftUI-free URL handler (`CrowURLHandler`), Linkage menu-bar agent
(`CrowLinkageAgent`), bundled bookmark resolver (`CrowBookmarkResolver`), their
installer scripts and macOS app-bundle packaging tests were removed with the
Go-only cleanup; see [ADR 033](../../docs/adr/033-retire-native-macos-app.md).
Crow no longer installs a macOS `crow://`/`linkage://` handler, menu-bar item,
global hotkey, login item or bookmark resolver, and does not require `swiftc`.
Already-installed apps are left untouched.

The portable CLI still owns the underlying behavior on macOS and Linux:

```sh
crow capture --title "Follow up" --origin Terminal
crow capture-url 'crow://add-card?title=Follow%20up'
crow handle-url 'linkage://open?id=<uuid>'
crow link import --plist /path/to/Linkage-copy.plist
crow link list
crow link capture --action copyMarkdown   # needs CROW_LINKAGE_CAPTURE_CMD
crow link relink <uuid> --path /moved/file.pdf
```

Alfred capture uses the portable CLI through `CROW_CAPTURE_CLI`; see
[the Alfred workflow notes](../../alfred/CrowCapture/README.md).

## Bookmark resolver hook

Go cannot decode macOS security-scoped bookmarks. `platform/bookmarks` keeps an
explicit hook: set `CROW_BOOKMARK_RESOLVER` to the absolute path of a
user-supplied executable that accepts one base64 bookmark argument and prints
its path. No resolver binary is bundled or installed. Without a resolver,
bookmarks stay visible and Crow reports the entry as unresolved with
`crow link relink <id> --path <file>` guidance.

## Linux

```sh
scripts/install-linux-desktop.sh            # dry run: prints the entry and commands
scripts/install-linux-desktop.sh --install  # writes the user entry and xdg-mime defaults
```

Without `CROW_CLI` the installer uses `build/crow-terminal`, then `build/crow`,
then `crow` on PATH. The entry selects Crow for `x-scheme-handler/crow` and
`x-scheme-handler/linkage`. Linux has no portable frontmost-app query or global
hotkey registration. Capture uses an explicit adapter on either platform:

```sh
CROW_LINKAGE_CAPTURE_CMD="/path/to/capture-adapter --json" crow link capture --action copyLinkage
```

The adapter prints either `{"pluginID":"url","payload":{...}}` or a flat
`{"url":…,"path":…,"title":…}` object. Crow does not guess a browser or client.
Clipboard actions use `wl-copy`/`wl-paste`, then `xclip`, then `xsel`; a missing
tool reports an installation hint. Moved files are recovered explicitly with
`crow link relink <id> --path <file>`, preserving the UUID and loops.

Load `platform/linux/crow-url-handler.desktop.in` only through the installer so
the CLI path and executable bit are set. Never register schemes or hotkeys
during development tests.

## Tests and historical packaging evidence

`tui/platform/install` holds fast installer tests for the Linux desktop script
using disposable directories and fake desktop utilities. Go tests in the other
`platform/` packages use injected fakes and never read the real clipboard,
register schemes or touch real notes.

Older handoffs record opt-in macOS app-bundle packaging checks
(`CROW_PACKAGING_TESTS=1`), LaunchServices URL delivery and Linkage menu-bar
agent/login-item verification. Those tests, scripts and helpers were removed;
the records remain historical evidence only. Custom keycode/modifier values
imported from Linkage preferences stay visible through `crow link prefs`, but
Crow no longer registers global hotkeys or installs a login item.
