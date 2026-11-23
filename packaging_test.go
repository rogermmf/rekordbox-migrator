package main

import (
	"os"
	"strings"
	"testing"
)

// The one-click launchers are plain text the Go suite cannot execute, so their
// safety-relevant lines are pinned here.
func TestMacLauncher(t *testing.T) {
	b, err := os.ReadFile("packaging/mac/Fix rekordbox.command")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `xattr -dr com.apple.quarantine "$app"`) {
		t.Error("quarantine must be cleared on the app only")
	}
	if strings.Count(s, "xattr") != 1 {
		t.Error("exactly one xattr call expected")
	}
	if !strings.Contains(s, `"$bin" fixpaths`) || strings.Contains(s, "--yes") {
		t.Error("launcher must run the interactive fixpaths, never --yes")
	}
}

func TestWindowsLauncher(t *testing.T) {
	b, err := os.ReadFile("packaging/windows/Fix rekordbox.bat")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, c := range b {
		if c > 127 {
			t.Fatal("launcher must be ASCII")
		}
	}
	if strings.Count(s, "\n") != strings.Count(s, "\r\n") {
		t.Error("launcher must use CRLF line endings")
	}
	for _, want := range []string{
		`"%~dp0RekordboxFix.exe" fixpaths`,
		`if "%RC%"=="0" echo Finished`,
		`if "%RC%"=="2" echo Nothing was changed.`,
		`if not "%RC%"=="0" if not "%RC%"=="2" echo Something needs attention`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("launcher is missing: %s", want)
		}
	}
	if strings.Contains(strings.ToLower(s), "--yes") || strings.Contains(strings.ToLower(s), "unblock") {
		t.Error("launcher must stay interactive and must not unblock files")
	}
}
