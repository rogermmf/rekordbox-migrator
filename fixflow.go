package main

// The "Repair rekordbox settings" flow, shared by the command line
// (`fixpaths`) and the browser page (/api/fixpaths).
//
// Order is fixed and every step before the apply is read-only:
//   1. check      — no foreign folders: say healthy, done
//   2. preview    — list every change (no writes); --dry-run stops here
//   3. confirm    — `y`/`yes` on stdin (or --yes / the page's Confirm)
//   4. quit       — if rekordbox runs, ask it to quit GRACEFULLY and wait;
//                   never force it. Still running: write nothing, exit 1
//   5. apply      — rewrite the settings (originals kept)
//   6. re-check from disk — healthy, or list what is left (exit 1)
//
// Exit codes: 0 healthy / applied and verified, 1 failure or items remain,
// 2 declined or no answer (nothing changed).

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

type fixOpts struct{ DryRun, Yes bool }

const healthyLine = "rekordbox settings look healthy"

// quitRekordbox asks rekordbox to quit the way a user would (Cmd-Q / closing
// the window): the app may show its own save dialog. It never forces anything.
// A var so tests can inject it.
var quitRekordbox = func() error {
	name, args := quitCommand(osName())
	if name == "" {
		return fmt.Errorf("don't know how to close rekordbox on %s", osName())
	}
	return exec.Command(name, args...).Run()
}

// quitCommand is the polite "please quit" request for each OS. Never a force
// kill: no taskkill /F, no kill signals. ("", nil) when the OS is unknown.
func quitCommand(osn string) (string, []string) {
	switch osn {
	case "darwin":
		return "osascript", []string{"-e", `quit app "rekordbox"`}
	case "windows":
		return "taskkill", []string{"/IM", "rekordbox.exe"}
	}
	return "", nil
}

// fixSleep is the pause between "is it closed yet?" checks. A var so tests don't wait.
var fixSleep = time.Sleep

// How long to wait for rekordbox to close, in one-second checks.
const quitWaitSeconds = 60

func confirmed(in io.Reader) bool {
	if in == nil {
		return false
	}
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

func runFixFlow(osn, home, appdata string, o fixOpts, in io.Reader, cb func(string)) int {
	// 1. check
	m, foreign := liveMapper(osn, home, appdata)
	if len(foreign) == 0 {
		logln(cb, "%s", healthyLine)
		logln(cb, "No folders from another computer were found, so there is nothing to repair.")
		return 0
	}
	if m.srcHome == "" {
		logln(cb, "NOTE: could not tell the old home folder; paths that can't be mapped will be removed so rekordbox uses its defaults.")
	}

	// 2. preview (no writes)
	changes, errs := m.applyPathFix(m.dstRb6, m.dstAgent, true)
	if o.DryRun {
		logln(cb, "Would repair %d setting(s):", len(changes))
	} else {
		logln(cb, "These %d setting(s) will be repaired:", len(changes))
	}
	for _, c := range changes {
		logln(cb, "  %s", describeChange(c))
	}
	for _, e := range errs {
		logln(cb, "  WARNING: %s", e)
	}
	if o.DryRun {
		logln(cb, "Dry run: nothing was changed.")
		return 0
	}

	// 3. confirm
	if !o.Yes {
		logln(cb, "")
		logln(cb, "Repair these settings now? If rekordbox is open, this app will ask it to quit first (save your work). Type y or yes, then Return:")
		if !confirmed(in) {
			logln(cb, "Nothing was changed.")
			return 2
		}
	}

	// 4. ask rekordbox to quit, never force it
	if rbRunning() {
		logln(cb, "rekordbox is open. Asking it to quit now. If it asks you to save, answer it; this app never force-closes it.")
		if err := quitRekordbox(); err != nil {
			logln(cb, "  NOTE: could not ask rekordbox to quit (%v). Please close it yourself.", err)
		}
		for i := 1; i <= quitWaitSeconds && rbRunning(); i++ {
			fixSleep(time.Second)
			if i%10 == 0 {
				logln(cb, "  still waiting for rekordbox to close (%d s)...", i)
			}
		}
		if rbRunning() {
			logln(cb, "ERROR: rekordbox is still open. Nothing was changed. Close it yourself (answer any save question), then repair again.")
			return 1
		}
	}

	// 5. apply
	changes, errs = m.applyPathFix(m.dstRb6, m.dstAgent, false)
	logln(cb, "Repaired %d setting(s):", len(changes))
	for _, c := range changes {
		logln(cb, "  %s", describeChange(c))
	}
	for _, e := range errs {
		logln(cb, "  WARNING: %s", e)
	}

	// 6. re-check from disk
	_, left := liveMapper(osn, home, appdata)
	if len(left) == 0 && len(errs) == 0 {
		logln(cb, "%s", healthyLine)
		logln(cb, "Originals kept next to each file as *.before-pathfix-*. Open rekordbox now.")
		return 0
	}
	if len(left) > 0 {
		logln(cb, "ERROR: %d setting(s) still point at another computer:", len(left))
		for _, f := range left {
			logln(cb, "  %s", f.String())
		}
	}
	return 1
}
