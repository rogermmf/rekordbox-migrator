package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func readManifest(pkgDir string) (*Manifest, error) {
	if data, err := os.ReadFile(filepath.Join(pkgDir, "manifest.json")); err == nil {
		var m Manifest
		if json.Unmarshal(data, &m) == nil && m.Schema >= 1 {
			return &m, nil
		}
	}
	zr, err := zip.OpenReader(filepath.Join(pkgDir, COREZIP))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			var m Manifest
			return &m, json.Unmarshal(data, &m)
		}
	}
	return nil, os.ErrNotExist
}

// redirectTo prefixes dest with a test-only restore root (drive colon stripped).
func redirectTo(restoreTo, dest string) string {
	if restoreTo == "" {
		return dest
	}
	s := dest
	if len(s) >= 2 && s[1] == ':' {
		s = s[:1] + s[2:]
	}
	return filepath.Join(restoreTo, strings.TrimLeft(filepath.FromSlash(filepath.ToSlash(s)), "/\\"))
}

// volumeOK reports whether dest's drive/volume exists on THIS machine.
func volumeOK(p, osn string) bool {
	if osn == "windows" {
		vol := filepath.VolumeName(p)
		return vol != "" && isDir(vol+string(os.PathSeparator))
	}
	if strings.HasPrefix(p, "/Volumes/") {
		parts := strings.SplitN(strings.TrimPrefix(p, "/Volumes/"), "/", 2)
		return len(parts) > 0 && isDir(filepath.Join("/Volumes", parts[0]))
	}
	return true
}

// destForRoot maps a backed-up core root to where it belongs on THIS machine —
// always re-derived from the current home/APPDATA, never the old username.
func destForRoot(r manifestRoot, sourceOS, osn, home, appdata, masterExtDest string) (string, string) {
	pioneer := filepath.Join(appdata, "Pioneer")
	fallback := func() (string, string) {
		base := masterExtDest
		if base == "" {
			base = filepath.Join(home, "RekordboxMasterRestore")
		}
		return filepath.Join(base, r.Key), "restored to a safe location — point rekordbox at it via Preferences > Advanced > Database"
	}
	switch r.Key {
	case "settings_rb6":
		return filepath.Join(pioneer, "rekordbox6"), ""
	case "settings_agent":
		return filepath.Join(pioneer, "rekordboxAgent"), ""
	case "pioneer_lib":
		if osn != "windows" {
			return filepath.Join(home, "Library", "Pioneer", "rekordbox"), ""
		}
		return fallback()
	default: // master_ext, analysis_ext — original absolute path when possible
		if sourceOS == osn && volumeOK(r.SourcePath, osn) {
			return r.SourcePath, ""
		}
		return fallback()
	}
}

// destForMusic maps a 02_Music mirror key back to a destination folder.
func destForMusic(m manifestMusic, sourceOS, osn, home string) (string, string) {
	parts := strings.Split(m.Mirror, "/")
	moved := func() (string, string) {
		return filepath.Join(home, "RekordboxMusic", filepath.FromSlash(m.Mirror)),
			"original drive/volume not found — restored under your home folder"
	}
	switch {
	case parts[0] == "Home":
		return filepath.Join(home, filepath.FromSlash(strings.Join(parts[1:], "/"))), ""
	case parts[0] == "Volumes" && len(parts) > 1:
		if osn == "darwin" && isDir(filepath.Join("/Volumes", parts[1])) {
			return filepath.Join("/Volumes", filepath.FromSlash(strings.Join(parts[1:], "/"))), ""
		}
		return moved()
	case len(parts[0]) == 1 && parts[0] >= "A" && parts[0] <= "Z":
		root := parts[0] + ":" + string(os.PathSeparator)
		if osn == "windows" && isDir(root) {
			return filepath.Join(root, filepath.FromSlash(strings.Join(parts[1:], "/"))), ""
		}
		return moved()
	}
	return moved()
}

// zipExtractPrefix extracts every entry under prefix/ directly to dst,
// overwriting in place, never deleting. Zip-slip guarded.
func zipExtractPrefix(zr *zip.ReadCloser, prefix, dst string, cb func(string)) (files, overwritten, skipped int) {
	cleanDst := filepath.Clean(dst)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !strings.HasPrefix(f.Name, prefix+"/") {
			continue
		}
		rel := strings.TrimPrefix(f.Name, prefix+"/")
		target := filepath.Join(dst, filepath.FromSlash(rel))
		ct := filepath.Clean(target)
		if ct != cleanDst && !strings.HasPrefix(ct, cleanDst+string(os.PathSeparator)) {
			continue
		}
		existed := isFile(target)
		rc, err := f.Open()
		if err != nil {
			skipped++
			logln(cb, "  WARNING (could not read from archive): %s", f.Name)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0755)
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			skipped++
			logln(cb, "  WARNING (could not write, in use?): %s", target)
			continue
		}
		n, err := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			skipped++
			logln(cb, "  WARNING (write failed): %s", target)
			continue
		}
		files++
		if existed {
			overwritten++
		}
		progAdd(n)
	}
	return files, overwritten, skipped
}

// importRB previews (dryRun) or applies a RekordboxBackup_* folder onto this
// machine. Apply overwrites in place and never deletes anything.
func importRB(pkgDir, masterExtDest, osn, home, appdata, restoreTo string, dryRun bool, cb func(string)) {
	man, err := readManifest(pkgDir)
	if err != nil {
		logln(cb, "ERROR: this folder does not look like a Rekordbox backup (no readable manifest): %v", err)
		return
	}
	logln(cb, "Backup made with %s v%s on %s (%s), rekordbox %s",
		man.Tool, man.Version, man.SourceHost, man.SourceOS, man.AppVer)
	crossOS := man.SourceOS != osn
	if crossOS {
		logln(cb, "")
		logln(cb, "  NOTE: this backup comes from a different operating system (%s -> %s).", man.SourceOS, osn)
		logln(cb, "  Files will be restored to this system's equivalent locations, but rekordbox")
		logln(cb, "  stores absolute track paths inside its database — expect tracks to show as")
		logln(cb, "  missing until you use rekordbox's Relocate / missing-file feature.")
		logln(cb, "")
	}
	if !dryRun && rbRunning() {
		logln(cb, "ERROR: rekordbox is RUNNING on this computer. Close it completely, then click Restore again.")
		return
	}

	zipPath := filepath.Join(pkgDir, COREZIP)
	entries := zipEntries(zipPath)
	if len(entries) == 0 && len(man.Roots) > 0 {
		logln(cb, "ERROR: %s is missing or unreadable.", COREZIP)
		return
	}

	type target struct {
		root  manifestRoot
		dest  string
		note  string
		files int
		bytes int64
	}
	var targets []target
	var totalBytes int64
	for _, r := range man.Roots {
		dest, note := destForRoot(r, man.SourceOS, osn, home, appdata, masterExtDest)
		dest = redirectTo(restoreTo, dest)
		t := target{root: r, dest: dest, note: note}
		pre := "core/" + r.Key + "/"
		for name, sz := range entries {
			if strings.HasPrefix(name, pre) {
				t.files++
				t.bytes += sz
			}
		}
		totalBytes += t.bytes
		targets = append(targets, t)
	}
	type mtarget struct {
		m    manifestMusic
		src  string
		dest string
		note string
	}
	var mtargets []mtarget
	for _, m := range man.Music {
		src := filepath.Join(pkgDir, MUSICDIR, filepath.FromSlash(m.Mirror))
		dest, note := destForMusic(m, man.SourceOS, osn, home)
		dest = redirectTo(restoreTo, dest)
		mtargets = append(mtargets, mtarget{m: m, src: src, dest: dest, note: note})
		totalBytes += m.Bytes
	}

	if dryRun {
		logln(cb, "PREVIEW — what a real restore would do:")
		for _, t := range targets {
			verb := "CREATE"
			ow := 0
			if isDir(t.dest) {
				verb = "MERGE into existing"
				pre := "core/" + t.root.Key + "/"
				for name := range entries {
					if strings.HasPrefix(name, pre) {
						if isFile(filepath.Join(t.dest, filepath.FromSlash(strings.TrimPrefix(name, pre)))) {
							ow++
						}
					}
				}
			}
			logln(cb, "  [%s] %s -> %s", t.root.Key, verb, t.dest)
			logln(cb, "      %d file(s), %s%s", t.files, mb(t.bytes), map[bool]string{true: ", " + itoa(ow) + " would be OVERWRITTEN", false: ""}[ow > 0])
			if t.note != "" {
				logln(cb, "      NOTE: %s", t.note)
			}
		}
		for _, mt := range mtargets {
			verb := "CREATE"
			ow := 0
			if isDir(mt.dest) {
				verb = "MERGE into existing"
				filepath.WalkDir(mt.src, func(p string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() {
						return nil
					}
					rel, _ := filepath.Rel(mt.src, p)
					if isFile(filepath.Join(mt.dest, rel)) {
						ow++
					}
					return nil
				})
			}
			logln(cb, "  [music] %s -> %s", verb, mt.dest)
			logln(cb, "      %d file(s), %s%s", mt.m.Files, mb(mt.m.Bytes), map[bool]string{true: ", " + itoa(ow) + " would be OVERWRITTEN", false: ""}[ow > 0])
			if mt.note != "" {
				logln(cb, "      NOTE: %s", mt.note)
			}
		}
		cb("@@P@@100")
		logln(cb, "")
		logln(cb, "PREVIEW complete. Nothing was changed.")
		return
	}

	progReset(totalBytes, cb)
	added, overwritten, skipped := 0, 0, 0
	if len(targets) > 0 {
		cb("@@S@@Restoring rekordbox core…")
		zr, err := zip.OpenReader(zipPath)
		if err != nil {
			logln(cb, "ERROR: cannot open %s: %v", COREZIP, err)
			return
		}
		for _, t := range targets {
			logln(cb, "  restoring %s -> %s", t.root.Key, t.dest)
			if t.note != "" {
				logln(cb, "      NOTE: %s", t.note)
			}
			n, ow, sk := zipExtractPrefix(zr, "core/"+t.root.Key, t.dest, cb)
			added += n - ow
			overwritten += ow
			skipped += sk
		}
		zr.Close()
	}
	if len(mtargets) > 0 {
		cb("@@S@@Merging music files…")
		for _, mt := range mtargets {
			logln(cb, "  music: %s -> %s", filepath.Base(mt.src), mt.dest)
			if mt.note != "" {
				logln(cb, "      NOTE: %s", mt.note)
			}
			filepath.WalkDir(mt.src, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				rel, _ := filepath.Rel(mt.src, p)
				dst := filepath.Join(mt.dest, rel)
				existed := isFile(dst)
				if e := copyFile(p, dst); e != nil {
					skipped++
					logln(cb, "  WARNING (could not write): %s", dst)
					return nil
				}
				if existed {
					overwritten++
				} else {
					added++
				}
				if fi, e := d.Info(); e == nil {
					progAdd(fi.Size())
				}
				return nil
			})
		}
	}
	cb("@@P@@100")
	logln(cb, "")
	logln(cb, "DONE. %d file(s) added, %d overwritten, %d skipped. Nothing was deleted.", added, overwritten, skipped)
	guide := []string{
		"Open rekordbox — if it asks which database/library to use, pick the restored one.",
		"Library on another drive (e.g. D:\\PIONEER\\Master)? If it was restored elsewhere, set the folder in Preferences > Advanced > Database.",
		"Moved between Mac and Windows, or drive letters changed? Tracks may show as missing — use rekordbox's Relocate / missing-file feature.",
		"Streaming services (Beatport, TIDAL, SoundCloud…) may ask you to sign in again.",
	}
	if b, err := json.Marshal(guide); err == nil {
		cb("@@POP@@" + string(b))
	}
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
