# Terminal packaging and installation acceptance — evidence

Date: 2026-12-15

> Historical note (2026-12-18): the macOS URL handler, Linkage menu-bar/hotkey agent, bundled bookmark resolver, their installer scripts and the macOS app-bundle packaging tests documented below were removed by [ADR 033](../adr/033-retire-native-macos-app.md) in the Go-only cleanup. Commands and results below are retained as past evidence, not active installation instructions; the Linux desktop installer and Alfred CLI workflow checks remain active.

Track: TUI-only cutover, installed OS-edge routing, packaging and the startup/migration workflow.

Owned paths: `scripts/install-linux-desktop.sh`, `scripts/install-macos-url-handler.sh`, `scripts/install-macos-linkage-agent.sh`, `tui/platform/macos/CrowURLHandler.swift`, `tui/platform/install` (new tests), `tui/platform/README.md`, and the cutover documentation updates in `README.md`, `docs/ARCHITECTURE.md`, `docs/TERMINAL-PARITY.md` and the cutover spec.

Not changed: production notes, workspaces or preferences, LaunchServices defaults, installed applications, Alfred, global hotkeys, login items, native SwiftUI sources, or git history. No commit, push or PR.

## Safety and scope

All checks used disposable workspaces, binaries, app copies and HOME/XDG trees. The macOS checks built temporary, uniquely identified app bundles and delivered URLs with `open -a`, which targets one app without registering a scheme or changing the default handler. The Linux checks ran in a disposable `debian:bookworm-slim` container with a private HOME/XDG tree, a local desktop entry, `gio open`, fake `xdg-open`/clipboard tools and `--network none`. The Linkage agent was built and configured but not launched. One early macOS `linkage://store` probe used the real clipboard because the CLI's default action is `copyLinkage`; all repeat-safe checks intercept `pbcopy`/`pbpaste`.

## Red evidence (observed before fixes)

### The Linux installer did not find the documented build output

`README.md` tells users to build `build/crow-terminal`, but the installer only looked for `build/crow` or `crow` on PATH.

```text
cd tui && go test ./platform/install -count=1
--- FAIL: TestLinuxInstallerFindsDocumentedBuildOutput (0.04s)
    install_test.go:94: dry run failed: exit status 1
        Crow CLI not found. Build it with: (cd tui && go build -o ../build/crow ./cmd/crow)
        or set CROW_CLI=/absolute/path/to/crow.
```

### Removing the Linkage login item required a compiler toolchain

The remove branch ran after the `swiftc` and `go` checks, so an uninstall failed on a machine without Xcode or Go.

```text
--- FAIL: TestLinkageAgentRemoveLoginItemNeedsNoToolchain (0.02s)
    install_test.go:165: remove-login-item failed without a toolchain: exit status 1
        swiftc is required (install Xcode command line tools).
```

### An idle macOS URL-handler launch stayed resident

The installer suggests opening the app once so LaunchServices can discover it. With no URL, the accessory app never scheduled termination. A direct launch stayed alive after four seconds; the opt-in regression test then reproduced the same defect.

```text
HUNG after 4s pid=72846
```

```text
=== RUN   TestMacOSURLHandlerIdleLaunchExits
    macos_packaging_test.go:190: the URL handler stayed running after an idle launch
--- FAIL: TestMacOSURLHandlerIdleLaunchExits (12.06s)
```

No URL-forwarding defect was found: the bridge passed nested `linkage://`, literal `+`, Unicode and newline-encoded URLs through unchanged.

## Fixes

- `scripts/install-linux-desktop.sh` now resolves `CROW_CLI`, then `build/crow-terminal`, then `build/crow`, then `crow` on PATH, and its help text matches.
- `scripts/install-macos-linkage-agent.sh` handles `--remove-login-item` before checking for `swiftc` or `go`; it only unloads and deletes the per-user plist.
- `tui/platform/macos/CrowURLHandler.swift` cancels a five-second idle-exit watchdog when a URL arrives and terminates an idle launch. The existing post-handling termination is unchanged.
- `tui/platform/install` adds fast installer tests and opt-in macOS bridge tests. The macOS tests use unique bundle identifiers and fake CLIs/openers so they do not collide with a real installed handler.

## Green verification

### Fast installer tests

```text
cd tui && gofmt -l . && go vet ./... && go test ./... -count=1
ok  crow/tui/platform/install  0.765s
all other packages ok
```

```text
go test ./platform/install -count=1 -v
--- PASS: TestLinuxInstallerFindsDocumentedBuildOutput (0.02s)
--- PASS: TestLinuxInstallerQuotesCLIAndRegistersBothSchemes (0.31s)
--- PASS: TestLinkageAgentRemoveLoginItemNeedsNoToolchain (0.28s)
```

### macOS installed path (temporary app copies)

```text
cd tui && CROW_PACKAGING_TESTS=1 go test ./platform/install -run MacOS -count=1 -v
--- PASS: TestMacOSURLHandlerIdleLaunchExits (5.49s)
--- PASS: TestMacOSURLHandlerForwardsExactURLsWithoutSwiftUI (4.55s)
--- PASS: TestMacOSURLHandlerRoutesCapturesAndLinkage (2.16s)
```

The forwarding test delivered two URLs in one `open -a` call and asserted the exact arguments `crow handle-url <unchanged URL>` for a nested Linkage link and a literal-plus title. During the stub CLI run, the handler's process tree included its bundled `crow` child and no `/Crow.app/Contents/MacOS/Crow` process. `otool -L` reported no `SwiftUI.framework` linkage, and the bundle's `Contents/MacOS` contained `crow`, `CrowURLHandler` and `CrowBookmarkResolver`, not the native `Crow` executable.

The end-to-end test used a wrapper `crow` that pointed at a disposable workspace and fake `open`/`pbcopy`/`pbpaste` tools. `open -a` delivered a repeated `requestId=mac-e2e-1` capture twice; exactly one Inbox row remained. Two `linkage://store` deliveries produced one entry. Two `linkage://open?id=…` deliveries called the fake opener twice and left one entry.

### Linux desktop entry (disposable container)

Image: `debian:bookworm-slim` plus `xdg-utils`, `desktop-file-utils`, `libglib2.0-bin`, `shared-mime-info` and `dbus-x11`. Verification ran with `--network none`, a private HOME/XDG tree and `CROW_WORKSPACE_PATH`.

```text
CROW_CLI=/opt/crow scripts/install-linux-desktop.sh --install
desktop-file-validate .../crow-url-handler.desktop   # VALID
xdg-mime query default x-scheme-handler/crow         # crow-url-handler.desktop
xdg-mime query default x-scheme-handler/linkage      # crow-url-handler.desktop
gio mime x-scheme-handler/crow                       # default: crow-url-handler.desktop
```

`gio open` delivered `crow://` and `linkage://` URLs to the installed entry with the TUI closed. A repeated `requestId=linux-e2e-1` capture left one Inbox row; two `linkage://store` deliveries left one entry; two `linkage://open` deliveries called a fake `xdg-open` twice and left one entry. A body-only URL created a durable pending capture, and `crow capture --resume linux-incomplete --title "Recovered Linux"` produced exactly one active Inbox row with no pending record. Installing with `CROW_CLI="/opt/Crow Test/crow"` produced `Exec="/opt/Crow Test/crow" handle-url %u` and still delivered a capture, so the desktop-entry quoting handles spaces.

### Linkage agent bundle

`scripts/install-macos-linkage-agent.sh --write-config` was built into a temporary directory with a temporary HOME. It wrote `LinkageAgent.json` (empty, so the documented default hotkeys apply) and did not install a login item or launch the agent. `otool -L` reported no `SwiftUI.framework` for `CrowLinkageAgent`, `CrowBookmarkResolver` or `crow`; the bundle contains those three executables and no native `Crow`.

### Full Go suite

```text
cd tui && gofmt -l . && go vet ./... && go test ./... -count=1
# all packages ok, including platform/install

cd tui && go test -race ./... -count=1
# all packages ok
```

## Requirements status and exact limits

Verified:

- Installed Linux desktop entry routing for both schemes through GIO, with both MIME defaults.
- macOS URL-bridge forwarding through a real LaunchServices `open -a` delivery to a temp app, including exact URL preservation.
- Offline capture and Linkage delivery with no network.
- Repeat-safe Inbox capture with a caller `requestId`, repeat-safe Linkage store, and repeat-safe Linkage open without duplicate history.
- Incomplete capture retention and explicit resume.
- CLI paths containing spaces on Linux.
- No SwiftUI framework linkage or SwiftUI process in the installed macOS bundles.
- Toolchain-free Linkage login-item removal (with a fake `launchctl`, so no real login item was touched).
- A documented install, start and migration order in `README.md`.

Not verified:

- Setting Crow as the macOS default handler, the macOS scheme chooser, and warm/cold default-handler delivery from Finder or another app. The checks used `open -a` with a temp app; that can add the temp path to LaunchServices, but it never selects it as a handler.
- A real Linux GNOME/KDE dispatcher, Wayland/X11 clipboard tools and a full desktop session. GIO and the desktop entry were exercised in a headless container with fakes.
- Live Alfred import and its keyword/Universal/File triggers.
- Launching the Linkage agent, Carbon hotkeys, the LaunchAgent login item, Automation/Accessibility prompts and real Finder/browser/Outlook/Obsidian capture.
- Real security-scoped bookmark resolution and moved-file reopening.
- Distribution signing, notarization, Homebrew/Linux packaging, or installation into `/Applications`/system paths.
- The modal alert shown by the macOS handler for `linkage://history` or an incomplete capture. The pending record is durable before the alert, but the alert interaction was not automated.
- The same URL delivered twice within one short-lived handler process is deduplicated; independent identical captures should supply distinct `requestId` values.
- LaunchServices does not inherit shell variables such as `CROW_CLI` or `CROW_WORKSPACE_PATH`; the bundled CLI uses the default workspace. Tests used a wrapper to isolate the workspace.

## Interactive paths still to exercise

1. Build and move the URL handler to a stable location, select it for both schemes, then open old `crow://` and `linkage://` links from Finder/Obsidian while Crow is closed.
2. Import the Alfred workflow into a live Alfred installation and test keyword, Universal and File triggers with `CROW_CAPTURE_CLI` set.
3. Launch the Linkage agent with imported hotkeys, grant/deny Automation, verify Finder and each browser, then test the LaunchAgent login item and removal.
4. Install the Linux entry in a real desktop session, deliver both schemes, and test the real clipboard tools and relinking.
5. Move a bookmarked file and verify opening through the bundled bookmark resolver.

## Independent verification

The full macOS and Linux ARM64 race suites, macOS vet, and the opt-in macOS
packaging tests passed. A forwarding regression fixture reproduced the
bridge blocking on a full stderr pipe. The bridge now drains diagnostics
while the CLI runs and retains at most 4 KiB for the error alert. The
macOS forwarding test passes with 1 MiB of diagnostics per URL.

The macOS handler and Alfred workflow were rebuilt under `build/`. No
default scheme association or workflow import was performed. The Intel
macOS CLI cross-build succeeded and was inspected as an x86-64 Mach-O;
it was not executed.
