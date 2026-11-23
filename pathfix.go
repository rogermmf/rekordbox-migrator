package main

// Cross-OS / cross-user path repair for rekordbox's own settings files.
//
// Why: rekordbox3.settings and rekordboxAgent/storage/options.json hold
// absolute folder paths. Restored verbatim from Windows onto a Mac, they keep
// values like pioneerDirectory = "C:/Users/<you>/AppData/Roaming/Pioneer/rekordbox",
// and rekordbox then fails with "Unable to use or edit track analysis data".
// (Observed on a real Windows -> Mac move, 2026-11-13.) The reverse move
// (Mac -> Windows) breaks the same way with /Users/<you>/Library/... values.
//
// The mapping below mirrors what rekordbox itself writes on a fresh install:
//   <src library dir>        -> <dst library dir>
//   <src rekordbox6 / Agent> -> <dst rekordbox6 / Agent>
//   <src home>/Videos/...    -> <dst home>/Movies/...   (and back)
//   <src home>/...           -> <dst home>/...
// A path from the other OS that can't be mapped (e.g. "D:/..." on a Mac, or
// anything under the old home's Library / AppData) is removed from the file so
// rekordbox falls back to its default for that key — except the two library
// keys, which are pointed at the restored library.
// The original file is always kept next to the new one (*.before-pathfix-*).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type prefixPair struct{ from, to string }

type pathMapper struct {
	srcOS, dstOS string
	srcHome      string
	dstHome      string
	pairs        []prefixPair // explicit (library/settings) pairs, most specific first
	dstLib       string       // where master.db lives on this machine (native form)
	dstRb6       string
	dstAgent     string
	// Live repair only: the database is on another folder but the analysis data
	// (share/) is still in this machine's default library, so pioneerDirectory
	// pointing at the old default (analysisFrom) goes to analysisDir.
	analysisFrom string
	analysisDir  string
}

// Library keys that must never be left empty or foreign: point them at the restored library.
var libKeys = map[string]bool{"pioneerDirectory": true, "masterDbDirectory": true}

// Home sub-folders whose names differ between Windows and macOS.
var homeRenames = map[string]map[string]string{
	"windows>darwin": {"videos": "Movies"},
	"darwin>windows": {"movies": "Videos"},
}

// The per-user system folder of each OS. Cross-OS, a path under it has no
// equivalent on the other OS (rekordbox's own files live in explicit pairs).
var systemDirs = map[string]string{"darwin": "Library", "windows": "AppData"}

// A "/"-leading value only counts as a Mac path when it starts at one of the
// top-level folders macOS really has. Anything else ("/Reverb/Room") is not a path.
var macRoots = []string{"/Users/", "/Volumes/", "/Applications/", "/Library/", "/System/", "/private/", "/opt/", "/tmp/"}

func defaultLibDir(osn, home, appdata string) string {
	if osn == "windows" {
		return filepath.Join(appdata, "Pioneer", "rekordbox")
	}
	return filepath.Join(home, "Library", "Pioneer", "rekordbox")
}

// defaultLibDirFor guesses the default library dir of the SOURCE machine from
// its home folder (APPDATA is not recorded in v1.0 manifests).
func defaultLibDirFor(osn, home string) string {
	if osn == "windows" {
		return joinOS(osn, home, "AppData", "Roaming", "Pioneer", "rekordbox")
	}
	return joinOS(osn, home, "Library", "Pioneer", "rekordbox")
}

// joinOS joins with the separator of osn, regardless of the OS we run on.
func joinOS(osn string, base string, parts ...string) string {
	sep := "/"
	if osn == "windows" {
		sep = `\`
	}
	out := strings.TrimRight(base, `/\`)
	for _, p := range parts {
		out += sep + p
	}
	return out
}

// isAbsFor reports whether p is a path of the machine whose syntax is osn
// (used to recognise paths that came from the SOURCE machine).
func isAbsFor(p, osn string) bool {
	if osn == "windows" {
		return (len(p) >= 3 && p[1] == ':' && (p[2] == '/' || p[2] == '\\') &&
			((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z'))) ||
			strings.HasPrefix(p, `\\`)
	}
	for _, r := range macRoots {
		if strings.HasPrefix(p, r) || p == strings.TrimRight(r, "/") {
			return true
		}
	}
	return false
}

// isNativeAbs reports whether p is an absolute path on THIS kind of machine
// (any "/" path counts on a Mac; this is about reading, not about foreignness).
func isNativeAbs(p, osn string) bool {
	if osn == "windows" {
		return isAbsFor(p, "windows")
	}
	return strings.HasPrefix(p, "/")
}

// norm returns a comparison key: forward slashes, no trailing slash,
// case-folded for Windows paths.
func norm(p, osn string) string {
	s := strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	if osn == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

// render writes a native path in the form rekordbox uses on dstOS
// (forward slashes on both — rekordbox's own convention in its settings).
func render(p string) string { return strings.ReplaceAll(p, `\`, "/") }

func pathSegs(p string) []string {
	s := strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/")
	if s == "" {
		return nil
	}
	return strings.Split(s, "/")
}

func segEqual(a, b, osn string) bool {
	if osn == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// under returns the remainder of p below prefix (in srcOS terms), or ok=false.
// It walks path segments: lower-casing a whole string can change its byte
// length (e.g. "İ"), so offsets taken from a folded copy are never trusted.
func under(p, prefix, osn string) (rest string, ok bool) {
	ps, fs := pathSegs(p), pathSegs(prefix)
	if len(fs) == 0 || len(ps) < len(fs) {
		return "", false
	}
	for i := range fs {
		if !segEqual(ps[i], fs[i], osn) {
			return "", false
		}
	}
	return strings.TrimLeft(strings.Join(ps[len(fs):], "/"), "/"), true
}

func newPathMapper(srcOS, dstOS, srcHome, dstHome string) *pathMapper {
	return &pathMapper{srcOS: srcOS, dstOS: dstOS, srcHome: srcHome, dstHome: dstHome}
}

func (m *pathMapper) addPair(from, to string) {
	if from == "" || to == "" {
		return
	}
	m.pairs = append(m.pairs, prefixPair{from, to})
	sort.SliceStable(m.pairs, func(i, j int) bool { return len(m.pairs[i].from) > len(m.pairs[j].from) })
}

// needed reports whether a restore needs path repair at all.
func (m *pathMapper) needed() bool {
	return m.srcOS != m.dstOS || norm(m.srcHome, m.srcOS) != norm(m.dstHome, m.dstOS)
}

// mapPath returns (newValue, changed, drop). drop=true means the value is a
// path from the source machine that has no equivalent here.
func (m *pathMapper) mapPath(v string) (string, bool, bool) {
	if !isAbsFor(v, m.srcOS) {
		return v, false, false // not a source-machine path (or already native)
	}
	for _, p := range m.pairs {
		if rest, ok := under(v, p.from, m.srcOS); ok {
			out := render(p.to)
			if rest != "" {
				out += "/" + rest
			}
			return out, out != v, false
		}
	}
	if rest, ok := under(v, m.srcHome, m.srcOS); ok && m.srcHome != "" {
		parts := strings.SplitN(rest, "/", 2)
		if m.srcOS != m.dstOS && rest != "" && strings.EqualFold(parts[0], systemDirs[m.srcOS]) {
			return v, false, true // <old home>/Library or /AppData: no equivalent on the other OS
		}
		if rest != "" {
			if rn, ok := homeRenames[m.srcOS+">"+m.dstOS][strings.ToLower(parts[0])]; ok {
				parts[0] = rn
			}
			rest = strings.Join(parts, "/")
		}
		out := render(m.dstHome)
		if rest != "" {
			out += "/" + rest
		}
		return out, out != v, false
	}
	if m.srcOS != m.dstOS {
		return v, false, true // e.g. "D:/Music" on a Mac — no equivalent
	}
	return v, false, false // same OS, outside home (/Volumes/..., D:\...) — leave it
}

type pathChange struct {
	File, Key, From, To string
	Dropped             bool
}

var settingsValueRE = regexp.MustCompile(`(?m)^[ \t]*<VALUE\s+name="([^"]+)"\s+val="([^"]*)"\s*/>[ \t]*\r?\n?`)

// xmlUnescape decodes a val="..." attribute (&amp; &lt; &gt; &quot; &apos; and numeric references).
func xmlUnescape(s string) string { return html.UnescapeString(s) }

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// hasPair reports whether v sits under a folder with an explicit mapping.
func (m *pathMapper) hasPair(v string) bool {
	for _, p := range m.pairs {
		if _, ok := under(v, p.from, m.srcOS); ok {
			return true
		}
	}
	return false
}

// rewriteSettingsXML repairs every path-valued <VALUE name=".." val=".."/> line.
// Values are XML-unescaped before mapping and re-escaped when changed; lines
// that need no change come back byte-identical.
func (m *pathMapper) rewriteSettingsXML(data []byte, file string) ([]byte, []pathChange) {
	var changes []pathChange
	out := settingsValueRE.ReplaceAllFunc(data, func(line []byte) []byte {
		sm := settingsValueRE.FindSubmatch(line)
		key, raw := string(sm[1]), string(sm[2])
		val := xmlUnescape(raw)
		nv, changed, drop := m.mapPath(val)
		// A library key must end on a real library folder. The two keys can
		// legitimately differ (database on one drive, analysis on another), so a
		// folder the backup restored (an explicit pair) keeps its own mapping, and
		// so does a re-rooted folder that exists here. Anything else goes to dstLib.
		if libKeys[key] && m.dstLib != "" &&
			(drop || (changed && !m.hasPair(val) && !isDir(filepath.FromSlash(nv)))) {
			nv, drop = render(m.dstLib), false
			changed = nv != val
		}
		if key == "pioneerDirectory" && m.analysisDir != "" && norm(val, m.srcOS) == norm(m.analysisFrom, m.srcOS) {
			nv, drop = render(m.analysisDir), false
			changed = nv != val
		}
		if drop {
			changes = append(changes, pathChange{file, key, val, "", true})
			return nil
		}
		if !changed {
			return line
		}
		changes = append(changes, pathChange{file, key, val, nv, false})
		return []byte(strings.Replace(string(line), `val="`+raw+`"`, `val="`+xmlEscaper.Replace(nv)+`"`, 1))
	})
	return out, changes
}

// locateOptions finds the byte range of the top-level "options" value, so the
// rest of options.json (other keys, their order, spacing) is never re-encoded.
func locateOptions(data []byte) (start, end int, found bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	t, err := dec.Token()
	if err != nil {
		return 0, 0, false, err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return 0, 0, false, fmt.Errorf("not a JSON object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return 0, 0, false, err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return 0, 0, false, err
		}
		if k, _ := kt.(string); k == "options" && !found {
			end = int(dec.InputOffset())
			start = end - len(raw)
			if start < 0 || !bytes.Equal(data[start:end], raw) {
				return 0, 0, false, fmt.Errorf("cannot locate options")
			}
			found = true
		}
	}
	return start, end, found, nil
}

// optionPairs decodes the [[key, value], ...] array keeping numbers exactly as written.
func optionPairs(raw []byte) ([][]interface{}, bool) {
	var pairs [][]interface{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&pairs) != nil {
		return nil, false
	}
	return pairs, true
}

// rewriteAgentOptions repairs path values in rekordboxAgent/storage/options.json,
// keeping every other field and the pair order.
func (m *pathMapper) rewriteAgentOptions(data []byte, file string) ([]byte, []pathChange, error) {
	start, end, found, err := locateOptions(data)
	if err != nil {
		return data, nil, err
	}
	if !found {
		return data, nil, nil
	}
	pairs, ok := optionPairs(data[start:end])
	if !ok {
		return data, nil, nil
	}
	special := map[string]string{}
	if m.dstLib != "" {
		special["db-path"] = render(m.dstLib) + "/master.db"
		special["analysis-data-root-path"] = render(m.dstLib) + "/share"
	}
	if m.dstRb6 != "" {
		special["settings-root-path"] = render(m.dstRb6)
	}
	var changes []pathChange
	kept := make([][]interface{}, 0, len(pairs))
	for _, pr := range pairs {
		if len(pr) < 2 {
			kept = append(kept, pr)
			continue
		}
		k, _ := pr[0].(string)
		v, isStr := pr[1].(string)
		if !isStr {
			kept = append(kept, pr)
			continue
		}
		nv, changed, drop := m.mapPath(v)
		s, ok := special[k]
		if k == "analysis-data-root-path" && !drop && m.hasPair(v) {
			ok = false // analysis in a restored folder keeps that folder, even if the database is elsewhere
		}
		if ok && isAbsFor(v, m.srcOS) && (drop || changed) {
			nv, changed, drop = s, s != v, false
		}
		if k == "analysis-data-root-path" && m.analysisDir != "" {
			if rest, in := under(v, m.analysisFrom, m.srcOS); in {
				nv = render(m.analysisDir)
				if rest != "" {
					nv += "/" + rest
				}
				changed, drop = nv != v, false
			}
		}
		if drop {
			changes = append(changes, pathChange{file, k, v, "", true})
			continue
		}
		if changed {
			if k == "db-path" && m.dstOS == "windows" {
				nv = strings.ReplaceAll(nv, "/", `\`) // rekordbox's own form for this one key on Windows
			}
			changes = append(changes, pathChange{file, k, v, nv, false})
			pr = append([]interface{}{k, nv}, pr[2:]...)
		}
		kept = append(kept, pr)
	}
	if len(changes) == 0 {
		return data, nil, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep & < > as written
	if err := enc.Encode(kept); err != nil {
		return data, nil, err
	}
	nb := bytes.TrimRight(buf.Bytes(), "\n")
	out := make([]byte, 0, len(data)+len(nb))
	out = append(out, data[:start]...)
	out = append(out, nb...)
	out = append(out, data[end:]...)
	return out, changes, nil
}

// settingsFiles lists the rekordbox settings files inside a rekordbox6 dir
// (current + rekordbox's own rolling backups), never our .before-pathfix copies.
// It lists the directory and matches names, so a home folder containing
// "[" or "*" can't break the lookup.
func settingsFiles(rb6 string) []string {
	ents, err := os.ReadDir(rb6)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if ok, _ := filepath.Match("rekordbox3*.settings*", name); !ok || strings.Contains(name, ".before-pathfix-") {
			continue
		}
		if p := filepath.Join(rb6, name); isFile(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Temp files made while writing; the name must never match the settings pattern.
const atomicTmpPattern = ".rbm-pathfix-*.tmp"

// pathfixStamp names the safety copies; a var so tests can pin it.
var pathfixStamp = nowStamp

// atomicWrite replaces p with data: temp file in the same folder, then rename.
// The file mode is kept. A failed write leaves the original untouched.
func atomicWrite(p string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(p), atomicTmpPattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(e error) error { f.Close(); os.Remove(tmp); return e }
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// keepOriginal saves data next to p as <p>.before-pathfix-<stamp>. It never
// overwrites an existing copy: a taken name gets -2, -3, ... appended.
func keepOriginal(p string, data []byte, mode os.FileMode, stamp string) error {
	base := p + ".before-pathfix-" + stamp
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(name)
			return werr
		}
		os.Chmod(name, mode)
		return nil
	}
	return fmt.Errorf("too many saved copies of %s", filepath.Base(p))
}

// applyPathFix rewrites the settings files under rb6Dir and agentDir.
// dryRun computes the changes without writing. Originals are kept as
// <file>.before-pathfix-<stamp>.
func (m *pathMapper) applyPathFix(rb6Dir, agentDir string, dryRun bool) ([]pathChange, []string) {
	var all []pathChange
	var errs []string
	stamp := pathfixStamp()
	write := func(p string, orig, nb []byte) {
		if dryRun {
			return
		}
		mode := os.FileMode(0644)
		if fi, err := os.Stat(p); err == nil {
			mode = fi.Mode().Perm()
		}
		if err := keepOriginal(p, orig, mode, stamp); err != nil {
			errs = append(errs, "could not keep original "+p+": "+err.Error())
			return
		}
		if err := atomicWrite(p, nb, mode); err != nil {
			errs = append(errs, "could not write "+p+": "+err.Error())
		}
	}
	for _, p := range settingsFiles(rb6Dir) {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		nb, ch := m.rewriteSettingsXML(data, filepath.Base(p))
		if len(ch) > 0 {
			all = append(all, ch...)
			write(p, data, nb)
		}
	}
	op := filepath.Join(agentDir, "storage", "options.json")
	if data, err := os.ReadFile(op); err == nil {
		nb, ch, err := m.rewriteAgentOptions(data, "options.json")
		if err != nil {
			errs = append(errs, "options.json unreadable: "+err.Error())
		} else if len(ch) > 0 {
			all = append(all, ch...)
			write(op, data, nb)
		}
	}
	return all, errs
}

func describeChange(c pathChange) string {
	if c.Dropped {
		return c.File + ": " + c.Key + " = " + c.From + "  ->  removed (no equivalent here; rekordbox uses its default)"
	}
	return c.File + ": " + c.Key + " = " + c.From + "  ->  " + c.To
}

// ---------- health check of the LIVE settings on this machine ----------

var winUserRE = regexp.MustCompile(`(?i)^([a-z]):[/\\]users[/\\]([^/\\]+)`)
var macUserRE = regexp.MustCompile(`^/Users/([^/]+)`)

// foreignItem is one setting that still points at the other kind of computer.
type foreignItem struct{ File, Key, Val string }

func (f foreignItem) String() string { return f.File + ": " + f.Key + " = " + f.Val }

// homeOf extracts the user's home folder from a path of the OS `other`.
// Shared/system accounts are not a person's home and are skipped.
func homeOf(v, other string) (key, display string) {
	if other == "windows" {
		mm := winUserRE.FindStringSubmatch(v)
		if mm == nil {
			return "", ""
		}
		switch strings.ToLower(mm[2]) {
		case "public", "default", "all users":
			return "", ""
		}
		display = mm[1] + `:\Users\` + mm[2]
		return strings.ToLower(display), display
	}
	mm := macUserRE.FindStringSubmatch(v)
	if mm == nil || strings.EqualFold(mm[1], "Shared") || strings.EqualFold(mm[1], "Guest") {
		return "", ""
	}
	display = "/Users/" + mm[1]
	return display, display
}

// bestHome picks the old home folder: the one most values live under, ties to
// the one seen first. Empty when no value names a person's home.
func bestHome(values []string, other string) string {
	type tally struct {
		display string
		n       int
	}
	counts := map[string]*tally{}
	var order []string
	for _, v := range values {
		k, d := homeOf(v, other)
		if k == "" {
			continue
		}
		if counts[k] == nil {
			counts[k] = &tally{display: d}
			order = append(order, k)
		}
		counts[k].n++
	}
	best := ""
	for _, k := range order {
		if best == "" || counts[k].n > counts[best].n {
			best = k
		}
	}
	if best == "" {
		return ""
	}
	return counts[best].display
}

// liveMapper infers, from foreign paths found in this machine's settings,
// how to repair them in place (used by scan warnings and `fixpaths`).
// Every settings file (rekordbox's own backups included) and every string
// value in options.json is read, so the check and the repair always agree.
func liveMapper(osn, home, appdata string) (*pathMapper, []foreignItem) {
	pioneer := filepath.Join(appdata, "Pioneer")
	rb6 := filepath.Join(pioneer, "rekordbox6")
	agent := filepath.Join(pioneer, "rekordboxAgent")
	other := "windows"
	if osn == "windows" {
		other = "darwin"
	}
	var foreign []foreignItem
	var foreignVals []string
	note := func(file, key, v string) {
		if isAbsFor(v, other) {
			foreign = append(foreign, foreignItem{file, key, v})
			foreignVals = append(foreignVals, v)
		}
	}
	for _, p := range settingsFiles(rb6) {
		data, _ := os.ReadFile(p)
		for _, sm := range settingsValueRE.FindAllSubmatch(data, -1) {
			note(filepath.Base(p), string(sm[1]), xmlUnescape(string(sm[2])))
		}
	}
	if data, err := os.ReadFile(filepath.Join(agent, "storage", "options.json")); err == nil {
		if s, e, found, err := locateOptions(data); err == nil && found {
			if pairs, ok := optionPairs(data[s:e]); ok {
				for _, pr := range pairs {
					if len(pr) >= 2 {
						k, _ := pr[0].(string)
						if v, isStr := pr[1].(string); isStr {
							note("options.json", k, v)
						}
					}
				}
			}
		}
	}
	srcHome := bestHome(foreignVals, other)
	opts := parseAgentOptions(agent)
	m := newPathMapper(other, osn, srcHome, home)
	m.dstLib = defaultLibDir(osn, home, appdata)
	if dp := opts["db-path"]; dp != "" && isNativeAbs(dp, osn) && isFile(filepath.FromSlash(render(dp))) {
		m.dstLib = filepath.Dir(filepath.FromSlash(render(dp)))
	}
	m.dstRb6, m.dstAgent = rb6, agent
	if srcHome != "" {
		m.addPair(defaultLibDirFor(other, srcHome), m.dstLib)
		if def := defaultLibDir(osn, home, appdata); !isDir(filepath.Join(m.dstLib, "share")) && isDir(filepath.Join(def, "share")) {
			m.analysisFrom, m.analysisDir = defaultLibDirFor(other, srcHome), def
		}
		if other == "windows" {
			m.addPair(joinOS(other, srcHome, "AppData", "Roaming", "Pioneer", "rekordbox6"), rb6)
			m.addPair(joinOS(other, srcHome, "AppData", "Roaming", "Pioneer", "rekordboxAgent"), agent)
		} else {
			m.addPair(joinOS(other, srcHome, "Library", "Application Support", "Pioneer", "rekordbox6"), rb6)
			m.addPair(joinOS(other, srcHome, "Library", "Application Support", "Pioneer", "rekordboxAgent"), agent)
		}
	}
	return m, foreign
}

// settingsHealthWarnings explains foreign paths in the live settings.
func settingsHealthWarnings(osn, home, appdata string) []string {
	_, foreign := liveMapper(osn, home, appdata)
	if len(foreign) == 0 {
		return nil
	}
	osWord := map[string]string{"darwin": "Windows", "windows": "Mac"}[osn]
	return []string{"rekordbox settings still point to " + osWord + " folders (" + itoa(len(foreign)) +
		" setting(s), e.g. " + foreign[0].String() + "). This is what causes \"Unable to use or edit track analysis data\". " +
		"Use \"Repair rekordbox settings\" (or run: RekordboxMigrator fixpaths). The repair asks rekordbox to close first, so save your work."}
}
