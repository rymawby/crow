#!/usr/bin/env bash
# Builds a SwiftUI-free LaunchServices bridge for crow:// and linkage://.
# Registration is never automatic: pass --register explicitly when you want
# LaunchServices to discover the built app on this machine.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${CROW_URL_HANDLER_OUT:-$root/build/Crow URL Handler.app}"
register=0
for arg in "$@"; do
  case "$arg" in
    --register) register=1 ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/install-macos-url-handler.sh [--register]

Builds build/Crow URL Handler.app with the portable crow CLI beside the
handler. The app is not registered and is not copied to /Applications unless
you do that yourself. --register explicitly refreshes LaunchServices for the
built app; it never unregisters another app or edits your preferences.
EOF
      exit 0
      ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done

command -v swiftc >/dev/null || { echo "swiftc is required (install Xcode command line tools)." >&2; exit 1; }
command -v go >/dev/null || { echo "go is required to build the portable CLI." >&2; exit 1; }

mkdir -p "$out/Contents/MacOS" "$out/Contents/Resources"
(
  cd "$root/tui"
  go build -trimpath -o "$out/Contents/MacOS/crow" ./cmd/crow
)
swiftc -O -framework AppKit -framework Carbon \
  -o "$out/Contents/MacOS/CrowURLHandler" \
  "$root/tui/platform/macos/CrowURLHandler.swift"
swiftc -O -framework Foundation \
  -o "$out/Contents/MacOS/CrowBookmarkResolver" \
  "$root/tui/platform/macos/CrowBookmarkResolver.swift"
cp "$root/tui/platform/macos/Info.plist" "$out/Contents/Info.plist"
chmod +x "$out/Contents/MacOS/crow" "$out/Contents/MacOS/CrowURLHandler" "$out/Contents/MacOS/CrowBookmarkResolver"
plutil -lint "$out/Contents/Info.plist" >/dev/null
codesign --force --deep --sign - "$out" >/dev/null 2>&1 || true

echo "Built: $out"
echo "The CLI is bundled at Contents/MacOS/crow with CrowBookmarkResolver; no SwiftUI app is involved."
if [[ "$register" == "1" ]]; then
  lsregister="/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
  if [[ -x "$lsregister" ]]; then
    "$lsregister" -f "$out"
    echo "Registered with LaunchServices for this user."
    echo "Open the app once or use: open -a \"$out\" 'crow://add-card?title=Test'"
  else
    echo "lsregister was not found; open the app once to register it." >&2
    exit 1
  fi
else
  echo "Not registered. To enable the handler, move the app somewhere stable,"
  echo "open it once (or rerun with --register), and select it for crow:// if macOS asks."
fi
echo "The bundled crow is used automatically. CROW_CLI is only a fallback for direct launches."
