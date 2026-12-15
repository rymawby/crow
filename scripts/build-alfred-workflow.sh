#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
src="alfred/CrowCapture"
out="$(pwd)/alfred/Crow Capture.alfredworkflow"

plutil -lint "$src/info.plist" >/dev/null
for script in filter.js run.js; do
  test -r "$src/scripts/$script"
  /usr/bin/osascript -l JavaScript "$src/scripts/$script" >/dev/null 2>&1
done

rm -f "$out"
(cd "$src" && zip -q -X -r "$out" . -x '.*' -x '*/.*')
for entry in info.plist README.md icon.png scripts/filter.js scripts/run.js; do
  unzip -Z1 "$out" | grep -qx "$entry"
done
printf 'Built %s\n' "$out"
