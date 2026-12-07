#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
swift build -c release
bin_dir=$(swift build -c release --show-bin-path)
app="$(pwd)/build/Crow.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin_dir/Crow" "$app/Contents/MacOS/Crow"
cp -R "$bin_dir/Crow_CrowApp.bundle" "$app/Contents/Resources/"
iconset="$(mktemp -d)/Crow.iconset"
mkdir -p "$iconset"
cp exports/crow-macos-design/Assets.xcassets/AppIcon.appiconset/icon_*.png "$iconset/"
iconutil -c icns "$iconset" -o "$app/Contents/Resources/AppIcon.icns"
rm -rf "$(dirname "$iconset")"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>Crow</string>
<key>CFBundleIdentifier</key><string>local.crow.development</string>
<key>CFBundleName</key><string>Crow</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>1</string>
<key>NSPrincipalClass</key><string>NSApplication</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>CFBundleURLTypes</key><array>
<dict><key>CFBundleTypeRole</key><string>Viewer</string><key>CFBundleURLName</key><string>Crow capture</string><key>CFBundleURLSchemes</key><array><string>crow</string></array></dict>
<dict><key>CFBundleTypeRole</key><string>Viewer</string><key>CFBundleURLName</key><string>Linkage reference</string><key>CFBundleURLSchemes</key><array><string>linkage</string></array></dict>
</array>
</dict></plist>
PLIST
codesign --force --deep --sign - "$app"
printf 'Built %s\n' "$app"
