package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

var audioExts = map[string]bool{
	".mp3": true, ".wav": true, ".aif": true, ".aiff": true, ".flac": true,
	".m4a": true, ".ogg": true, ".wma": true, ".aac": true,
}

func isAudio(name string) bool {
	return audioExts[strings.ToLower(filepath.Ext(name))]
}

var musicSkipDirs = map[string]bool{
	"node_modules": true, "Library": true, "AppData": true, "Applications": true,
	"Windows": true, "Program Files": true, "Program Files (x86)": true, "ProgramData": true,
	"$RECYCLE.BIN": true, "System Volume Information": true, "Trash": true,
}

const musicDepthCap = 8

type MusicFolder struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"` // audio bytes in subtree (or directly inside, when Loose)
	Files int    `json:"files"`
	Loose bool   `json:"loose"` // audio sitting directly in a scan root; copied non-recursively
}

type musicScanState struct {
	State       string        `json:"state"` // idle | running | done | error
	ScannedDirs int           `json:"scannedDirs"`
	FoundFiles  int           `json:"foundFiles"`
	FoundBytes  int64         `json:"foundBytes"`
	Current     string        `json:"current"`
	Folders     []MusicFolder `json:"folders,omitempty"`
}

var msMu sync.Mutex

var msState = musicScanState{State: "idle"}

func musicScanSnapshot() musicScanState {
	msMu.Lock()
	defer msMu.Unlock()
	s := msState
	s.Folders = append([]MusicFolder{}, msState.Folders...)
	return s
}

func musicScanRoots(osn, home string) []string {
	roots := []string{}
	for _, d := range []string{"Music", "Desktop", "Documents", "Downloads"} {
		if p := filepath.Join(home, d); isDir(p) {
			roots = append(roots, p)
		}
	}
	if osn == "windows" {
		for c := 'D'; c <= 'Z'; c++ {
			d := string(c) + ":" + string(os.PathSeparator)
			if isDir(d) {
				roots = append(roots, d)
			}
		}
	} else if osn == "darwin" {
		if ents, err := os.ReadDir("/Volumes"); err == nil {
			for _, e := range ents {
				n := e.Name()
				if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "com.apple.TimeMachine") {
					continue
				}
				if e.Type()&fs.ModeSymlink != 0 { // boot volume is a symlink to /
					continue
				}
				p := filepath.Join("/Volumes", n)
				if _, err := os.ReadDir(p); err == nil {
					roots = append(roots, p)
				}
			}
		}
	}
	return roots
}

// bundleExts: app/media-library bundles look like folders but their audio is
// internal resources, not the user's music.
var bundleExts = []string{".app", ".bundle", ".framework", ".photoslibrary", ".imovielibrary", ".fcpbundle", ".tvlibrary", ".musiclibrary"}

func skipMusicDir(name string) bool {
	if strings.HasPrefix(name, ".") || musicSkipDirs[name] || strings.HasPrefix(name, "RekordboxBackup_") {
		return true
	}
	low := strings.ToLower(name)
	for _, e := range bundleExts {
		if strings.HasSuffix(low, e) {
			return true
		}
	}
	return false
}

// scanOneRoot walks root and attributes every audio file to a disjoint group:
// the root's immediate child subtree it lives in, or a "loose" group for audio
// directly in the root. excl are absolute paths (rekordbox roots, old backups)
// that must not be scanned.
func scanOneRoot(root string, excl []string, groups map[string]*MusicFolder) {
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			if skipMusicDir(d.Name()) || strings.Count(rel, string(os.PathSeparator)) >= musicDepthCap {
				return filepath.SkipDir
			}
			for _, ex := range excl {
				if pathContains(ex, p) {
					return filepath.SkipDir
				}
			}
			msMu.Lock()
			msState.ScannedDirs++
			if msState.ScannedDirs%200 == 0 {
				msState.Current = p
			}
			msMu.Unlock()
			return nil
		}
		if !d.Type().IsRegular() || !isAudio(d.Name()) {
			return nil
		}
		fi, e := d.Info()
		if e != nil {
			return nil
		}
		key, loose := "", false
		if !strings.Contains(rel, string(os.PathSeparator)) {
			key, loose = root, true
		} else {
			key = filepath.Join(root, strings.SplitN(rel, string(os.PathSeparator), 2)[0])
		}
		msMu.Lock()
		g := groups[key]
		if g == nil {
			g = &MusicFolder{Path: key, Loose: loose}
			groups[key] = g
		}
		g.Files++
		g.Bytes += fi.Size()
		msState.FoundFiles++
		msState.FoundBytes += fi.Size()
		msMu.Unlock()
		return nil
	})
}

// startMusicScan kicks off the background walk; returns false if one is running.
func startMusicScan(osn, home string, excl []string) bool {
	msMu.Lock()
	if msState.State == "running" {
		msMu.Unlock()
		return false
	}
	msState = musicScanState{State: "running"}
	msMu.Unlock()
	go func() {
		activeOps.Add(1)
		defer activeOps.Add(-1)
		groups := map[string]*MusicFolder{}
		for _, root := range musicScanRoots(osn, home) {
			scanOneRoot(root, excl, groups)
		}
		out := []MusicFolder{}
		for _, g := range groups {
			out = append(out, *g)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
		msMu.Lock()
		msState.State = "done"
		msState.Current = ""
		msState.Folders = out
		msMu.Unlock()
	}()
	return true
}

// audioStats computes recursive audio-only stats for a manually added folder.
func audioStats(dir string) (int, int64) {
	files := 0
	var bytes int64
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && skipMusicDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && isAudio(d.Name()) {
			if fi, e := d.Info(); e == nil {
				files++
				bytes += fi.Size()
			}
		}
		return nil
	})
	return files, bytes
}
