package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// Checks added after the independent review: each one covers a fault that the
// earlier suite let through.
func selftestReviewRound(tmp string, check func(string, bool)) {
	// The Origin must match exactly, never by prefix.
	addr := "127.0.0.1:5000"
	for _, o := range []string{
		"http://127.0.0.1:50001",
		"http://127.0.0.1:5000.evil.example",
		"http://127.0.0.1:5000@evil.example",
		"http://127.0.0.1:5000/",
		"https://127.0.0.1:5000",
	} {
		h := http.Header{"Origin": {o}}
		check("guard: look-alike Origin refused: "+o, !apiRequestAllowed(addr, addr, h))
	}
	check("guard: exact Origin allowed", apiRequestAllowed(addr, addr, http.Header{"Origin": {"http://" + addr}}))

	// A foreign library key that could be re-rooted still goes to this machine's library.
	m := newPathMapper("windows", "darwin", `C:\Users\DJ`, "/Users/dj")
	m.dstLib = "/Users/dj/Library/Pioneer/rekordbox"
	in := "<PROPERTIES>\n  <VALUE name=\"masterDbDirectory\" val=\"C:/Users/DJ/Music/PioneerLib\"/>\n" +
		"  <VALUE name=\"RecordSaveDirectory\" val=\"C:/Users/DJ/Music/Rec\"/>\n</PROPERTIES>\n"
	out, _ := m.rewriteSettingsXML([]byte(in), "rekordbox3.settings")
	lib, _ := settingVal(out, "masterDbDirectory")
	rec, _ := settingVal(out, "RecordSaveDirectory")
	check("library key under old home -> this machine's library", lib == m.dstLib)
	check("non-library key under old home is still re-rooted", rec == "/Users/dj/Music/Rec")

	// A library key already on this machine is left alone.
	same := "<PROPERTIES>\n  <VALUE name=\"masterDbDirectory\" val=\"/Volumes/DJ/Lib\"/>\n</PROPERTIES>\n"
	out, ch := m.rewriteSettingsXML([]byte(same), "rekordbox3.settings")
	check("native library key untouched", string(out) == same && len(ch) == 0)

	// The wait for rekordbox to close uses real one-second steps.
	home := filepath.Join(tmp, "waitstep")
	app := filepath.Join(home, "Library", "Application Support")
	stWrite(filepath.Join(app, "Pioneer", "rekordbox6", "rekordbox3.settings"), winSettings)
	oldRun, oldQuit, oldSleep := rbRunning, quitRekordbox, fixSleep
	defer func() { rbRunning, quitRekordbox, fixSleep = oldRun, oldQuit, oldSleep }()
	polls := 0
	rbRunning = func() bool { polls++; return polls < 4 }
	quitRekordbox = func() error { return nil }
	var steps []time.Duration
	fixSleep = func(d time.Duration) { steps = append(steps, d) }
	rc := runFixFlow("darwin", home, app, fixOpts{Yes: true}, strings.NewReader(""), func(string) {})
	allSec := len(steps) > 0
	for _, d := range steps {
		allSec = allSec && d == time.Second
	}
	check("quit wait sleeps one real second per check", rc == 0 && allSec)
	check("quit wait covers 60 seconds", quitWaitSeconds == 60)
}
