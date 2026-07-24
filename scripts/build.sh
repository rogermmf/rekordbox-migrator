#!/usr/bin/env bash
# Build Rekordbox Migrator for Windows + macOS (universal). Requires Go 1.22+.
set -e
cd "$(dirname "$0")/.."
mkdir -p dist
export CGO_ENABLED=0
VER=$(grep -oE 'VERSION = "[0-9.]+"' main.go | grep -oE '[0-9.]+')

command -v go-winres >/dev/null && go-winres make --in winres/winres.json || true
echo "windows/amd64..."; GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui" -o dist/RekordboxMigrator-win.exe .
echo "darwin/arm64...";  GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" -o dist/rm_arm64 .
echo "darwin/amd64...";  GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w" -o dist/rm_amd64 .

# universal macOS binary
command -v makefat >/dev/null 2>&1 || GOBIN="$PWD/dist" go install github.com/randall77/makefat@latest
MAKEFAT=$(command -v makefat || echo dist/makefat)
"$MAKEFAT" dist/rm_universal dist/rm_amd64 dist/rm_arm64

# .app bundle -> tar.gz (tar preserves the +x bit)
APP=dist/RekordboxMigrator.app; rm -rf "$APP"; mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp assets/RekordboxMigrator.icns "$APP/Contents/Resources/" 2>/dev/null || true
cp dist/rm_universal "$APP/Contents/MacOS/RekordboxMigrator"; chmod +x "$APP/Contents/MacOS/RekordboxMigrator"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleName</key><string>RekordboxMigrator</string>
<key>CFBundleExecutable</key><string>RekordboxMigrator</string>
<key>CFBundleIdentifier</key><string>com.finessed.rekordboxmigrator</string>
<key>CFBundleVersion</key><string>${VER}</string>
<key>CFBundleShortVersionString</key><string>${VER}</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>RekordboxMigrator</string>
<key>NSHighResolutionCapable</key><true/>
<key>LSUIElement</key><true/>
</dict></plist>
PLIST
( cd dist && tar -czf RekordboxMigrator-mac.tar.gz RekordboxMigrator.app )
rm -f dist/rm_arm64 dist/rm_amd64 dist/rm_universal dist/makefat
echo "Built v${VER} -> dist/RekordboxMigrator-win.exe, dist/RekordboxMigrator-mac.tar.gz"
