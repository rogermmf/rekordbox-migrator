package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func stWrite(p, content string) {
	os.MkdirAll(filepath.Dir(p), 0755)
	os.WriteFile(p, []byte(content), 0644)
}

// mkFixture builds a fake Mac-style home with a rekordbox install.
// extDB != "" relocates the database (the D:\PIONEER\Master case).
func mkFixture(tmp, extDB string) (home, appdata string) {
	home = filepath.Join(tmp, "home")
	appdata = filepath.Join(home, "Library", "Application Support")
	lib := filepath.Join(home, "Library", "Pioneer", "rekordbox")
	stWrite(filepath.Join(lib, "master.db"), "SQLITE-FAKE-DB-CONTENT")
	stWrite(filepath.Join(lib, "share", "PIONEER", "x.EXT"), "analysis")
	stWrite(filepath.Join(home, "Library", "Pioneer", "Master.7z"), "STRAY-ARCHIVE-MUST-NOT-TRAVEL")
	rb6 := filepath.Join(appdata, "Pioneer", "rekordbox6")
	stWrite(filepath.Join(rb6, "rekordbox3.settings"),
		`<?xml version="1.0"?><PROPERTIES><VALUE name="masterDbDirectory" val=""/></PROPERTIES>`)
	agent := filepath.Join(appdata, "Pioneer", "rekordboxAgent")
	dbPath := filepath.Join(lib, "master.db")
	if extDB != "" {
		dbPath = extDB
	}
	opts := map[string]interface{}{"options": [][]string{
		{"db-path", filepath.ToSlash(dbPath)},
		{"analysis-data-root-path", filepath.ToSlash(filepath.Join(filepath.Dir(dbPath), "share"))},
		{"app_ver", "7.2.14"},
	}}
	data, _ := json.Marshal(opts)
	stWrite(filepath.Join(agent, "storage", "options.json"), string(data))
	// music fixture
	stWrite(filepath.Join(home, "Music", "DJ", "a.mp3"), "AAAAAAAA")
	stWrite(filepath.Join(home, "Music", "loose.mp3"), "LLLL")
	stWrite(filepath.Join(home, "Desktop", "Sets", "b.wav"), "BBBBBBBBBBBB")
	stWrite(filepath.Join(home, "Desktop", "Sets", "notes.txt"), "not audio")
	stWrite(filepath.Join(home, "Desktop", ".hidden", "c.mp3"), "CCC")
	stWrite(filepath.Join(home, "Desktop", "node_modules", "d.mp3"), "DDD")
	stWrite(filepath.Join(home, "Desktop", "Some.app", "Contents", "sound.wav"), "EEE")
	return home, appdata
}

func rootByKey(roots []RBRoot, key string) *RBRoot {
	for i := range roots {
		if roots[i].Key == key {
			return &roots[i]
		}
	}
	return nil
}

func selftest() int {
	fails := 0
	check := func(name string, cond bool) {
		if cond {
			fmt.Println("PASS", name)
		} else {
			fmt.Println("FAIL", name)
			fails++
		}
	}
	// The self-test must never touch a real rekordbox: stub BOTH the "is it
	// running" check and the "ask it to quit" call before anything runs, and
	// restore them after. Any quit call a test did not expect is counted.
	oldRun, oldQuit, oldSleep := rbRunning, quitRekordbox, fixSleep
	strayQuits := 0
	rbRunning = func() bool { return false }
	quitRekordbox = func() error { strayQuits++; return fmt.Errorf("selftest: unexpected quit request") }
	fixSleep = func(time.Duration) {}
	defer func() { rbRunning, quitRekordbox, fixSleep = oldRun, oldQuit, oldSleep }()

	tmp, _ := os.MkdirTemp("", "rbmself")
	defer os.RemoveAll(tmp)

	// --- default-location fixture ---
	home, appdata := mkFixture(filepath.Join(tmp, "a"), "")
	opts := parseAgentOptions(filepath.Join(appdata, "Pioneer", "rekordboxAgent"))
	check("options.json db-path", strings.HasSuffix(opts["db-path"], "master.db"))
	check("options.json app_ver", opts["app_ver"] == "7.2.14")

	roots, appVer, _ := rekordboxRootsFrom("darwin", home, appdata)
	check("appVer detected", appVer == "7.2.14")
	check("settings_rb6 found", rootByKey(roots, "settings_rb6") != nil && rootByKey(roots, "settings_rb6").Exists)
	check("settings_agent found", rootByKey(roots, "settings_agent") != nil && rootByKey(roots, "settings_agent").Exists)
	check("pioneer_lib found", rootByKey(roots, "pioneer_lib") != nil && rootByKey(roots, "pioneer_lib").Exists)
	check("no master_ext when db is default", rootByKey(roots, "master_ext") == nil)
	check("no analysis_ext when inside lib", rootByKey(roots, "analysis_ext") == nil)
	if r := rootByKey(roots, "pioneer_lib"); r != nil {
		check("Master.7z sibling excluded", r.Files == 2) // master.db + share/PIONEER/x.EXT
	}

	// --- external-drive fixture ---
	extLib := filepath.Join(tmp, "b", "ext", "PIONEER", "Master")
	stWrite(filepath.Join(extLib, "master.db"), "EXTERNAL-DB")
	stWrite(filepath.Join(extLib, "share", "y.EXT"), "ext-analysis")
	homeB, appdataB := mkFixture(filepath.Join(tmp, "b"), filepath.Join(extLib, "master.db"))
	rootsB, _, _ := rekordboxRootsFrom("darwin", homeB, appdataB)
	extRoot := rootByKey(rootsB, "master_ext")
	check("master_ext detected on other drive", extRoot != nil && extRoot.Path == extLib)
	check("analysis inside master_ext not double-added", rootByKey(rootsB, "analysis_ext") == nil)

	// --- music grouping ---
	groups := map[string]*MusicFolder{}
	scanOneRoot(filepath.Join(home, "Music"), nil, groups)
	scanOneRoot(filepath.Join(home, "Desktop"), nil, groups)
	dj := groups[filepath.Join(home, "Music", "DJ")]
	loose := groups[filepath.Join(home, "Music")]
	sets := groups[filepath.Join(home, "Desktop", "Sets")]
	check("music: DJ folder grouped", dj != nil && dj.Files == 1 && dj.Bytes == 8)
	check("music: loose files grouped on root", loose != nil && loose.Loose && loose.Files == 1)
	check("music: wav found, txt excluded", sets != nil && sets.Files == 1 && sets.Bytes == 12)
	check("music: hidden dir excluded", groups[filepath.Join(home, "Desktop", ".hidden")] == nil)
	check("music: node_modules excluded", groups[filepath.Join(home, "Desktop", "node_modules")] == nil)
	check("music: .app bundle excluded", groups[filepath.Join(home, "Desktop", "Some.app")] == nil)

	// --- export (external-drive variant) ---
	musicSel := []MusicFolder{
		{Path: filepath.Join(homeB, "Music", "DJ"), Bytes: 8, Files: 1},
		{Path: filepath.Join(homeB, "Music"), Bytes: 4, Files: 1, Loose: true},
	}
	outDir := filepath.Join(tmp, "out")
	os.MkdirAll(outDir, 0755)
	var elog []string
	bkDir := exportRB(rootsB, musicSel, outDir, "darwin", homeB, "7.2.14", func(s string) { elog = append(elog, s) })
	check("export created backup dir", bkDir != "" && isDir(bkDir))
	ents := zipEntries(filepath.Join(bkDir, COREZIP))
	check("zip: settings in core", ents["core/settings_rb6/rekordbox3.settings"] > 0)
	check("zip: default lib master.db", ents["core/pioneer_lib/master.db"] > 0)
	check("zip: external master.db travels", ents["core/master_ext/master.db"] > 0)
	check("zip: manifest embedded", ents["manifest.json"] > 0)
	noStray := true
	for name := range ents {
		if strings.Contains(name, "Master.7z") {
			noStray = false
		}
	}
	check("zip: Master.7z absent", noStray)
	check("music mirror: DJ", isFile(filepath.Join(bkDir, MUSICDIR, "Home", "Music", "DJ", "a.mp3")))
	check("music mirror: loose non-recursive", isFile(filepath.Join(bkDir, MUSICDIR, "Home", "Music", "loose.mp3")) &&
		!isFile(filepath.Join(bkDir, MUSICDIR, "Home", "Music", "DJ", "a.mp3.dup")))
	var man Manifest
	mdata, _ := os.ReadFile(filepath.Join(bkDir, "manifest.json"))
	check("manifest parses", json.Unmarshal(mdata, &man) == nil && man.Schema == 1 && len(man.Roots) >= 3 && len(man.Music) == 2)
	check("manifest records ext path", func() bool {
		for _, r := range man.Roots {
			if r.Key == "master_ext" && r.SourcePath == extLib {
				return true
			}
		}
		return false
	}())
	check("restore README present", isFile(filepath.Join(bkDir, "README_RESTORE.txt")))

	// --- import dry-run: must not write ---
	restoreTo := filepath.Join(tmp, "restore")
	var dlog []string
	importRB(bkDir, "", "darwin", homeB, appdataB, restoreTo, true, func(s string) { dlog = append(dlog, s) })
	dtext := strings.Join(dlog, "\n")
	check("dry-run announces preview", strings.Contains(dtext, "PREVIEW complete"))
	check("dry-run wrote nothing", !exists(restoreTo))

	// --- real import into redirected target: merge semantics ---
	rdest := redirectTo(restoreTo, filepath.Join(appdataB, "Pioneer", "rekordbox6"))
	stWrite(filepath.Join(rdest, "rekordbox3.settings"), "OLD-CONTENT")
	stWrite(filepath.Join(rdest, "keepme.txt"), "unrelated file, must survive")
	var rlog []string
	importRB(bkDir, "", "darwin", homeB, appdataB, restoreTo, false, func(s string) { rlog = append(rlog, s) })
	rj := strings.Join(rlog, "\n")
	got, _ := os.ReadFile(filepath.Join(rdest, "rekordbox3.settings"))
	check("import overwrites same-name file", strings.Contains(string(got), "masterDbDirectory"))
	check("import preserves unrelated file", isFile(filepath.Join(rdest, "keepme.txt")))
	check("import restores external lib", isFile(redirectTo(restoreTo, filepath.Join(extLib, "master.db"))))
	check("import restores music", isFile(redirectTo(restoreTo, filepath.Join(homeB, "Music", "DJ", "a.mp3"))))
	check("import reports overwrite", strings.Contains(rj, "overwritten"))
	check("import emits guidance popup", strings.Contains(rj, "@@POP@@"))

	// --- refusal while rekordbox is running ---
	rbRunning = func() bool { return true }
	var xlog []string
	importRB(bkDir, "", "darwin", homeB, appdataB, filepath.Join(tmp, "never"), false, func(s string) { xlog = append(xlog, s) })
	rbRunning = func() bool { return false }
	check("import refuses while running", strings.Contains(strings.Join(xlog, "\n"), "RUNNING") && !exists(filepath.Join(tmp, "never")))

	// --- cross-OS mapping helpers ---
	check("mirrorKey windows drive", mirrorKeyFor(`D:\Music\Sets`, homeB, "windows") == "D/Music/Sets")
	check("mirrorKey home portable", mirrorKeyFor(filepath.Join(homeB, "Music", "DJ"), homeB, "darwin") == "Home/Music/DJ")
	d, _ := destForMusic(manifestMusic{Mirror: "Volumes/USB/Tracks"}, "darwin", "windows", `C:\Users\x`)
	check("cross-OS volume falls back to home", strings.Contains(d, "RekordboxMusic"))

	// --- v1.1: cross-OS settings repair, library placement, safety copy ---
	selftestPathFix(filepath.Join(tmp, "pf"), check)

	// --- v1.2: both directions, the repair flow, the page guard ---
	selftestFixFlow(filepath.Join(tmp, "ff"), check)
	check("selftest never asked a real rekordbox to quit", strayQuits == 0)

	fmt.Printf("selftest: %d failure(s)\n", fails)
	return fails
}
