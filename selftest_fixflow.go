package main

// v1.2 self-tests: Mac -> Windows repair, the repair flow (confirm / quit /
// apply / re-check), argument parsing, the page's request guard, and the
// pathfix hardening (atomic writes, XML escaping, exact numbers, home inference).
//
// Everything runs on temp folders. rbRunning and quitRekordbox are stubbed by
// selftest() before any of this starts; tests that need other behaviour swap
// them with withStubs and always restore them.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// A Mac-made settings file, same 12-key shape as winSettings (synthetic user "dj").
const macSettings = `<?xml version="1.0" encoding="UTF-8"?>

<PROPERTIES>
  <VALUE name="pioneerDirectory" val="/Users/dj/Library/Pioneer/rekordbox"/>
  <VALUE name="masterDbDirectory" val="/Users/dj/Library/Pioneer/rekordbox"/>
  <VALUE name="RecordSaveDirectory" val="/Users/dj/Music/rekordbox/Recording"/>
  <VALUE name="SamplerSaveDirectory" val="/Users/dj/Music/rekordbox/Sampler"/>
  <VALUE name="VisualizerDeck1Path" val="/Users/dj/Movies/rekordbox"/>
  <VALUE name="bridgeImportedLibraryFile" val="/Volumes/X/Rekordbox/automixPlaylist6.xml"/>
  <VALUE name="SharedSamples" val="/Users/Shared/Pioneer/Samples"/>
  <VALUE name="LastApp" val="/Applications/rekordbox 7.2.19/rekordbox.app"/>
  <VALUE name="CachePath" val="/Users/dj/Library/Caches/rekordbox"/>
  <VALUE name="trackAnalysisMode" val="0"/>
  <VALUE name="EffectPreset" val="/Reverb/Room"/>
  <VALUE name="SkinName" val="Dark &amp; Bright"/>
</PROPERTIES>
`

// A Mac-made options.json: library keys, a Mac-only path, plain values, a number
// too big for float64, a number with a trailing zero, and text with & < >.
const macOptions = `{"first":1,"options":[["db-path","/Users/dj/Library/Pioneer/rekordbox/master.db"],["analysis-data-root-path","/Users/dj/Library/Pioneer/rekordbox/share"],["settings-root-path","/Users/dj/Library/Application Support/Pioneer/rekordbox6"],["lang-path","/Applications/rekordbox 7.2.19/rekordbox.app/Contents/Resources/locale/english.lang"],["app_ver","7.2.19"],["dp","abc=="],["big",12345678901234567890],["ratio",1.50],["note","R&B <live>"],["flag",true],["nothing",null]],"z":"a&b"}`

// mkMacBackup writes a RekordboxBackup_* folder as the Mac build makes it.
func mkMacBackup(dir string) {
	os.MkdirAll(dir, 0755)
	man := Manifest{Tool: TOOL, Version: "1.1.0", Schema: 1, SourceOS: "darwin",
		SourceHost: "MBP", SourceHome: "/Users/dj", AppVer: "7.2.19",
		Roots: []manifestRoot{
			{Key: "settings_rb6", SourcePath: "/Users/dj/Library/Application Support/Pioneer/rekordbox6"},
			{Key: "settings_agent", SourcePath: "/Users/dj/Library/Application Support/Pioneer/rekordboxAgent"},
			{Key: "pioneer_lib", SourcePath: "/Users/dj/Library/Pioneer/rekordbox"},
		}}
	zf, _ := os.Create(filepath.Join(dir, COREZIP))
	zw := zip.NewWriter(zf)
	add := func(name, body string) { zipAddFileBytes(zw, name, []byte(body)) }
	add("core/settings_rb6/rekordbox3.settings", macSettings)
	add("core/settings_rb6/rekordbox3.backup.settings", macSettings)
	add("core/settings_agent/storage/options.json", macOptions)
	add("core/pioneer_lib/master.db", "MAC-DB")
	add("core/pioneer_lib/share/PIONEER/USBANLZ/ab/ANLZ0000.DAT", "PMAI")
	md, _ := json.Marshal(man)
	add("manifest.json", string(md))
	zw.Close()
	zf.Close()
	writeJSON(filepath.Join(dir, "manifest.json"), man)
}

// neutralTemp makes a temp folder whose path does not look like a Mac system
// path. A Windows destination is simulated with host paths, and the live check
// would (correctly) call a "/private/..." or "/tmp/..." destination foreign.
func neutralTemp(pattern string) string {
	for _, base := range []string{os.TempDir(), "/var/tmp"} {
		d, err := os.MkdirTemp(base, pattern)
		if err != nil {
			continue
		}
		if !isAbsFor(filepath.ToSlash(d), "darwin") {
			return d
		}
		os.RemoveAll(d)
	}
	d, _ := os.MkdirTemp("", pattern)
	return d
}

// mkLiveRB builds a machine of kind osn (host paths) under root: settings,
// rekordbox's own backup copy, an options.json (if given) and a library.
func mkLiveRB(root, osn, settings, options string) (home, appdata, rb6 string) {
	home = root
	appdata = filepath.Join(home, "Library", "Application Support")
	if osn == "windows" {
		appdata = filepath.Join(home, "AppData", "Roaming")
	}
	rb6 = filepath.Join(appdata, "Pioneer", "rekordbox6")
	stWrite(filepath.Join(rb6, "rekordbox3.settings"), settings)
	stWrite(filepath.Join(rb6, "rekordbox3.backup.settings"), settings)
	if options != "" {
		stWrite(filepath.Join(appdata, "Pioneer", "rekordboxAgent", "storage", "options.json"), options)
	}
	stWrite(filepath.Join(defaultLibDir(osn, home, appdata), "master.db"), "DB")
	return
}

func readStr(p string) string { b, _ := os.ReadFile(p); return string(b) }

// countOrig counts the .before-pathfix-* copies in dir (by listing, never Glob).
func countOrig(dir string) int {
	n := 0
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".before-pathfix-") {
			n++
		}
	}
	return n
}

func hasLine(out []string, want string) bool {
	for _, l := range out {
		if l == want {
			return true
		}
	}
	return false
}

func hasText(out []string, sub string) bool { return strings.Contains(strings.Join(out, "\n"), sub) }

func wellFormedXML(s string) bool {
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func optMap(b []byte) map[string]string {
	var doc struct {
		Options [][]interface{} `json:"options"`
	}
	out := map[string]string{}
	if json.Unmarshal(b, &doc) != nil {
		return out
	}
	for _, p := range doc.Options {
		if len(p) >= 2 {
			if k, ok := p[0].(string); ok {
				if v, ok := p[1].(string); ok {
					out[k] = v
				}
			}
		}
	}
	return out
}

// withStubs swaps the running check and the quit call for the length of fn.
func withStubs(running func() bool, quit func() error, fn func()) {
	r, q := rbRunning, quitRekordbox
	rbRunning, quitRekordbox = running, quit
	defer func() { rbRunning, quitRekordbox = r, q }()
	fn()
}

func flow(osn, home, appdata string, o fixOpts, in io.Reader) (int, []string) {
	var out []string
	rc := runFixFlow(osn, home, appdata, o, in, func(s string) { out = append(out, s) })
	return rc, out
}

// countReader records whether the flow ever tried to read an answer.
type countReader struct{ n int }

func (c *countReader) Read(p []byte) (int, error) { c.n++; return 0, io.EOF }

type fakeRW struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (f *fakeRW) Header() http.Header {
	if f.h == nil {
		f.h = http.Header{}
	}
	return f.h
}
func (f *fakeRW) Write(b []byte) (int, error) {
	if f.code == 0 {
		f.code = 200
	}
	return f.buf.Write(b)
}
func (f *fakeRW) WriteHeader(c int) { f.code = c }

func selftestFixFlow(tmp string, check func(string, bool)) {
	selftestMacToWindows(check)
	selftestPathfixHardening(tmp, check)
	selftestFlow(tmp, check)
	selftestFixArgs(check)
	selftestGuard(tmp, check)
	selftestReviewRound(tmp, check)
}

// ---------------------------------------------------------------- Mac -> Windows

func selftestMacToWindows(check func(string, bool)) {
	// --- which "/" values are Mac paths ---
	allRoots := true
	for _, p := range []string{"/Users/dj/x", "/Volumes/X/y", "/Applications/A.app", "/Library/Z", "/System/Q", "/private/var/x", "/opt/homebrew/bin", "/tmp/x"} {
		allRoots = allRoots && isAbsFor(p, "darwin")
	}
	check("mac paths: the eight top-level folders count", allRoots)
	check("mac paths: other '/' values are not paths", !isAbsFor("/Reverb/Room", "darwin") && !isAbsFor("/", "darwin") && !isAbsFor("/usr/local/x", "darwin") && !isAbsFor("Users/dj", "darwin"))

	// --- each mapping, darwin -> windows ---
	lib := `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox`
	m := newPathMapper("darwin", "windows", "/Users/dj", `C:\Users\DJ`)
	m.dstLib = lib
	m.addPair("/Users/dj/Library/Pioneer/rekordbox", lib)
	m.addPair("/Users/dj/Library/Application Support/Pioneer/rekordbox6", `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox6`)
	v, ch, drop := m.mapPath("/Users/dj/Music/rekordbox/Recording")
	check("mac>win: Music re-rooted to the Windows home", ch && !drop && v == "C:/Users/DJ/Music/rekordbox/Recording")
	v, ch, drop = m.mapPath("/Users/dj/Movies/rekordbox")
	check("mac>win: Movies -> Videos", ch && !drop && v == "C:/Users/DJ/Videos/rekordbox")
	v, _, drop = m.mapPath("/Users/dj/Library/Pioneer/rekordbox/share/x")
	check("mac>win: library folder -> %APPDATA% library (explicit pair)", !drop && v == "C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox/share/x")
	v, _, drop = m.mapPath("/Users/dj/Library/Application Support/Pioneer/rekordbox6/x")
	check("mac>win: rekordbox6 folder -> %APPDATA% rekordbox6", !drop && v == "C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox6/x")
	_, _, drop = m.mapPath("/Volumes/X/Rekordbox/a.xml")
	check("mac>win: /Volumes/X path dropped", drop)
	_, _, drop = m.mapPath("/Users/Shared/Pioneer/Samples")
	check("mac>win: /Users/Shared path dropped", drop)
	_, _, drop = m.mapPath("/Applications/rekordbox 7.2.19/rekordbox.app")
	check("mac>win: /Applications path dropped", drop)
	v, ch, drop = m.mapPath("/Users/dj/Library/Caches/rekordbox")
	check("mac>win: other ~/Library path dropped, never <home>\\Library", drop && !ch && v == "/Users/dj/Library/Caches/rekordbox")
	v, ch, drop = m.mapPath("/Reverb/Room")
	check("mac>win: '/'-leading non-path value untouched and not dropped", !ch && !drop && v == "/Reverb/Room")
	v, ch, drop = m.mapPath("0")
	check("mac>win: plain value untouched", !ch && !drop && v == "0")
	v, _, _ = m.mapPath("/Users/dj")
	check("mac>win: the home folder itself maps to the home", v == "C:/Users/DJ")

	wm := newPathMapper("windows", "darwin", `C:\Users\DJ`, "/Users/dj")
	_, _, drop = wm.mapPath(`C:\Users\DJ\AppData\Local\Temp\x`)
	check("win>mac: other AppData path dropped, never <home>/AppData", drop)
	v, ch, drop = wm.mapPath(`C:/Users/DJ/appdata`)
	check("win>mac: the AppData folder itself is dropped (any case)", drop && !ch && v == "C:/Users/DJ/appdata")
	sm := newPathMapper("darwin", "darwin", "/Users/old", "/Users/new")
	v, _, drop = sm.mapPath("/Users/old/Library/Caches/x")
	check("same OS, new user: ~/Library is re-rooted (not dropped)", !drop && v == "/Users/new/Library/Caches/x")
	sw := newPathMapper("windows", "windows", `C:\Users\Old`, `C:\Users\New`)
	v, _, drop = sw.mapPath(`C:\Users\Old\AppData\Local\x`)
	check("same OS, new user (Windows): AppData is re-rooted", !drop && v == "C:/Users/New/AppData/Local/x")

	// --- the walk over path segments (a lower-cased copy can change length) ---
	r, ok := under("C:/Users/İX/Music/a", "C:/Users/İX", "windows")
	check("under: byte length changes under ToLower (İ) don't shift the slice", ok && r == "Music/a")
	r, ok = under(`C:\USERS\dj\Music\a`, `c:\users\DJ`, "windows")
	check("under: Windows match ignores case, rest keeps its own case", ok && r == "Music/a")
	_, ok = under("/Users/dj2/x", "/Users/dj", "darwin")
	check("under: a folder name that only starts the same is not below it", !ok)
	_, ok = under("/Users/DJ/x", "/Users/dj", "darwin")
	check("under: Mac match is case-sensitive", !ok)

	// --- library key pointing under an unmapped ~/Library folder ---
	in := "<PROPERTIES>\n  <VALUE name=\"pioneerDirectory\" val=\"/Users/dj/Library/Caches/rb\"/>\n</PROPERTIES>\n"
	lo, chs := m.rewriteSettingsXML([]byte(in), "f")
	check("mac>win: a library key under an unmapped ~/Library goes to the library", len(chs) == 1 && !chs[0].Dropped && strings.Contains(string(lo), `val="C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox"`))

	// --- XML: unescape before mapping, escape after ---
	xm := newPathMapper("windows", "darwin", `C:\Users\R&B`, "/Users/rb")
	xin := "<PROPERTIES>\n  <VALUE name=\"A\" val=\"C:/Users/R&amp;B/Music/a &amp; b\"/>\n  <VALUE name=\"Skin\" val=\"A &amp; B\"/>\n  <VALUE   name=\"Odd\"  val=\"1\"   />\n  <VALUE name=\"Apos\" val=\"it&apos;s &#38; co\"/>\n  <VALUE name=\"U\" val=\"C:/Users/R&amp;B/Music/caf&#233;\"/>\n</PROPERTIES>\n"
	xo, xc := xm.rewriteSettingsXML([]byte(xin), "f")
	xs := string(xo)
	check("xml: an &amp; in the old home still matches it", len(xc) == 2 && !xc[0].Dropped && strings.Contains(xs, `<VALUE name="A" val="/Users/rb/Music/a &amp; b"/>`))
	check("xml: numeric character references are decoded before mapping", strings.Contains(xs, `<VALUE name="U" val="/Users/rb/Music/café"/>`))
	check("xml: unchanged lines stay byte-identical (even odd entities and spacing)", strings.Contains(xs, "  <VALUE name=\"Skin\" val=\"A &amp; B\"/>\n") && strings.Contains(xs, "  <VALUE   name=\"Odd\"  val=\"1\"   />\n") && strings.Contains(xs, "  <VALUE name=\"Apos\" val=\"it&apos;s &#38; co\"/>\n"))
	check("xml: rewritten file is well-formed", wellFormedXML(xs))
	wm2 := newPathMapper("darwin", "windows", "/Users/dj", `C:\Users\R&B`)
	yo, yc := wm2.rewriteSettingsXML([]byte("<PROPERTIES>\n  <VALUE name=\"A\" val=\"/Users/dj/Music/x\"/>\n</PROPERTIES>\n"), "f")
	check("xml: a new home with & is escaped on the way out", len(yc) == 1 && yc[0].To == "C:/Users/R&B/Music/x" &&
		strings.Contains(string(yo), `val="C:/Users/R&amp;B/Music/x"`) && wellFormedXML(string(yo)))

	// --- options.json: exact numbers, no HTML escaping, only "options" touched ---
	om := newPathMapper("darwin", "windows", "/Users/dj", `C:\Users\DJ`)
	om.dstLib = lib
	om.dstRb6 = `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox6`
	om.addPair("/Users/dj/Library/Pioneer/rekordbox", lib)
	om.addPair("/Users/dj/Library/Application Support/Pioneer/rekordbox6", om.dstRb6)
	nb, och, oerr := om.rewriteAgentOptions([]byte(macOptions), "options.json")
	ns := string(nb)
	opt := optMap(nb)
	check("options: rewrite succeeds", oerr == nil && len(och) == 4)
	check("options: big number keeps every digit", strings.Contains(ns, `["big",12345678901234567890]`))
	check("options: 1.50 stays 1.50", strings.Contains(ns, `["ratio",1.50]`))
	check("options: & < > are not turned into \\u00xx", strings.Contains(ns, `["note","R&B <live>"]`) && !strings.Contains(ns, `\u00`))
	check("options: bool and null survive", strings.Contains(ns, `["flag",true],["nothing",null]`))
	check("options: everything outside \"options\" is byte-identical", strings.HasPrefix(ns, `{"first":1,"options":[`) && strings.HasSuffix(ns, `],"z":"a&b"}`))
	check("options: Windows db-path uses backslashes", opt["db-path"] == `C:\Users\DJ\AppData\Roaming\Pioneer\rekordbox\master.db`)
	check("options: other Windows keys keep forward slashes",
		opt["analysis-data-root-path"] == "C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox/share" &&
			opt["settings-root-path"] == "C:/Users/DJ/AppData/Roaming/Pioneer/rekordbox6")
	_, langKept := opt["lang-path"]
	check("options: Mac-only lang-path removed, plain values kept", !langKept && opt["app_ver"] == "7.2.19" && opt["dp"] == "abc==")
	om3 := newPathMapper("darwin", "darwin", "/Users/dj", "/Users/dj")
	spaced := "{\"options\": [ [\"app_ver\", \"7\"] ,\n  [\"x\", \"/Users/dj/a\"] ]}\n"
	nb3, ch3, _ := om3.rewriteAgentOptions([]byte(spaced), "options.json")
	check("options: nothing to change -> the file comes back byte-identical", len(ch3) == 0 && string(nb3) == spaced)
	om2 := newPathMapper("windows", "darwin", `C:\Users\DJ`, "/Users/dj")
	om2.dstLib = "/Users/dj/Library/Pioneer/rekordbox"
	nb2, _, _ := om2.rewriteAgentOptions([]byte(winOptions), "options.json")
	check("options: a Mac destination keeps forward slashes in db-path", optMap(nb2)["db-path"] == "/Users/dj/Library/Pioneer/rekordbox/master.db")

	// --- full Mac -> Windows restore (Windows destination simulated on host paths) ---
	root := neutralTemp("rbmfix")
	defer os.RemoveAll(root)
	bk := filepath.Join(root, "macbk", "RekordboxBackup_test")
	mkMacBackup(bk)
	whome := filepath.Join(root, "R&B") // a destination home with & in it
	wapp := filepath.Join(whome, "AppData", "Roaming")
	wlib := filepath.Join(wapp, "Pioneer", "rekordbox")
	wrb6 := filepath.Join(wapp, "Pioneer", "rekordbox6")
	wagent := filepath.Join(wapp, "Pioneer", "rekordboxAgent")

	var dl []string
	importRB(bk, "", "windows", whome, wapp, "", true, func(s string) { dl = append(dl, s) })
	check("mac->win dry-run lists the settings repair", hasText(dl, "would be repaired") && hasText(dl, "pioneerDirectory"))
	check("mac->win dry-run wrote nothing", !exists(wlib) && !exists(wrb6))
	var rl []string
	importRB(bk, "", "windows", whome, wapp, "", false, func(s string) { rl = append(rl, s) })
	check("mac->win library restored into %APPDATA%\\Pioneer\\rekordbox", readStr(filepath.Join(wlib, "master.db")) == "MAC-DB" && isFile(filepath.Join(wlib, "share", "PIONEER", "USBANLZ", "ab", "ANLZ0000.DAT")))
	s := readStr(filepath.Join(wrb6, "rekordbox3.settings"))
	get := func(k string) (string, bool) { return settingVal([]byte(s), k) }
	pd, _ := get("pioneerDirectory")
	md, _ := get("masterDbDirectory")
	rec, _ := get("RecordSaveDirectory")
	smp, _ := get("SamplerSaveDirectory")
	vis, _ := get("VisualizerDeck1Path")
	_, bridge := get("bridgeImportedLibraryFile")
	_, shared := get("SharedSamples")
	_, app := get("LastApp")
	_, cache := get("CachePath")
	tam, _ := get("trackAnalysisMode")
	fx, fxKept := get("EffectPreset")
	check("mac->win settings: pioneerDirectory -> Windows library", xmlUnescape(pd) == render(wlib))
	check("mac->win settings: masterDbDirectory -> Windows library", xmlUnescape(md) == render(wlib))
	check("mac->win settings: Music path re-rooted", xmlUnescape(rec) == render(whome)+"/Music/rekordbox/Recording" && xmlUnescape(smp) == render(whome)+"/Music/rekordbox/Sampler")
	check("mac->win settings: Movies -> Videos", xmlUnescape(vis) == render(whome)+"/Videos/rekordbox")
	check("mac->win settings: /Volumes, /Users/Shared, /Applications, ~/Library paths removed", !bridge && !shared && !app && !cache)
	check("mac->win settings: plain value and '/'-leading non-path kept", tam == "0" && fxKept && fx == "/Reverb/Room")
	check("mac->win settings: &amp; value byte-identical", strings.Contains(s, `<VALUE name="SkinName" val="Dark &amp; Bright"/>`))
	check("mac->win settings: file with & in the new home is well-formed XML", wellFormedXML(s) && strings.Contains(s, "R&amp;B"))
	bs := readStr(filepath.Join(wrb6, "rekordbox3.backup.settings"))
	bpd, _ := settingVal([]byte(bs), "pioneerDirectory")
	check("mac->win settings: rekordbox's own backup copy repaired too", xmlUnescape(bpd) == render(wlib))
	ob, _ := filepath.Glob(filepath.Join(wrb6, "rekordbox3.settings.before-pathfix-*"))
	check("mac->win settings: original kept", len(ob) == 1 && readStr(ob[0]) == macSettings)
	ojs := readStr(filepath.Join(wagent, "storage", "options.json"))
	opts := optMap([]byte(ojs))
	check("mac->win options: db-path backslashes, others forward",
		opts["db-path"] == strings.ReplaceAll(render(wlib)+"/master.db", "/", `\`) &&
			opts["analysis-data-root-path"] == render(wlib)+"/share" && opts["settings-root-path"] == render(wrb6))
	check("mac->win options: exact number, & and untouched neighbours", strings.Contains(ojs, `["big",12345678901234567890]`) && strings.Contains(ojs, `["note","R&B <live>"]`) && strings.HasSuffix(ojs, `],"z":"a&b"}`))
	check("mac->win restored settings pass the health check", len(settingsHealthWarnings("windows", whome, wapp)) == 0)

	// --- live repair of a Windows machine broken by a verbatim Mac restore ---
	bhome := filepath.Join(root, "broken")
	bh, bapp, brb6 := mkLiveRB(bhome, "windows", macSettings, macOptions)
	warns := settingsHealthWarnings("windows", bh, bapp)
	_, foreign := liveMapper("windows", bh, bapp)
	check("health: a Mac-restored Windows machine is flagged", len(warns) == 1 && strings.Contains(warns[0], "Unable to use or edit track analysis data"))
	check("health: 9 values x 2 settings files + 4 option values; non-paths not counted", len(foreign) == 22)
	rc, out := flow("windows", bh, bapp, fixOpts{Yes: true}, nil)
	ls := readStr(filepath.Join(brb6, "rekordbox3.settings"))
	lrec, _ := settingVal([]byte(ls), "RecordSaveDirectory")
	lpd, _ := settingVal([]byte(ls), "pioneerDirectory")
	check("mac->win live repair: exit 0, healthy line, library + Music fixed",
		rc == 0 && hasLine(out, healthyLine) && xmlUnescape(lpd) == render(defaultLibDir("windows", bh, bapp)) && xmlUnescape(lrec) == render(bh)+"/Music/rekordbox/Recording")
	lopts := optMap([]byte(readStr(filepath.Join(bapp, "Pioneer", "rekordboxAgent", "storage", "options.json"))))
	check("mac->win live repair: db-path in Windows form", lopts["db-path"] == strings.ReplaceAll(render(defaultLibDir("windows", bh, bapp))+"/master.db", "/", `\`))
	rc, out = flow("windows", bh, bapp, fixOpts{Yes: true}, nil)
	check("mac->win live repair: second run finds nothing to do", rc == 0 && hasLine(out, healthyLine) && len(settingsHealthWarnings("windows", bh, bapp)) == 0)
}

// ---------------------------------------------------------------- pathfix hardening

func selftestPathfixHardening(tmp string, check func(string, bool)) {
	// --- old-home inference ---
	check("home: Shared and Guest are never a home", bestHome([]string{"/Users/Shared/a", "/Users/Shared/b", "/Users/Guest/c", "/Users/dj/x"}, "darwin") == "/Users/dj")
	check("home: only shared accounts -> no home", bestHome([]string{"/Users/Shared/a", "/Users/Guest/c"}, "darwin") == "")
	check("home: Public, Default and All Users are never a home (any drive)",
		bestHome([]string{`C:/Users/Public/a`, `D:\Users\Public\b`, `C:/Users/Default/c`, `C:/Users/All Users/d`, `C:/Users/Real/e`}, "windows") == `C:\Users\Real`)
	check("home: the most frequent home wins over the first seen", bestHome([]string{"/Users/a/x", "/Users/b/y", "/Users/b/z"}, "darwin") == "/Users/b")
	check("home: a tie goes to the first seen", bestHome([]string{"/Users/b/x", "/Users/a/y", "/Users/a/z", "/Users/b/w"}, "darwin") == "/Users/b")
	check("home: Windows names match ignoring case", bestHome([]string{`C:/Users/DJ/a`, `c:\users\dj\b`, `C:/Users/Other/c`}, "windows") == `C:\Users\DJ`)

	// settings AND options.json both count
	h1, a1, rb1 := mkLiveRB(filepath.Join(tmp, "inf1"), "darwin",
		"<PROPERTIES>\n  <VALUE name=\"RecordSaveDirectory\" val=\"C:/Users/Old/Music/a\"/>\n</PROPERTIES>\n",
		`{"options":[["x1","C:/Users/Newer/Music/b"],["x2","C:/Users/Newer/Videos/c"],["x3","C:/Users/Newer/Docs/d"]]}`)
	rc, _ := flow("darwin", h1, a1, fixOpts{Yes: true}, nil)
	s1 := readStr(filepath.Join(rb1, "rekordbox3.settings"))
	_, oldKept := settingVal([]byte(s1), "RecordSaveDirectory")
	o1 := optMap([]byte(readStr(filepath.Join(a1, "Pioneer", "rekordboxAgent", "storage", "options.json"))))
	check("home inference counts options.json values too", rc == 0 && o1["x1"] == render(h1)+"/Music/b" && o1["x2"] == render(h1)+"/Movies/c" && !oldKept)
	h2, a2, rb2 := mkLiveRB(filepath.Join(tmp, "inf2"), "darwin",
		"<PROPERTIES>\n  <VALUE name=\"k1\" val=\"C:/Users/First/a\"/>\n  <VALUE name=\"k2\" val=\"C:/Users/Second/b\"/>\n</PROPERTIES>\n", "")
	flow("darwin", h2, a2, fixOpts{Yes: true}, nil)
	s2 := readStr(filepath.Join(rb2, "rekordbox3.settings"))
	k1, k1ok := settingVal([]byte(s2), "k1")
	_, k2ok := settingVal([]byte(s2), "k2")
	check("home inference: a tie keeps the first home seen", k1ok && k1 == render(h2)+"/a" && !k2ok)
	h3, a3, rb3 := mkLiveRB(filepath.Join(tmp, "inf3"), "darwin",
		"<PROPERTIES>\n  <VALUE name=\"p1\" val=\"C:/Users/Public/a\"/>\n  <VALUE name=\"p2\" val=\"C:/Users/Public/b\"/>\n  <VALUE name=\"p3\" val=\"C:/Users/Public/c\"/>\n  <VALUE name=\"r\" val=\"C:/Users/Real/y\"/>\n</PROPERTIES>\n", "")
	flow("darwin", h3, a3, fixOpts{Yes: true}, nil)
	s3 := readStr(filepath.Join(rb3, "rekordbox3.settings"))
	ry, ryok := settingVal([]byte(s3), "r")
	check("home inference: C:/Users/Public is skipped", ryok && ry == render(h3)+"/y")

	h4, a4, rb4 := mkLiveRB(filepath.Join(tmp, "inf4"), "darwin",
		"<PROPERTIES>\n  <VALUE name=\"r\" val=\"C:/Users/R&amp;B/Music/x\"/>\n</PROPERTIES>\n", "")
	flow("darwin", h4, a4, fixOpts{Yes: true}, nil)
	r4, r4ok := settingVal([]byte(readStr(filepath.Join(rb4, "rekordbox3.settings"))), "r")
	check("live: an old home with & (written &amp;) is recognised and mapped", r4ok && r4 == render(h4)+"/Music/x")

	// Mac -> Windows live: folders below the old library / rekordbox6 map through the inferred pairs
	hm, am, rbm := mkLiveRB(neutralTemp("rbmpair"), "windows",
		"<PROPERTIES>\n  <VALUE name=\"a\" val=\"/Users/dj/Library/Pioneer/rekordbox/share/PIONEER\"/>\n"+
			"  <VALUE name=\"b\" val=\"/Users/dj/Library/Application Support/Pioneer/rekordbox6/skins\"/>\n"+
			"  <VALUE name=\"c\" val=\"/Users/dj/Library/Application Support/Pioneer/rekordboxAgent/storage\"/>\n</PROPERTIES>\n", "")
	defer os.RemoveAll(hm)
	flow("windows", hm, am, fixOpts{Yes: true}, nil)
	pf := readStr(filepath.Join(rbm, "rekordbox3.settings"))
	va, _ := settingVal([]byte(pf), "a")
	vb, _ := settingVal([]byte(pf), "b")
	vc, _ := settingVal([]byte(pf), "c")
	check("mac>win live: old library, rekordbox6 and Agent sub-folders map to this machine's",
		va == render(defaultLibDir("windows", hm, am))+"/share/PIONEER" && vb == render(rbm)+"/skins" && vc == render(filepath.Join(am, "Pioneer", "rekordboxAgent"))+"/storage")

	// --- the check covers every settings file and every options.json value ---
	hc := filepath.Join(tmp, "cover")
	clean := "<PROPERTIES>\n  <VALUE name=\"trackAnalysisMode\" val=\"0\"/>\n</PROPERTIES>\n"
	hc, ac, rbc := mkLiveRB(hc, "darwin", clean, `{"options":[["lang-path","C:/Program Files/Pioneer/english.lang"],["app_ver","7"]]}`)
	stWrite(filepath.Join(rbc, "rekordbox3.backup.settings"), "<PROPERTIES>\n  <VALUE name=\"RecordSaveDirectory\" val=\"C:/Users/DJ/Music/a\"/>\n</PROPERTIES>\n")
	_, fl := liveMapper("darwin", hc, ac)
	names := ""
	for _, f := range fl {
		names += f.String() + "\n"
	}
	check("foreign list: includes rekordbox3.backup.settings and any options.json key, each naming its file",
		len(fl) == 2 && strings.Contains(names, "rekordbox3.backup.settings: RecordSaveDirectory = C:/Users/DJ/Music/a") && strings.Contains(names, "options.json: lang-path = C:/Program Files/Pioneer/english.lang"))
	check("foreign list: the health warning counts both", len(settingsHealthWarnings("darwin", hc, ac)) == 1 && strings.Contains(settingsHealthWarnings("darwin", hc, ac)[0], "2 setting(s)"))
	rc, _ = flow("darwin", hc, ac, fixOpts{Yes: true}, nil)
	check("foreign list: the repair fixes what the check found (check and repair agree)", rc == 0 && len(settingsHealthWarnings("darwin", hc, ac)) == 0)

	// --- a home folder containing [ ] (filepath.Glob would break) ---
	hb, ab, rbb := mkLiveRB(filepath.Join(tmp, "ho[me]x"), "darwin", winSettings, winOptions)
	check("settingsFiles: a '[' in the path still finds both files", len(settingsFiles(rbb)) == 2)
	rc, _ = flow("darwin", hb, ab, fixOpts{Yes: true}, nil)
	bfix := readStr(filepath.Join(rbb, "rekordbox3.settings"))
	bpd, _ := settingVal([]byte(bfix), "pioneerDirectory")
	check("repair works with '[' in the home folder", rc == 0 && bpd == render(filepath.Join(hb, "Library", "Pioneer", "rekordbox")) && len(settingsHealthWarnings("darwin", hb, ab)) == 0)

	// --- settingsFiles ignores our own leftovers ---
	stWrite(filepath.Join(rbb, ".rbm-pathfix-123.tmp"), "x")
	os.MkdirAll(filepath.Join(rbb, "rekordbox3.dir.settings"), 0755)
	check("settingsFiles: ignores .before-pathfix copies, temp files and folders", len(settingsFiles(rbb)) == 2)
	tmpName := strings.Replace(atomicTmpPattern, "*", "123456", 1)
	matches, _ := filepath.Match("rekordbox3*.settings*", tmpName)
	check("atomic temp names never match the settings pattern", !matches)

	// --- atomic write, kept mode, never-overwritten originals ---
	prev := pathfixStamp
	pathfixStamp = func() string { return "T1" }
	defer func() { pathfixStamp = prev }()
	ha, aa, rba := mkLiveRB(filepath.Join(tmp, "atomic"), "darwin", winSettings, winOptions)
	sp := filepath.Join(rba, "rekordbox3.settings")
	op := filepath.Join(aa, "Pioneer", "rekordboxAgent", "storage", "options.json")
	if runtime.GOOS != "windows" {
		os.Chmod(sp, 0640)
		os.Chmod(op, 0600)
	}
	before, _ := os.Stat(sp)
	stWrite(sp+".before-pathfix-T1", "KEEP-ME")
	rc, _ = flow("darwin", ha, aa, fixOpts{Yes: true}, nil)
	after, _ := os.Stat(sp)
	check("write is atomic: the file was replaced, not rewritten in place", rc == 0 && before != nil && after != nil && !os.SameFile(before, after))
	check("a saved copy that already exists is never overwritten", readStr(sp+".before-pathfix-T1") == "KEEP-ME" && readStr(sp+".before-pathfix-T1-2") == winSettings)
	if runtime.GOOS != "windows" {
		fi1, _ := os.Stat(sp)
		fi2, _ := os.Stat(op)
		fi3, _ := os.Stat(sp + ".before-pathfix-T1-2")
		check("file mode kept (settings, options.json) and on the saved copy",
			fi1 != nil && fi2 != nil && fi3 != nil && fi1.Mode().Perm() == 0640 && fi2.Mode().Perm() == 0600 && fi3.Mode().Perm() == 0640)
	}
	leftover := false
	ents, _ := os.ReadDir(rba)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".rbm-pathfix-") {
			leftover = true
		}
	}
	check("no temp file is left behind", !leftover)
	second := strings.Replace(winSettings, "RecordSaveDirectory", "RecordSave2", 1)
	stWrite(sp, second)
	flow("darwin", ha, aa, fixOpts{Yes: true}, nil)
	check("a second repair in the same second adds -3, keeping -2 intact", readStr(sp+".before-pathfix-T1-3") == second && readStr(sp+".before-pathfix-T1-2") == winSettings)
}

// ---------------------------------------------------------------- the repair flow

func selftestFlow(tmp string, check func(string, bool)) {
	oldSleep := fixSleep
	defer func() { fixSleep = oldSleep }()
	sleeps := 0
	fixSleep = func(time.Duration) { sleeps++ }

	mkBroken := func(name string) (home, appdata, rb6 string) {
		return mkLiveRB(filepath.Join(tmp, name), "darwin", winSettings, winOptions)
	}
	untouched := func(rb6 string) bool {
		return readStr(filepath.Join(rb6, "rekordbox3.settings")) == winSettings &&
			readStr(filepath.Join(rb6, "rekordbox3.backup.settings")) == winSettings && countOrig(rb6) == 0
	}
	fixedOK := func(home, appdata, rb6 string) bool {
		pd, _ := settingVal([]byte(readStr(filepath.Join(rb6, "rekordbox3.settings"))), "pioneerDirectory")
		return pd == render(filepath.Join(home, "Library", "Pioneer", "rekordbox")) && len(settingsHealthWarnings("darwin", home, appdata)) == 0
	}
	running := func() bool { return true }
	quits := 0
	countQuit := func() error { quits++; return nil }

	// healthy: say so, change nothing, never quit
	hh, ha, hrb := mkBroken("healthy")
	runFixFlow("darwin", hh, ha, fixOpts{Yes: true}, nil, func(string) {})
	quits = 0
	var rc int
	var out []string
	withStubs(running, countQuit, func() { rc, out = flow("darwin", hh, ha, fixOpts{}, &countReader{}) })
	check("flow: healthy settings -> exit 0 and the exact healthy line", rc == 0 && hasLine(out, "rekordbox settings look healthy"))
	check("flow: healthy settings never ask rekordbox to quit and write nothing more", quits == 0 && countOrig(hrb) == 2)

	// decline / no answer
	for _, ans := range []string{"n\n", "no\n", "\n", "yess\n", "y e s\n", "yes please\n", "ye\n"} {
		h, a, rb := mkBroken("decl")
		quits = 0
		cr := strings.NewReader(ans)
		withStubs(running, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{}, cr) })
		check(fmt.Sprintf("flow: answer %q declines (exit 2, nothing written, no quit)", ans),
			rc == 2 && untouched(rb) && quits == 0 && hasLine(out, "Nothing was changed."))
		os.RemoveAll(filepath.Join(tmp, "decl"))
	}
	h, a, rb := mkBroken("eof")
	withStubs(running, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{}, strings.NewReader("")) })
	check("flow: EOF (no answer) -> exit 2, nothing written", rc == 2 && untouched(rb) && hasLine(out, "Nothing was changed."))
	h, a, rb = mkBroken("nilin")
	withStubs(running, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{}, nil) })
	check("flow: no input at all -> exit 2, nothing written", rc == 2 && untouched(rb))

	// accept
	for _, ans := range []string{"y\n", "yes\n", "YES\n", "  Yes  \r\n", "Y\n", "yes"} {
		h, a, rb := mkBroken("acc")
		quits = 0
		withStubs(func() bool { return false }, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{}, strings.NewReader(ans)) })
		check(fmt.Sprintf("flow: answer %q goes ahead (exit 0, healthy line, no quit needed)", ans), rc == 0 && quits == 0 && fixedOK(h, a, rb) && hasLine(out, "rekordbox settings look healthy"))
		os.RemoveAll(filepath.Join(tmp, "acc"))
	}

	// --yes: no prompt, no read
	h, a, rb = mkBroken("yes")
	cr := &countReader{}
	quits = 0
	withStubs(func() bool { return false }, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, cr) })
	check("flow: --yes applies without asking or reading input", rc == 0 && cr.n == 0 && quits == 0 && fixedOK(h, a, rb) && hasLine(out, "rekordbox settings look healthy") && hasText(out, "Open rekordbox now"))
	check("flow: applied settings keep the originals", countOrig(rb) == 2 && readStr(filepath.Join(rb, firstOrig(rb))) == winSettings)

	// dry-run never quits, never writes, never reads
	for _, o := range []fixOpts{{DryRun: true}, {DryRun: true, Yes: true}} {
		h, a, rb := mkBroken("dry")
		quits = 0
		cr := &countReader{}
		withStubs(running, countQuit, func() { rc, out = flow("darwin", h, a, o, cr) })
		check(fmt.Sprintf("flow: dry-run %+v -> exit 0, nothing written, never quits, never asks", o),
			rc == 0 && untouched(rb) && quits == 0 && cr.n == 0 && hasText(out, "Would repair") && hasText(out, "pioneerDirectory"))
		os.RemoveAll(filepath.Join(tmp, "dry"))
	}

	// quit succeeds: asked once, nothing written until it is gone
	h, a, rb = mkBroken("quitok")
	quits, sleeps = 0, 0
	open, after := true, 0
	unchangedAtQuit := false
	withStubs(func() bool {
		if quits > 0 {
			after++
			if after >= 4 {
				open = false
			}
		}
		return open
	}, func() error {
		quits++
		unchangedAtQuit = untouched(rb)
		return nil
	}, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, nil) })
	check("flow: rekordbox open -> asked once to quit, waited, then repaired (exit 0)", rc == 0 && quits == 1 && sleeps >= 1 && sleeps < quitWaitSeconds && fixedOK(h, a, rb))
	check("flow: nothing is written before rekordbox has quit", unchangedAtQuit)
	check("flow: tells the user to answer a save dialog", hasText(out, "save"))

	// quit asked, but the app never closes: no write, exit 1
	h, a, rb = mkBroken("quitfail")
	quits, sleeps = 0, 0
	withStubs(running, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, nil) })
	check("flow: rekordbox never closes -> exit 1, ERROR, nothing written", rc == 1 && untouched(rb) && hasText(out, "ERROR") && quits == 1)
	check("flow: waits exactly 60 one-second checks", sleeps == quitWaitSeconds && quitWaitSeconds == 60)
	// the quit call itself fails, the user closes it by hand during the wait
	h, a, rb = mkBroken("quitmanual")
	open, after = true, 0
	withStubs(func() bool {
		if after++; after > 5 {
			open = false
		}
		return open
	}, func() error { return fmt.Errorf("no permission") }, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, nil) })
	check("flow: a failed quit request still waits for a manual close", rc == 0 && fixedOK(h, a, rb) && hasText(out, "close it yourself"))

	// an options.json that can't be read: reported, exit 1, the settings are still repaired
	h, a, rb = mkLiveRB(filepath.Join(tmp, "badopt"), "darwin", winSettings, "{this is not json")
	withStubs(func() bool { return false }, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, nil) })
	bpd, _ := settingVal([]byte(readStr(filepath.Join(rb, "rekordbox3.settings"))), "pioneerDirectory")
	check("flow: an unreadable options.json is reported and exits 1", rc == 1 && hasText(out, "options.json unreadable") && bpd == render(filepath.Join(h, "Library", "Pioneer", "rekordbox")))

	// items remain after the apply (the folder can't be written): exit 1, listed
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		check("flow: remaining items exit 1 (skipped: needs a non-root Unix user)", true)
	} else {
		h, a, rb = mkBroken("locked")
		os.Chmod(rb, 0555)
		withStubs(func() bool { return false }, countQuit, func() { rc, out = flow("darwin", h, a, fixOpts{Yes: true}, nil) })
		os.Chmod(rb, 0755)
		check("flow: items remain after the apply -> exit 1", rc == 1 && hasText(out, "still point at another computer"))
		check("flow: every remaining item is listed with its file", hasText(out, "  rekordbox3.settings: pioneerDirectory = ") && hasText(out, "WARNING"))
		tail := ""
		for i, l := range out {
			if strings.Contains(l, "still point at another computer") {
				tail = strings.Join(out[i:], "\n")
			}
		}
		check("flow: the final check reads the disk (the options.json that WAS fixed is not listed)",
			tail != "" && strings.Contains(tail, "rekordbox3.backup.settings: pioneerDirectory") && !strings.Contains(tail, "options.json"))
	}

	// the browser page's route: Confirm is the yes, POST only
	hp, ap, rbp := mkBroken("page")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/fixpaths", fixpathsHandler("darwin", hp, ap))
	call := func(method, body string) (int, string) {
		rw := &fakeRW{}
		req, _ := http.NewRequest(method, "http://127.0.0.1:1/api/fixpaths", strings.NewReader(body))
		mux.ServeHTTP(rw, req)
		if rw.code == 0 {
			rw.code = 200
		}
		return rw.code, rw.buf.String()
	}
	code, _ := call("GET", "")
	check("page: GET /api/fixpaths is refused (405), nothing changes", code == http.StatusMethodNotAllowed && untouched(rbp))
	code, body := call("POST", `{"dryRun":false,"confirm":false}`)
	check("page: a real repair without Confirm does nothing", code == 200 && strings.Contains(body, "confirm") && untouched(rbp))
	code, body = call("POST", `{"dryRun":true,"confirm":false}`)
	check("page: dry run lists changes and writes nothing", code == 200 && strings.Contains(body, "Would repair") && untouched(rbp))
	quits = 0
	withStubs(running, countQuit, func() { code, body = call("POST", `{"dryRun":true,"confirm":true}`) })
	check("page: dry run + Confirm is still a dry run and never quits rekordbox", quits == 0 && untouched(rbp))
	withStubs(func() bool { return false }, countQuit, func() { code, body = call("POST", `{"dryRun":false,"confirm":true}`) })
	check("page: Confirm runs the same flow and repairs", code == 200 && fixedOK(hp, ap, rbp) && strings.Contains(body, "rekordbox settings look healthy"))
}

func firstOrig(dir string) string {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "rekordbox3.settings.before-pathfix-") {
			return e.Name()
		}
	}
	return ""
}

// ---------------------------------------------------------------- arguments

func selftestFixArgs(check func(string, bool)) {
	// the quit request is polite on every OS: never a force kill
	n, a := quitCommand("darwin")
	check("quit request (Mac): osascript quit app \"rekordbox\"", n == "osascript" && len(a) == 2 && a[0] == "-e" && a[1] == `quit app "rekordbox"`)
	n, a = quitCommand("windows")
	check("quit request (Windows): taskkill /IM rekordbox.exe, no /F", n == "taskkill" && len(a) == 2 && a[0] == "/IM" && a[1] == "rekordbox.exe")
	noForce := true
	for _, osn := range []string{"darwin", "windows", "linux"} {
		n, a := quitCommand(osn)
		all := strings.ToLower(n + " " + strings.Join(a, " "))
		for _, bad := range []string{"/f", "-f", "-9", "kill", "force", "pkill", "-kill", "sigkill"} {
			if strings.Contains(strings.ReplaceAll(all, "taskkill", ""), bad) {
				noForce = false
			}
		}
	}
	n, _ = quitCommand("linux")
	check("quit request: no force flag or kill anywhere; unknown OS has none", noForce && n == "")

	type tc struct {
		args    []string
		o       fixOpts
		help    bool
		wantErr bool
	}
	cases := []tc{
		{nil, fixOpts{}, false, false},
		{[]string{"--dry-run"}, fixOpts{DryRun: true}, false, false},
		{[]string{"--yes"}, fixOpts{Yes: true}, false, false},
		{[]string{"--help"}, fixOpts{}, true, false},
		{[]string{"--yes", "--dry-run"}, fixOpts{DryRun: true, Yes: true}, false, false},
		{[]string{"--dry-run", "--yes"}, fixOpts{DryRun: true, Yes: true}, false, false},
		{[]string{"--help", "--yes"}, fixOpts{Yes: true}, true, false},
		{[]string{"--dryrun"}, fixOpts{}, false, true},
		{[]string{"-dry-run"}, fixOpts{}, false, true},
		{[]string{"--dry-run=true"}, fixOpts{}, false, true},
		{[]string{"--DRY-RUN"}, fixOpts{}, false, true},
		{[]string{"-y"}, fixOpts{}, false, true},
		{[]string{"-h"}, fixOpts{}, false, true},
		{[]string{"yes"}, fixOpts{}, false, true},
		{[]string{"--dry-run", "--bogus"}, fixOpts{}, false, true},
		{[]string{"--bogus", "--dry-run"}, fixOpts{}, false, true},
		{[]string{"--help", "--dryrun"}, fixOpts{}, false, true},
	}
	for _, c := range cases {
		o, help, err := parseFixArgs(c.args)
		ok := (err != nil) == c.wantErr
		if !c.wantErr {
			ok = ok && o == c.o && help == c.help
		} else {
			ok = ok && o == (fixOpts{}) && !help
		}
		check(fmt.Sprintf("args: fixpaths %q", strings.Join(c.args, " ")), ok)
	}
	check("args: usage names the three options and the exit codes", strings.Contains(fixUsage, "--dry-run") && strings.Contains(fixUsage, "--yes") && strings.Contains(fixUsage, "--help") && strings.Contains(fixUsage, "2"))
}

// ---------------------------------------------------------------- request guard

func selftestGuard(tmp string, check func(string, bool)) {
	const addr = "127.0.0.1:50123"
	hdr := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i+1 < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	type gc struct {
		name string
		host string
		h    http.Header
		want bool
	}
	cases := []gc{
		{"plain GET from the page (no Origin)", addr, hdr(), true},
		{"POST from the page (our Origin)", addr, hdr("Origin", "http://"+addr), true},
		{"Sec-Fetch-Site same-origin", addr, hdr("Origin", "http://"+addr, "Sec-Fetch-Site", "same-origin"), true},
		{"Sec-Fetch-Site none (typed address)", addr, hdr("Sec-Fetch-Site", "none"), true},
		{"wrong Host (DNS rebinding)", "evil.example:50123", hdr(), false},
		{"localhost name instead of the listener address", "localhost:50123", hdr(), false},
		{"wrong port in Host", "127.0.0.1:1", hdr(), false},
		{"empty Host", "", hdr(), false},
		{"foreign Origin", addr, hdr("Origin", "http://evil.example"), false},
		{"Origin with another port", addr, hdr("Origin", "http://127.0.0.1:1"), false},
		{"Origin null (sandboxed page)", addr, hdr("Origin", "null"), false},
		{"https Origin", addr, hdr("Origin", "https://"+addr), false},
		{"empty Origin header is still an Origin", addr, http.Header{"Origin": {""}}, false},
		{"Sec-Fetch-Site cross-site", addr, hdr("Sec-Fetch-Site", "cross-site"), false},
		{"cross-site even with a matching Origin", addr, hdr("Origin", "http://"+addr, "Sec-Fetch-Site", "cross-site"), false},
	}
	for _, c := range cases {
		check("guard: "+c.name, apiRequestAllowed(addr, c.host, c.h) == c.want)
	}

	// the wrapper: /api/ is guarded (403), the page itself is not, the page's own calls pass
	hg, ag, rbg := mkLiveRB(filepath.Join(tmp, "guard"), "darwin", winSettings, winOptions)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") })
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("/api/fixpaths", fixpathsHandler("darwin", hg, ag))
	g := guardAPI(addr, mux)
	doH := func(hd http.Handler, method, path, host string, h http.Header, body string) (int, string) {
		rw := &fakeRW{}
		req, _ := http.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		req.Host = host
		for k, v := range h {
			req.Header[k] = v
		}
		hd.ServeHTTP(rw, req)
		if rw.code == 0 {
			rw.code = 200
		}
		return rw.code, rw.buf.String()
	}
	do := func(method, path, host string, h http.Header, body string) (int, string) {
		return doH(g, method, path, host, h, body)
	}
	code, body := do("GET", "/api/ping", addr, hdr(), "")
	check("guard: the page's own ping passes", code == 200 && body == "ok")
	code, _ = do("GET", "/api/ping", "evil.example:50123", hdr(), "")
	check("guard: ping with a wrong Host is 403", code == http.StatusForbidden)
	code, body = do("GET", "/", "evil.example:50123", hdr(), "")
	check("guard: the page itself is not guarded", code == 200 && body == "page")
	code, _ = do("POST", "/api/fixpaths", addr, hdr("Origin", "http://evil.example"), `{"confirm":true}`)
	check("guard: a cross-origin POST to /api/fixpaths is 403 and changes nothing",
		code == http.StatusForbidden && readStr(filepath.Join(rbg, "rekordbox3.settings")) == winSettings && countOrig(rbg) == 0)
	code, _ = do("POST", "/api/fixpaths", addr, hdr("Origin", "http://"+addr, "Sec-Fetch-Site", "cross-site"), `{"confirm":true}`)
	check("guard: a cross-site-marked POST is 403 and changes nothing", code == http.StatusForbidden && countOrig(rbg) == 0)
	code, body = do("POST", "/api/fixpaths", addr, hdr("Origin", "http://"+addr, "Sec-Fetch-Site", "same-origin"), `{"dryRun":true}`)
	check("guard: the page's own POST works", code == 200 && strings.Contains(body, "Would repair"))
	code, _ = do("GET", "/api/fixpaths", addr, hdr(), "")
	check("guard: GET /api/fixpaths from the page is 405", code == http.StatusMethodNotAllowed)

	// the real app (every route behind the guard), as runUI serves it
	app := appHandler("darwin", hg, ag, addr)
	code, body = doH(app, "GET", "/api/defaults", addr, hdr(), "")
	check("app: the page's own /api/defaults call works and reports 1.2.0", code == 200 && strings.Contains(body, `"version":"`+VERSION+`"`) && VERSION == "1.2.0")
	code, _ = doH(app, "GET", "/api/defaults", "evil.example:50123", hdr(), "")
	check("app: /api/defaults with a foreign Host is 403", code == http.StatusForbidden)
	code, _ = doH(app, "POST", "/api/fixpaths", addr, hdr("Origin", "http://evil.example"), `{"confirm":true}`)
	check("app: a cross-origin POST to /api/fixpaths is 403 and changes nothing", code == http.StatusForbidden && countOrig(rbg) == 0)
	code, _ = doH(app, "GET", "/api/fixpaths", addr, hdr(), "")
	check("app: GET /api/fixpaths is 405", code == http.StatusMethodNotAllowed)
	code, body = doH(app, "POST", "/api/fixpaths", addr, hdr("Origin", "http://"+addr), `{"dryRun":true}`)
	check("app: the page's own dry-run POST works", code == 200 && strings.Contains(body, "Would repair") && countOrig(rbg) == 0)
	code, body = doH(app, "GET", "/", addr, hdr(), "")
	check("app: the page asks the user to save first (rekordbox will be asked to quit)", code == 200 && strings.Contains(body, "ask rekordbox to quit") && strings.Contains(body, "Save your work"))
}
