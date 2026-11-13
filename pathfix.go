package main

// Cross-OS / cross-user path repair for rekordbox's own settings files.
//
// Why: rekordbox3.settings and rekordboxAgent/storage/options.json hold
// absolute folder paths. Restored verbatim from Windows onto a Mac, they keep
// values like pioneerDirectory = "C:/Users/<you>/AppData/Roaming/Pioneer/rekordbox",
// and rekordbox then fails with "Unable to use or edit track analysis data".
// (Observed on a real Windows -> Mac move, 2026-11-13.)
//
// The mapping below mirrors what rekordbox itself writes on a fresh install:
//   <src library dir>        -> <dst library dir>
//   <src rekordbox6 / Agent> -> <dst rekordbox6 / Agent>
//   <src home>/Videos/...    -> <dst home>/Movies/...   (and back)
//   <src home>/...           -> <dst home>/...
// A path from the other OS that can't be mapped (e.g. "D:/..." on a Mac) is
// removed from the file so rekordbox falls back to its default for that key —
// except the two library keys, which are pointed at the restored library.
// The original file is always kept next to the new one (*.before-pathfix-*).

import (
	"encoding/json"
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
}

// Library keys that must never be left empty or foreign: point them at the restored library.
var libKeys = map[string]bool{"pioneerDirectory": true, "masterDbDirectory": true}

// Home sub-folders whose names differ between Windows and macOS.
var homeRenames = map[string]map[string]string{
	"windows>darwin": {"videos": "Movies"},
	"darwin>windows": {"movies": "Videos"},
}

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

// isAbsFor reports whether p is an absolute path in osn's syntax.
func isAbsFor(p, osn string) bool {
	if osn == "windows" {
		return (len(p) >= 3 && p[1] == ':' && (p[2] == '/' || p[2] == '\\') &&
			((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z'))) ||
			strings.HasPrefix(p, `\\`)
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

// under returns the remainder of p below prefix (in srcOS terms), or ok=false.
func under(p, prefix, osn string) (rest string, ok bool) {
	np, nf := norm(p, osn), norm(prefix, osn)
	if nf == "" {
		return "", false
	}
	if np == nf {
		return "", true
	}
	if strings.HasPrefix(np, nf+"/") {
		raw := strings.ReplaceAll(p, `\`, "/")
		return strings.TrimLeft(raw[len(nf):], "/"), true
	}
	return "", false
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
		if rest != "" {
			parts := strings.SplitN(rest, "/", 2)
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

// rewriteSettingsXML repairs every path-valued <VALUE name=".." val=".."/> line.
func (m *pathMapper) rewriteSettingsXML(data []byte, file string) ([]byte, []pathChange) {
	var changes []pathChange
	out := settingsValueRE.ReplaceAllFunc(data, func(line []byte) []byte {
		sm := settingsValueRE.FindSubmatch(line)
		key, val := string(sm[1]), string(sm[2])
		nv, changed, drop := m.mapPath(val)
		if drop && libKeys[key] && m.dstLib != "" {
			nv, changed, drop = render(m.dstLib), true, false
		}
		if drop {
			changes = append(changes, pathChange{file, key, val, "", true})
			return nil
		}
		if !changed {
			return line
		}
		changes = append(changes, pathChange{file, key, val, nv, false})
		return []byte(strings.Replace(string(line), `val="`+val+`"`, `val="`+nv+`"`, 1))
	})
	return out, changes
}

// rewriteAgentOptions repairs path values in rekordboxAgent/storage/options.json,
// keeping every other field and the pair order.
func (m *pathMapper) rewriteAgentOptions(data []byte, file string) ([]byte, []pathChange, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return data, nil, err
	}
	var pairs [][]interface{}
	if raw, ok := doc["options"]; !ok || json.Unmarshal(raw, &pairs) != nil {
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
	var kept [][]interface{}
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
		if s, ok := special[k]; ok && isAbsFor(v, m.srcOS) && (drop || changed) {
			nv, changed, drop = s, s != v, false
		}
		if drop {
			changes = append(changes, pathChange{file, k, v, "", true})
			continue
		}
		if changed {
			changes = append(changes, pathChange{file, k, v, nv, false})
			pr = append([]interface{}{k, nv}, pr[2:]...)
		}
		kept = append(kept, pr)
	}
	if len(changes) == 0 {
		return data, nil, nil
	}
	nb, _ := json.Marshal(kept)
	doc["options"] = nb
	out, err := json.Marshal(doc)
	return out, changes, err
}

// settingsFiles lists the rekordbox settings files inside a rekordbox6 dir
// (current + rekordbox's own rolling backups), never our .before-pathfix copies.
func settingsFiles(rb6 string) []string {
	matches, _ := filepath.Glob(filepath.Join(rb6, "rekordbox3*.settings*"))
	var out []string
	for _, p := range matches {
		if !strings.Contains(filepath.Base(p), ".before-pathfix-") && isFile(p) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// applyPathFix rewrites the settings files under rb6Dir and agentDir.
// dryRun computes the changes without writing. Originals are kept as
// <file>.before-pathfix-<stamp>.
func (m *pathMapper) applyPathFix(rb6Dir, agentDir string, dryRun bool) ([]pathChange, []string) {
	var all []pathChange
	var errs []string
	stamp := nowStamp()
	write := func(p string, orig, nb []byte) {
		if dryRun {
			return
		}
		if err := os.WriteFile(p+".before-pathfix-"+stamp, orig, 0644); err != nil {
			errs = append(errs, "could not keep original "+p+": "+err.Error())
			return
		}
		if err := os.WriteFile(p, nb, 0644); err != nil {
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

// liveMapper infers, from foreign paths found in this machine's settings,
// how to repair them in place (used by scan warnings and `fixpaths`).
func liveMapper(osn, home, appdata string) (*pathMapper, []string) {
	pioneer := filepath.Join(appdata, "Pioneer")
	rb6 := filepath.Join(pioneer, "rekordbox6")
	agent := filepath.Join(pioneer, "rekordboxAgent")
	other := "windows"
	if osn == "windows" {
		other = "darwin"
	}
	// Find the old home folder from the first foreign path in the settings.
	srcHome := ""
	var foreign []string
	for _, p := range settingsFiles(rb6) {
		data, _ := os.ReadFile(p)
		for _, sm := range settingsValueRE.FindAllSubmatch(data, -1) {
			v := string(sm[2])
			if !isAbsFor(v, other) {
				continue
			}
			if filepath.Base(p) == "rekordbox3.settings" {
				foreign = append(foreign, string(sm[1])+" = "+v)
			}
			if srcHome == "" {
				if other == "windows" {
					if mm := winUserRE.FindStringSubmatch(v); mm != nil {
						srcHome = mm[1] + `:\Users\` + mm[2]
					}
				} else if mm := macUserRE.FindStringSubmatch(v); mm != nil {
					srcHome = "/Users/" + mm[1]
				}
			}
		}
	}
	opts := parseAgentOptions(agent)
	for _, k := range []string{"db-path", "analysis-data-root-path", "settings-root-path"} {
		if v := opts[k]; isAbsFor(v, other) {
			foreign = append(foreign, "options.json "+k+" = "+v)
		}
	}
	m := newPathMapper(other, osn, srcHome, home)
	m.dstLib = defaultLibDir(osn, home, appdata)
	if dp := opts["db-path"]; dp != "" && isAbsFor(dp, osn) && isFile(filepath.FromSlash(dp)) {
		m.dstLib = filepath.Dir(filepath.FromSlash(dp))
	}
	m.dstRb6, m.dstAgent = rb6, agent
	if srcHome != "" {
		m.addPair(defaultLibDirFor(other, srcHome), m.dstLib)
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
	w := []string{"rekordbox settings still point to " + osWord + " folders (" + itoa(len(foreign)) +
		" setting(s), e.g. " + foreign[0] + "). This is what causes \"Unable to use or edit track analysis data\". " +
		"Close rekordbox and use \"Repair rekordbox settings\" (or run: RekordboxMigrator fixpaths)."}
	return w
}

// fixLivePaths repairs this machine's settings in place (rekordbox must be closed).
func fixLivePaths(osn, home, appdata string, dryRun bool, cb func(string)) int {
	m, foreign := liveMapper(osn, home, appdata)
	if len(foreign) == 0 {
		logln(cb, "rekordbox settings look healthy — no folders from another computer found.")
		return 0
	}
	if !dryRun && rbRunning() {
		logln(cb, "ERROR: rekordbox is RUNNING. Close it completely, then repair again.")
		return 1
	}
	if m.srcHome == "" {
		logln(cb, "NOTE: could not tell the old home folder; paths that can't be mapped will be removed so rekordbox uses its defaults.")
	}
	changes, errs := m.applyPathFix(m.dstRb6, m.dstAgent, dryRun)
	verb := "Repaired"
	if dryRun {
		verb = "Would repair"
	}
	logln(cb, "%s %d setting(s):", verb, len(changes))
	for _, c := range changes {
		logln(cb, "  %s", describeChange(c))
	}
	for _, e := range errs {
		logln(cb, "  WARNING: %s", e)
	}
	if !dryRun && len(errs) == 0 {
		logln(cb, "Originals kept next to each file as *.before-pathfix-*. Open rekordbox now.")
	}
	if len(errs) > 0 {
		return 1
	}
	return 0
}
