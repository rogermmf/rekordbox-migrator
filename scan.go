package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type RBRoot struct {
	Key    string `json:"key"`   // settings_rb6 | settings_agent | pioneer_lib | master_ext | analysis_ext
	Label  string `json:"label"` // human-readable
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Bytes  int64  `json:"bytes"`
	Files  int    `json:"files"`
}

var coreExcludeGlobs = []string{".DS_Store", "Thumbs.db"}

func driveRoots() []string {
	if runtime.GOOS == "windows" {
		out := []string{}
		for c := 'A'; c <= 'Z'; c++ {
			d := string(c) + ":" + string(os.PathSeparator)
			if _, err := os.Stat(d); err == nil {
				out = append(out, d)
			}
		}
		if len(out) == 0 {
			out = append(out, "C:"+string(os.PathSeparator))
		}
		return out
	}
	out := []string{"/"}
	if h, err := os.UserHomeDir(); err == nil {
		out = append(out, h)
	}
	if ents, err := os.ReadDir("/Volumes"); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				out = append(out, filepath.Join("/Volumes", e.Name()))
			}
		}
	}
	return out
}

// appDataDir resolves the per-OS settings base: %APPDATA% on Windows,
// ~/Library/Application Support on macOS.
func appDataDir(osn, home string) string {
	if osn == "windows" {
		if ad := os.Getenv("APPDATA"); ad != "" {
			return ad
		}
		return filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(home, "Library", "Application Support")
}

// parseAgentOptions reads <agentDir>/storage/options.json — verified shape:
// {"options":[["db-path","..."],["analysis-data-root-path","..."],["app_ver","7.2.14"],...]}
func parseAgentOptions(agentDir string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(filepath.Join(agentDir, "storage", "options.json"))
	if err != nil {
		return out
	}
	var doc struct {
		Options [][]interface{} `json:"options"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return out
	}
	for _, pair := range doc.Options {
		if len(pair) >= 2 {
			k, ok1 := pair[0].(string)
			v, ok2 := pair[1].(string)
			if ok1 && ok2 {
				out[k] = v
			}
		}
	}
	return out
}

// parseSettingsMasterDir reads masterDbDirectory out of rekordbox3.settings (XML).
// Absent or empty value means the default location.
func parseSettingsMasterDir(rb6Dir string) string {
	data, err := os.ReadFile(filepath.Join(rb6Dir, "rekordbox3.settings"))
	if err != nil {
		return ""
	}
	m := regexp.MustCompile(`name="masterDbDirectory"\s+val="([^"]*)"`).FindSubmatch(data)
	if m == nil {
		return ""
	}
	return filepath.FromSlash(string(m[1]))
}

// rbRunning is a var so tests can inject it.
var rbRunning = func() bool {
	if osName() == "windows" {
		out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq rekordbox.exe", "/NH").Output()
		return err == nil && strings.Contains(strings.ToLower(string(out)), "rekordbox.exe")
	}
	return exec.Command("pgrep", "-x", "rekordbox").Run() == nil
}

// rekordboxRootsFrom detects every folder that makes up the rekordbox core
// library on this machine. Only the named folders are included — never their
// Pioneer parent (which can hold unrelated large files, e.g. a stray Master.7z).
func rekordboxRootsFrom(osn, home, appdata string) (roots []RBRoot, appVer string, warns []string) {
	pioneer := filepath.Join(appdata, "Pioneer")
	if osn == "windows" && !isDir(pioneer) {
		// Settings moved to another drive: probe D:..Z:\Users\<user>\AppData\Roaming\Pioneer
		u := filepath.Base(home)
		for c := 'D'; c <= 'Z'; c++ {
			cand := filepath.Join(string(c)+":"+string(os.PathSeparator), "Users", u, "AppData", "Roaming", "Pioneer")
			if isDir(cand) {
				pioneer = cand
				break
			}
		}
	}
	rb6 := filepath.Join(pioneer, "rekordbox6")
	agent := filepath.Join(pioneer, "rekordboxAgent")
	add := func(key, label, path string) {
		r := RBRoot{Key: key, Label: label, Path: path, Exists: isDir(path)}
		if r.Exists {
			r.Files, r.Bytes = countTree(path, coreExcludeGlobs)
		}
		roots = append(roots, r)
	}
	add("settings_rb6", "rekordbox settings + app data", rb6)
	add("settings_agent", "rekordbox agent (cloud/streaming state)", agent)
	if osn != "windows" {
		add("pioneer_lib", "rekordbox library (database + analysis)", filepath.Join(home, "Library", "Pioneer", "rekordbox"))
	}

	contained := func(p string) bool {
		for _, r := range roots {
			if r.Exists && pathContains(r.Path, p) {
				return true
			}
		}
		return false
	}

	opts := parseAgentOptions(agent)
	appVer = opts["app_ver"]
	dbPath := opts["db-path"]
	masterDir := ""
	if dbPath != "" {
		masterDir = filepath.Dir(filepath.FromSlash(dbPath))
	} else {
		if isDir(agent) {
			warns = append(warns, "could not read rekordboxAgent options.json — falling back to rekordbox settings")
		}
		masterDir = parseSettingsMasterDir(rb6)
	}
	if masterDir != "" && isDir(masterDir) && !contained(masterDir) {
		add("master_ext", "Library drive ("+masterDir+")", masterDir)
	}
	if ap := opts["analysis-data-root-path"]; ap != "" {
		ap = filepath.FromSlash(ap)
		inMaster := masterDir != "" && pathContains(masterDir, ap)
		if isDir(ap) && !inMaster && !contained(ap) {
			add("analysis_ext", "Analysis files ("+ap+")", ap)
		}
	}

	found := false
	for _, r := range roots {
		if r.Exists {
			found = true
		} else {
			warns = append(warns, "not found: "+r.Path)
		}
	}
	if !found {
		warns = append(warns, "no rekordbox installation detected on this computer")
	}
	warns = append(warns, settingsHealthWarnings(osn, home, appdata)...)
	return roots, appVer, warns
}
