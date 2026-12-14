#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
src="alfred/CrowCapture"
out="$(pwd)/build/Crow Capture.alfredworkflow"

plutil -lint "$src/info.plist" >/dev/null
for script in filter.js run.js; do
  test -r "$src/scripts/$script"
  /usr/bin/osascript -l JavaScript "$src/scripts/$script" >/dev/null 2>&1
done

mkdir -p build
rm -f "$out"
(cd "$src" && zip -q -r "$out" . -x '.*' -x '*/.*')
unzip -Z1 "$out" | grep -qx 'info.plist'
printf 'Built %s\n' "$out"
