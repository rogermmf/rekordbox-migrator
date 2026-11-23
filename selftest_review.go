package main

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func strconvQuote(s string) string { return strconv.Quote(s) }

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

	// Database and analysis on different folders: each key keeps its own restored folder.
	two := func(srcOS, dstOS, srcHome, dstHome, defFrom, defTo, extFrom, extTo string) (string, string) {
		pm := newPathMapper(srcOS, dstOS, srcHome, dstHome)
		pm.addPair(defFrom, defTo)
		pm.addPair(extFrom, extTo)
		pm.dstLib = extTo // the root that holds master.db
		x := "<PROPERTIES>\n  <VALUE name=\"pioneerDirectory\" val=\"" + render(defFrom) + "\"/>\n" +
			"  <VALUE name=\"masterDbDirectory\" val=\"" + render(extFrom) + "\"/>\n</PROPERTIES>\n"
		o, _ := pm.rewriteSettingsXML([]byte(x), "rekordbox3.settings")
		pd, _ := settingVal(o, "pioneerDirectory")
		md, _ := settingVal(o, "masterDbDirectory")
		return pd, md
	}
	pd, md := two("windows", "darwin", `C:\Users\DJ`, "/Users/dj",
		`C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`, "/Users/dj/Library/Pioneer/rekordbox",
		`D:\PIONEER\Master`, "/Users/dj/RekordboxMasterRestore/master_ext")
	check("two roots win->mac: pioneerDirectory stays on the analysis folder", pd == "/Users/dj/Library/Pioneer/rekordbox")
	check("two roots win->mac: masterDbDirectory on the database folder", md == "/Users/dj/RekordboxMasterRestore/master_ext")
	pd, md = two("darwin", "windows", "/Users/dj", `C:\Users\DJ`,
		"/Users/dj/Library/Pioneer/rekordbox", `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`,
		"/Volumes/X/Lib", `C:\Users\DJ\RekordboxMasterRestore\master_ext`)
	check("two roots mac->win: pioneerDirectory stays on the analysis folder", pd == "C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox")
	check("two roots mac->win: masterDbDirectory on the database folder", md == "C:/Users/DJ/RekordboxMasterRestore/master_ext")
	pd, md = two("darwin", "darwin", "/Users/old", "/Users/new",
		"/Users/old/Library/Pioneer/rekordbox", "/Users/new/Library/Pioneer/rekordbox",
		"/Users/old/ExtLib", "/Users/new/ExtLib")
	check("two roots new user: each key keeps its own folder", pd == "/Users/new/Library/Pioneer/rekordbox" && md == "/Users/new/ExtLib")

	// A re-rooted library folder that really exists here is kept.
	exHome := filepath.Join(tmp, "exlib")
	exDir := filepath.Join(exHome, "Music", "PioneerLib")
	stWrite(filepath.Join(exDir, "master.db"), "DB")
	em := newPathMapper("windows", "darwin", `C:\Users\DJ`, exHome)
	em.dstLib = "/nonexistent/lib"
	eo, _ := em.rewriteSettingsXML([]byte("<PROPERTIES>\n  <VALUE name=\"masterDbDirectory\" val=\"C:/Users/DJ/Music/PioneerLib\"/>\n</PROPERTIES>\n"), "rekordbox3.settings")
	ev, _ := settingVal(eo, "masterDbDirectory")
	check("re-rooted library folder that exists here is kept", ev == render(exDir))

	// Sent back to the value it already held: not a change.
	nm := newPathMapper("darwin", "darwin", "/Users/old", "/Users/new-missing")
	nm.dstLib = "/Users/old/Lib"
	nx := "<PROPERTIES>\n  <VALUE name=\"masterDbDirectory\" val=\"/Users/old/Lib\"/>\n</PROPERTIES>\n"
	no, nc := nm.rewriteSettingsXML([]byte(nx), "rekordbox3.settings")
	check("library key already on dstLib reports no change", string(no) == nx && len(nc) == 0)

	// Live repair, database already on an external folder.
	live := func(name string, extHasShare bool) (string, string, string, string) {
		h := filepath.Join(tmp, name)
		a := filepath.Join(h, "Library", "Application Support")
		def := filepath.Join(h, "Library", "Pioneer", "rekordbox")
		ext := filepath.Join(h, "ExternalLib")
		stWrite(filepath.Join(def, "share", "PIONEER", "x.DAT"), "A")
		stWrite(filepath.Join(ext, "master.db"), "DB")
		if extHasShare {
			stWrite(filepath.Join(ext, "share", "PIONEER", "x.DAT"), "A")
		}
		x := "<PROPERTIES>\n  <VALUE name=\"pioneerDirectory\" val=\"C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox\"/>\n" +
			"  <VALUE name=\"masterDbDirectory\" val=\"C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox\"/>\n</PROPERTIES>\n"
		stWrite(filepath.Join(a, "Pioneer", "rekordbox6", "rekordbox3.settings"), x)
		stWrite(filepath.Join(a, "Pioneer", "rekordboxAgent", "storage", "options.json"),
			`{"options":[["db-path",`+strconvQuote(filepath.Join(ext, "master.db"))+`]]}`)
		lm, _ := liveMapper("darwin", h, a)
		o, _ := lm.rewriteSettingsXML([]byte(x), "rekordbox3.settings")
		p, _ := settingVal(o, "pioneerDirectory")
		d, _ := settingVal(o, "masterDbDirectory")
		return p, d, render(def), render(ext)
	}
	lp, ld, ldef, lext := live("liveA", false)
	check("live: analysis in the default folder keeps pioneerDirectory there", lp == ldef)
	check("live: masterDbDirectory follows the external database", ld == lext)
	lp, ld, _, lext = live("liveB", true)
	check("live: analysis beside the external database uses that folder", lp == lext && ld == lext)

	// options.json must agree with the settings about where the analysis data is.
	const anaOpt = `{"options":[["analysis-data-root-path","C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox/share"]]}`
	la := filepath.Join(tmp, "liveA")
	lm, _ := liveMapper("darwin", la, filepath.Join(la, "Library", "Application Support"))
	lo, _, lerr := lm.rewriteAgentOptions([]byte(anaOpt), "options.json")
	check("live: options analysis root agrees with pioneerDirectory", lerr == nil && strings.Contains(string(lo), `"`+ldef+`/share"`))
	rm := newPathMapper("windows", "darwin", `C:\Users\DJ`, "/Users/dj")
	rm.addPair(`C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`, "/Users/dj/Library/Pioneer/rekordbox")
	rm.addPair(`D:\PIONEER\Master`, "/Users/dj/RekordboxMasterRestore/master_ext")
	rm.dstLib = "/Users/dj/RekordboxMasterRestore/master_ext"
	ro, _, rerr := rm.rewriteAgentOptions([]byte(`{"options":[["analysis-data-root-path","C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox/share"],["db-path","D:/PIONEER/Master/master.db"]]}`), "options.json")
	check("restore: options analysis root stays on the restored analysis folder", rerr == nil && strings.Contains(string(ro), `"/Users/dj/Library/Pioneer/rekordbox/share"`))
	check("restore: options db-path on the database folder", strings.Contains(string(ro), `"/Users/dj/RekordboxMasterRestore/master_ext/master.db"`))
	uo, _, _ := rm.rewriteAgentOptions([]byte(`{"options":[["analysis-data-root-path","E:/Elsewhere/share"]]}`), "options.json")
	check("restore: unmappable analysis root goes to the library's share", strings.Contains(string(uo), `"/Users/dj/RekordboxMasterRestore/master_ext/share"`))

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
