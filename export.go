package main

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const COREZIP = "01_Rekordbox_Core.zip"

const MUSICDIR = "02_Music"

type manifestRoot struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	SourcePath string `json:"source_path"`
	Files      int    `json:"files"`
	Bytes      int64  `json:"bytes"`
}

type manifestMusic struct {
	Src    string `json:"src"`
	Mirror string `json:"mirror"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
	Loose  bool   `json:"loose"`
}

type Manifest struct {
	Tool       string          `json:"tool"`
	Version    string          `json:"version"`
	Schema     int             `json:"schema"`
	CreatedUTC string          `json:"created_utc"`
	SourceOS   string          `json:"source_os"`
	SourceHost string          `json:"source_hostname"`
	SourceHome string          `json:"source_home"`
	AppVer     string          `json:"app_ver"`
	Roots      []manifestRoot  `json:"roots"`
	Music      []manifestMusic `json:"music"`
}

// mirrorKeyFor maps a source folder to its portable location under 02_Music/.
// Home-relative paths travel as Home/<rel> so they restore under the NEW
// machine's home even cross-OS; volumes/drives keep their identity.
func mirrorKeyFor(src, home, osn string) string {
	if pathContains(home, src) {
		rel, _ := filepath.Rel(home, src)
		if rel == "." {
			return "Home"
		}
		return "Home/" + filepath.ToSlash(rel)
	}
	if osn != "windows" {
		if strings.HasPrefix(src, "/Volumes/") {
			return "Volumes/" + filepath.ToSlash(strings.TrimPrefix(src, "/Volumes/"))
		}
	} else if len(src) >= 2 && src[1] == ':' {
		rel := strings.TrimLeft(src[2:], "\\/")
		if rel == "" {
			return strings.ToUpper(src[:1])
		}
		return strings.ToUpper(src[:1]) + "/" + strings.ReplaceAll(rel, "\\", "/")
	}
	return "Other/" + safeName(src)
}

// copyAudioTree mirrors audio files from src into dstBase. Loose folders copy
// only direct children (their subfolders are separate rows). skipPrefix guards
// against recursing into the backup destination itself.
func copyAudioTree(src string, loose bool, dstBase, skipPrefix string, cb func(string)) (int, int64, int) {
	files, skipped := 0, 0
	var total int64
	cp := func(p, rel string, size int64) {
		if err := copyFile(p, filepath.Join(dstBase, rel)); err != nil {
			skipped++
			logln(cb, "  WARNING (skipped, in use?): %s", p)
			return
		}
		files++
		total += size
		progAdd(size)
	}
	if loose {
		ents, _ := os.ReadDir(src)
		for _, e := range ents {
			if e.Type().IsRegular() && isAudio(e.Name()) {
				if fi, err := e.Info(); err == nil {
					cp(filepath.Join(src, e.Name()), e.Name(), fi.Size())
				}
			}
		}
		return files, total, skipped
	}
	filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != src && (skipMusicDir(d.Name()) || (skipPrefix != "" && pathContains(skipPrefix, p))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isAudio(d.Name()) {
			return nil
		}
		fi, e := d.Info()
		if e != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		cp(p, rel, fi.Size())
		return nil
	})
	return files, total, skipped
}

// exportRB writes the hybrid backup: core zip + mirrored music tree + manifest
// + restore README, inside one dated folder at outDir. Read-only everywhere
// except the backup folder itself.
func exportRB(roots []RBRoot, music []MusicFolder, outDir, osn, home, appVer string, cb func(string)) string {
	bkDir := filepath.Join(outDir, backupName())
	if err := os.MkdirAll(bkDir, 0755); err != nil {
		logln(cb, "ERROR: cannot create %s: %v", bkDir, err)
		return ""
	}
	logln(cb, "Backup folder: %s", bkDir)
	if rbRunning() {
		logln(cb, "  WARNING: rekordbox looks like it is RUNNING. Close it for a fully consistent backup.")
	}

	var tot int64
	for _, r := range roots {
		if r.Exists {
			tot += r.Bytes
		}
	}
	for _, m := range music {
		tot += m.Bytes
	}
	progReset(tot, cb)

	host, _ := os.Hostname()
	man := Manifest{Tool: TOOL, Version: VERSION, Schema: 1,
		CreatedUTC: time.Now().UTC().Format(time.RFC3339), SourceOS: osn,
		SourceHost: host, SourceHome: home, AppVer: appVer}

	cb("@@S@@Packing rekordbox core…")
	zipPath := filepath.Join(bkDir, COREZIP)
	zf, err := os.Create(zipPath)
	if err != nil {
		logln(cb, "ERROR: cannot create %s: %v", zipPath, err)
		return ""
	}
	zw := zip.NewWriter(zf)
	totalSkipped := 0
	for _, r := range roots {
		if !r.Exists {
			logln(cb, "  skipping (not found): %s", r.Path)
			continue
		}
		logln(cb, "  packing %s: %s", r.Label, r.Path)
		n, b, sk := zipAddTreeB(zw, r.Path, "core/"+r.Key, coreExcludeGlobs, cb)
		totalSkipped += sk
		man.Roots = append(man.Roots, manifestRoot{Key: r.Key, Label: r.Label, SourcePath: r.Path, Files: n, Bytes: b})
		logln(cb, "    %d file(s), %s", n, mb(b))
	}
	manData, _ := json.MarshalIndent(man, "", "  ")
	zipAddFileBytes(zw, "manifest.json", manData)
	if err := zw.Close(); err != nil {
		logln(cb, "ERROR: writing zip: %v", err)
		zf.Close()
		return ""
	}
	if err := zf.Close(); err != nil {
		logln(cb, "ERROR: closing zip: %v", err)
		return ""
	}

	cb("@@S@@Verifying archive…")
	cb("@@P@@96")
	wantFiles := 1 // manifest.json
	for _, r := range man.Roots {
		wantFiles += r.Files
	}
	if zr, err := zip.OpenReader(zipPath); err == nil {
		got := 0
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() {
				got++
			}
		}
		zr.Close()
		if got != wantFiles {
			logln(cb, "ERROR: archive verification failed (%d of %d entries) — do not trust this backup.", got, wantFiles)
			return ""
		}
		logln(cb, "  archive verified: %d entries OK", got)
	} else {
		logln(cb, "ERROR: cannot re-open archive to verify: %v", err)
		return ""
	}

	if len(music) > 0 {
		cb("@@S@@Copying music files…")
		for _, m := range music {
			key := mirrorKeyFor(m.Path, home, osn)
			dst := filepath.Join(bkDir, MUSICDIR, filepath.FromSlash(key))
			logln(cb, "  music: %s (%s)", m.Path, mb(m.Bytes))
			n, b, sk := copyAudioTree(m.Path, m.Loose, dst, bkDir, cb)
			totalSkipped += sk
			man.Music = append(man.Music, manifestMusic{Src: m.Path, Mirror: key, Files: n, Bytes: b, Loose: m.Loose})
		}
	}

	writeJSON(filepath.Join(bkDir, "manifest.json"), man)
	os.WriteFile(filepath.Join(bkDir, "README_RESTORE.txt"), []byte(restoreReadme()), 0644)

	cb("@@P@@100")
	if totalSkipped > 0 {
		logln(cb, "  NOTE: %d file(s) were skipped (locked or unreadable) — see warnings above.", totalSkipped)
	}
	logln(cb, "")
	logln(cb, "DONE. Your backup is ready:")
	logln(cb, "  %s", bkDir)
	logln(cb, "Carry the WHOLE folder (core zip + 02_Music) to the other computer.")
	return bkDir
}

func restoreReadme() string {
	return `HOW TO RESTORE THIS REKORDBOX BACKUP
====================================

1. Install rekordbox on the new computer (same major version or newer) and
   close it completely.
2. Run the Finessed Rekordbox Migrator on the new computer.
3. Open the "Import - new computer" tab, pick THIS folder, and click
   "Preview (dry run)" to see exactly what will happen.
4. Click "Restore backup".

WARNING: restoring OVERWRITES existing rekordbox files on the target computer
and it can't be undone. Music merges into pre-existing folders of the same
name; nothing already there disappears unless a file with the same name is
replaced by the backup's copy.

Before overwriting, the Migrator copies your current rekordbox database and
settings to RekordboxPreRestore_<date> in your home folder.

Moving between Mac and Windows (or to a new username)? The Migrator repairs
rekordbox's own settings so they point at this computer's folders - without
that, rekordbox shows "Unable to use or edit track analysis data". Streaming
tracks (Beatport, TIDAL...) need nothing. LOCAL music files may be listed as
missing: use rekordbox's own "Relocate" / missing-file feature to relink them,
and check Preferences -> Advanced -> Database if the database folder moved.

Made with Finessed Rekordbox Migrator - unicornus.ai / finessedhub.com
`
}
