#!/usr/bin/env bash
# Build Rekordbox Migrator for Windows + macOS (universal). Requires Go 1.22+.
# macOS universal binary: needs `lipo` (Xcode command line tools) or `makefat`.
# Nothing is downloaded or installed by this script.
set -e
cd "$(dirname "$0")/.."
mkdir -p dist
export CGO_ENABLED=0
VER=$(grep -oE 'VERSION = "[0-9.]+"' main.go | grep -oE '[0-9.]+')

command -v go-winres >/dev/null && go-winres make --in winres/winres.json || true
# GUI exe: no console window. This is the one people double-click.
echo "windows/amd64 (gui)...";     GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui" -o dist/RekordboxMigrator-win.exe .
# Console exe: same program, but with stdin/stdout so a .bat can run `fixpaths`
# and show the result. (A GUI-subsystem exe has neither.)
echo "windows/amd64 (console)..."; GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/RekordboxFix.exe .
echo "darwin/arm64...";  GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" -o dist/rm_arm64 .
echo "darwin/amd64...";  GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w" -o dist/rm_amd64 .

# Fail the build if either Windows exe has the wrong subsystem.
go run scripts/checkpe.go gui dist/RekordboxMigrator-win.exe console dist/RekordboxFix.exe

# universal macOS binary
if command -v makefat >/dev/null 2>&1; then
  makefat dist/rm_universal dist/rm_amd64 dist/rm_arm64
elif command -v lipo >/dev/null 2>&1; then
  lipo -create -output dist/rm_universal dist/rm_amd64 dist/rm_arm64
else
  echo "ERROR: need 'lipo' (Xcode command line tools) or 'makefat' to build the universal macOS binary." >&2
  exit 1
fi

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
# Ad-hoc signature (no identity): arm64 Macs refuse to run an unsigned binary,
# and the signature must be made after lipo and after the bundle is complete.
if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep -s - "$APP"
else
  echo "WARNING: codesign not found; the .app is unsigned and will not start on Apple silicon." >&2
fi
( cd dist && tar -czf RekordboxMigrator-mac.tar.gz RekordboxMigrator.app )
rm -f dist/rm_arm64 dist/rm_amd64 dist/rm_universal
echo "Built v${VER} -> dist/RekordboxMigrator-win.exe, dist/RekordboxFix.exe, dist/RekordboxMigrator-mac.tar.gz"
