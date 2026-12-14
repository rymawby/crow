#!/usr/bin/env bash
# Builds Crow's SwiftUI-free Linkage menu-bar/global-hotkey agent and optional
# LaunchAgent. Nothing is installed or registered unless --install or
# --login-item is passed explicitly.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${CROW_LINKAGE_AGENT_OUT:-$root/build/Crow Linkage Agent.app}"
install=0
login_item=0
remove_login=0
write_config=0
for arg in "$@"; do
  case "$arg" in
    --install) install=1; write_config=1 ;;
    --login-item) login_item=1; write_config=1 ;;
    --write-config) write_config=1 ;;
    --remove-login-item) remove_login=1 ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/install-macos-linkage-agent.sh [--install] [--login-item]
                                                [--remove-login-item]

Builds "build/Crow Linkage Agent.app" with the portable crow CLI and the
bookmark resolver. The app is a menu-bar agent and registers only the hotkeys
stored in LinkageAgent.json; it does not own crow:// or linkage:// URLs.

  --install            copy the built app to ~/Applications
  --login-item         write and load a per-user LaunchAgent (runs at login)
  --remove-login-item  unload and remove that LaunchAgent
  --write-config       write only LinkageAgent.json and exit without installing

--install and --login-item write ~/Library/Application Support/Crow/LinkageAgent.json
from `crow link prefs --agent-json`; custom hotkeys and the launch-at-login flag
are preserved. CROW_WORKSPACE_PATH affects that config-writing CLI step; the
agent launched by LaunchServices uses the default workspace.
EOF
      exit 0
      ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done

launch_agent="$HOME/Library/LaunchAgents/app.crow.terminal.linkage-agent.plist"
if [[ "$remove_login" == "1" ]]; then
  launchctl bootout "gui/$UID" "$launch_agent" >/dev/null 2>&1 || true
  rm -f "$launch_agent"
  echo "Removed the Crow Linkage login item. The app itself was not deleted."
  exit 0
fi

command -v swiftc >/dev/null || { echo "swiftc is required (install Xcode command line tools)." >&2; exit 1; }
command -v go >/dev/null || { echo "go is required to build the portable CLI." >&2; exit 1; }

mkdir -p "$out/Contents/MacOS" "$out/Contents/Resources"
(
  cd "$root/tui"
  go build -trimpath -o "$out/Contents/MacOS/crow" ./cmd/crow
)
swiftc -O -framework AppKit -framework Carbon \
  -o "$out/Contents/MacOS/CrowLinkageAgent" \
  "$root/tui/platform/macos/CrowLinkageAgent.swift"
swiftc -O -framework Foundation \
  -o "$out/Contents/MacOS/CrowBookmarkResolver" \
  "$root/tui/platform/macos/CrowBookmarkResolver.swift"
cp "$root/tui/platform/macos/CrowLinkageAgentInfo.plist" "$out/Contents/Info.plist"
chmod +x "$out/Contents/MacOS/crow" "$out/Contents/MacOS/CrowLinkageAgent" "$out/Contents/MacOS/CrowBookmarkResolver"
plutil -lint "$out/Contents/Info.plist" >/dev/null
codesign --force --deep --sign - "$out" >/dev/null 2>&1 || true

echo "Built: $out"
echo "The menu-bar agent forwards explicit capture actions to the bundled crow CLI."
echo "No URL scheme registration and no hotkey is enabled until you launch the app."

installed="$out"
if [[ "$install" == "1" ]]; then
  mkdir -p "$HOME/Applications"
  installed="$HOME/Applications/Crow Linkage Agent.app"
  rm -rf "$installed"
  cp -R "$out" "$installed"
  echo "Installed: $installed"
fi

config_dir="$HOME/Library/Application Support/Crow"
if [[ "$write_config" == "1" ]]; then
  mkdir -p "$config_dir"
  "$installed/Contents/MacOS/crow" link prefs --agent-json > "$config_dir/LinkageAgent.json"
  echo "Wrote hotkey preferences: $config_dir/LinkageAgent.json"
else
  echo "No hotkey preferences were written. Pass --install, --login-item or --write-config."
fi

if [[ "$login_item" == "1" ]]; then
  mkdir -p "$(dirname "$launch_agent")"
  cat > "$launch_agent" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>app.crow.terminal.linkage-agent</string>
<key>ProgramArguments</key><array><string>$installed/Contents/MacOS/CrowLinkageAgent</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><false/>
</dict></plist>
EOF
  plutil -lint "$launch_agent" >/dev/null
  launchctl bootout "gui/$UID" "$launch_agent" >/dev/null 2>&1 || true
  launchctl bootstrap "gui/$UID" "$launch_agent"
  echo "Loaded the Crow Linkage login item. Disable it with --remove-login-item."
else
  echo "Not a login item. Pass --login-item to install and load the LaunchAgent."
fi

echo "Launch \"$installed\" to enable the menu-bar item and configured hotkeys."
echo "Grant Automation permission when macOS asks; Crow never grants it for you."
