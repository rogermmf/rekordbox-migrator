package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Windows-made rekordbox settings, shaped like a real Windows -> Mac move
// (synthetic user "DJ"). pioneerDirectory pointing at C:/ on a Mac is what
// made rekordbox fail with "Unable to use or edit track analysis data".
const winSettings = `<?xml version="1.0" encoding="UTF-8"?>

<PROPERTIES>
  <VALUE name="pioneerDirectory" val="C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox"/>
  <VALUE name="masterDbDirectory" val="C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox"/>
  <VALUE name="RecordSaveDirectory" val="C:/Users/DJ/Music/rekordbox/Recording"/>
  <VALUE name="VisualizerDeck1Path" val="C:\Users\DJ\Videos\rekordbox"/>
  <VALUE name="bridgeImportedLibraryFile" val="D:/Rekordbox/automixPlaylist6.xml"/>
  <VALUE name="DropboxSharingPath" val="/Users/dj/Dropbox"/>
  <VALUE name="trackAnalysisMode" val="0"/>
</PROPERTIES>
`

const winOptions = `{"options":[["db-path","C:\\Users\\DJ\\AppData\\Roaming\\Pioneer\\rekordbox\\master.db"],["analysis-data-root-path","C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox/share"],["settings-root-path","C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox6"],["lang-path","C:/Program Files/Pioneer/rekordbox 7.2.19/locale/english.lang"],["app_ver","7.2.19"],["dp","abc=="]]}`

func settingVal(data []byte, key string) (string, bool) {
	for _, sm := range settingsValueRE.FindAllSubmatch(data, -1) {
		if string(sm[1]) == key {
			return string(sm[2]), true
		}
	}
	return "", false
}

// mkWindowsBackup writes a RekordboxBackup_* folder as v1.0 makes it on Windows.
func mkWindowsBackup(dir string) {
	os.MkdirAll(dir, 0755)
	man := Manifest{Tool: TOOL, Version: "1.0.0", Schema: 1, SourceOS: "windows",
		SourceHost: "PC", SourceHome: `C:\Users\DJ`, AppVer: "7.2.19",
		Roots: []manifestRoot{
			{Key: "settings_rb6", SourcePath: `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox6`},
			{Key: "settings_agent", SourcePath: `C:\Users\DJ\AppData\Roaming\Pioneer\rekordboxAgent`},
			{Key: "master_ext", SourcePath: `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`},
		}}
	zf, _ := os.Create(filepath.Join(dir, COREZIP))
	zw := zip.NewWriter(zf)
	add := func(name, body string) { zipAddFileBytes(zw, name, []byte(body)) }
	add("core/settings_rb6/rekordbox3.settings", winSettings)
	add("core/settings_rb6/rekordbox3.backup.settings", winSettings)
	add("core/settings_agent/storage/options.json", winOptions)
	add("core/master_ext/master.db", "WIN-DB")
	add("core/master_ext/share/PIONEER/USBANLZ/ab/ANLZ0000.DAT", "PMAI")
	md, _ := json.Marshal(man)
	add("manifest.json", string(md))
	zw.Close()
	zf.Close()
	writeJSON(filepath.Join(dir, "manifest.json"), man)
}

func selftestPathFix(tmp string, check func(string, bool)) {
	// --- mapper unit checks ---
	m := newPathMapper("darwin", "windows", "/Users/dj", `C:\Users\DJ`)
	v, ch, drop := m.mapPath("/Users/dj/Movies/rekordbox")
	check("pathfix: mac Movies -> win Videos", ch && !drop && v == "C:/Users/DJ/Videos/rekordbox")
	m2 := newPathMapper("windows", "darwin", `C:\Users\DJ`, "/Users/dj")
	v, ch, _ = m2.mapPath("c:/users/dj/Music/x")
	check("pathfix: windows home match is case-insensitive", ch && v == "/Users/dj/Music/x")
	_, _, drop = m2.mapPath("E:/Samples")
	check("pathfix: unmappable foreign drive is dropped", drop)
	v, ch, drop = m2.mapPath("/Users/dj/Dropbox")
	check("pathfix: already-native value untouched", !ch && !drop && v == "/Users/dj/Dropbox")
	m3 := newPathMapper("darwin", "darwin", "/Users/old", "/Users/new")
	v, ch, _ = m3.mapPath("/Volumes/USB/Music")
	check("pathfix: same-OS path outside home untouched", !ch && v == "/Volumes/USB/Music")

	// --- Windows default library lands in the default place on another OS / user ---
	d, note := destForRoot(manifestRoot{Key: "master_ext", SourcePath: `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`},
		"windows", `C:\Users\DJ`, "darwin", "/Users/dj", "/Users/dj/Library/Application Support", "")
	check("dest: windows default lib -> ~/Library/Pioneer/rekordbox", d == defaultLibDir("darwin", "/Users/dj", "") && note == "")
	d, _ = destForRoot(manifestRoot{Key: "master_ext", SourcePath: `C:\Users\Old\AppData\Roaming\Pioneer\rekordbox`},
		"windows", `C:\Users\Old`, "windows", `C:\Users\New`, `C:\Users\New\AppData\Roaming`, "")
	check("dest: same-OS new username uses the NEW user's library dir", d == defaultLibDir("windows", "", `C:\Users\New\AppData\Roaming`))

	// --- full Windows -> Mac restore ---
	bk := filepath.Join(tmp, "winbk", "RekordboxBackup_test")
	mkWindowsBackup(bk)
	home := filepath.Join(tmp, "machome")
	appdata := filepath.Join(home, "Library", "Application Support")
	lib := filepath.Join(home, "Library", "Pioneer", "rekordbox")
	rb6 := filepath.Join(appdata, "Pioneer", "rekordbox6")
	agent := filepath.Join(appdata, "Pioneer", "rekordboxAgent")
	stWrite(filepath.Join(lib, "master.db"), "OLD-MAC-DB") // a fresh library already there

	var dl []string
	importRB(bk, "", "darwin", home, appdata, "", true, func(s string) { dl = append(dl, s) })
	dt := strings.Join(dl, "\n")
	old, _ := os.ReadFile(filepath.Join(lib, "master.db"))
	check("win->mac dry-run lists settings repair", strings.Contains(dt, "would be repaired") && strings.Contains(dt, "pioneerDirectory"))
	check("win->mac dry-run announces safety copy", strings.Contains(dt, "[safety]"))
	check("win->mac dry-run wrote nothing", string(old) == "OLD-MAC-DB" && !isDir(rb6))

	var rl []string
	importRB(bk, "", "darwin", home, appdata, "", false, func(s string) { rl = append(rl, s) })
	rt := strings.Join(rl, "\n")
	db, _ := os.ReadFile(filepath.Join(lib, "master.db"))
	check("win->mac library restored into ~/Library/Pioneer/rekordbox", string(db) == "WIN-DB")
	check("win->mac no RekordboxMasterRestore fallback", !exists(filepath.Join(home, "RekordboxMasterRestore")))
	check("win->mac analysis restored", isFile(filepath.Join(lib, "share", "PIONEER", "USBANLZ", "ab", "ANLZ0000.DAT")))
	pre, _ := filepath.Glob(filepath.Join(home, "RekordboxPreRestore_*", "master_ext", "master.db"))
	preOK := len(pre) == 1
	if preOK {
		b, _ := os.ReadFile(pre[0])
		preOK = string(b) == "OLD-MAC-DB"
	}
	check("win->mac previous master.db saved before overwrite", preOK)

	s, _ := os.ReadFile(filepath.Join(rb6, "rekordbox3.settings"))
	pd, _ := settingVal(s, "pioneerDirectory")
	md, _ := settingVal(s, "masterDbDirectory")
	rec, _ := settingVal(s, "RecordSaveDirectory")
	vis, _ := settingVal(s, "VisualizerDeck1Path")
	_, bridgeKept := settingVal(s, "bridgeImportedLibraryFile")
	dbx, _ := settingVal(s, "DropboxSharingPath")
	tam, _ := settingVal(s, "trackAnalysisMode")
	check("settings: pioneerDirectory -> mac library", pd == render(lib))
	check("settings: masterDbDirectory -> mac library", md == render(lib))
	check("settings: Music path re-rooted to new home", rec == render(home)+"/Music/rekordbox/Recording")
	check("settings: Videos -> Movies", vis == render(home)+"/Movies/rekordbox")
	check("settings: unmappable D:/ entry removed", !bridgeKept)
	check("settings: native + non-path values untouched", dbx == "/Users/dj/Dropbox" && tam == "0")
	check("settings: XML still well-formed around edits", strings.Contains(string(s), "<PROPERTIES>") && strings.Contains(string(s), "</PROPERTIES>"))
	bs, _ := os.ReadFile(filepath.Join(rb6, "rekordbox3.backup.settings"))
	bpd, _ := settingVal(bs, "pioneerDirectory")
	check("settings: rekordbox's own backup copy repaired too", bpd == render(lib))
	orig, _ := filepath.Glob(filepath.Join(rb6, "rekordbox3.settings.before-pathfix-*"))
	origOK := len(orig) == 1
	if origOK {
		b, _ := os.ReadFile(orig[0])
		origOK = string(b) == winSettings
	}
	check("settings: original kept as .before-pathfix-*", origOK)

	opts := parseAgentOptions(agent)
	check("options: db-path -> mac master.db", opts["db-path"] == render(lib)+"/master.db")
	check("options: analysis root -> mac share", opts["analysis-data-root-path"] == render(lib)+"/share")
	check("options: settings-root-path -> mac rekordbox6", opts["settings-root-path"] == render(rb6))
	_, langKept := opts["lang-path"]
	check("options: Windows-only lang-path removed", !langKept)
	check("options: non-path values kept", opts["app_ver"] == "7.2.19" && opts["dp"] == "abc==")
	check("win->mac log reports repair", strings.Contains(rt, "repaired") && strings.Contains(rt, "pioneerDirectory"))
	check("win->mac restored settings pass the health check", len(settingsHealthWarnings("darwin", home, appdata)) == 0)

	// --- live repair of a Mac already broken by a v1.0 restore ---
	bhome := filepath.Join(tmp, "broken")
	bapp := filepath.Join(bhome, "Library", "Application Support")
	brb6 := filepath.Join(bapp, "Pioneer", "rekordbox6")
	stWrite(filepath.Join(brb6, "rekordbox3.settings"), winSettings)
	stWrite(filepath.Join(bhome, "Library", "Pioneer", "rekordbox", "master.db"), "DB")
	warns := settingsHealthWarnings("darwin", bhome, bapp)
	check("health: broken Mac settings are flagged", len(warns) == 1 && strings.Contains(warns[0], "Unable to use or edit track analysis data"))
	var fl []string
	rcDry := runFixFlow("darwin", bhome, bapp, fixOpts{DryRun: true}, nil, func(s string) { fl = append(fl, s) })
	still, _ := os.ReadFile(filepath.Join(brb6, "rekordbox3.settings"))
	check("fixpaths --dry-run writes nothing", rcDry == 0 && string(still) == winSettings && strings.Contains(strings.Join(fl, "\n"), "Would repair"))
	rbRunning = func() bool { return true }
	prevQuit := quitRekordbox
	quitRekordbox = func() error { return nil } // asks, but rekordbox never closes
	rc := runFixFlow("darwin", bhome, bapp, fixOpts{Yes: true}, nil, func(string) {})
	quitRekordbox = prevQuit
	rbRunning = func() bool { return false }
	still, _ = os.ReadFile(filepath.Join(brb6, "rekordbox3.settings"))
	check("fixpaths refuses while rekordbox runs", rc != 0 && string(still) == winSettings)
	rc = runFixFlow("darwin", bhome, bapp, fixOpts{Yes: true}, nil, func(string) {})
	fixed, _ := os.ReadFile(filepath.Join(brb6, "rekordbox3.settings"))
	fpd, _ := settingVal(fixed, "pioneerDirectory")
	frec, _ := settingVal(fixed, "RecordSaveDirectory")
	check("fixpaths repairs pioneerDirectory", rc == 0 && fpd == render(filepath.Join(bhome, "Library", "Pioneer", "rekordbox")))
	check("fixpaths infers the old home (C:/Users/DJ)", frec == render(bhome)+"/Music/rekordbox/Recording")
	check("fixpaths leaves settings healthy", len(settingsHealthWarnings("darwin", bhome, bapp)) == 0)

	// --- library keys pointing at a drive with no equivalent (D:\PIONEER\Master) ---
	dhome := filepath.Join(tmp, "dlib")
	dapp := filepath.Join(dhome, "Library", "Application Support")
	drb6 := filepath.Join(dapp, "Pioneer", "rekordbox6")
	stWrite(filepath.Join(drb6, "rekordbox3.settings"), "<PROPERTIES>\n"+
		"  <VALUE name=\"masterDbDirectory\" val=\"D:/PIONEER/Master\"/>\n"+
		"  <VALUE name=\"SamplerSaveDirectory\" val=\"E:/Samples\"/>\n</PROPERTIES>\n")
	runFixFlow("darwin", dhome, dapp, fixOpts{Yes: true}, nil, func(string) {})
	dfixed, _ := os.ReadFile(filepath.Join(drb6, "rekordbox3.settings"))
	dmd, mdKept := settingVal(dfixed, "masterDbDirectory")
	_, smpKept := settingVal(dfixed, "SamplerSaveDirectory")
	check("fixpaths: foreign library key -> this machine's library (not removed)",
		mdKept && dmd == render(filepath.Join(dhome, "Library", "Pioneer", "rekordbox")))
	check("fixpaths: foreign non-library path removed", !smpKept)
}
