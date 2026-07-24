package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

func logln(cb func(string), f string, a ...interface{}) {
	s := fmt.Sprintf(f, a...)
	fmt.Println(s)
	if cb != nil {
		cb(s)
	}
}

// ----- fs helpers -----
func matchGlob(name string, globs []string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, name); ok {
			return true
		}
	}
	return false
}

func copyFile(s, d string) error {
	in, err := os.Open(s)
	if err != nil {
		return err
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(d), 0755)
	out, err := os.Create(d)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	return err
}

func nowStamp() string { return time.Now().Format("20060102-150405") }

// backupName is the user-facing backup folder name: RekordboxBackup_YY-MM-DD_HH-MM-SS
func backupName() string { return "RekordboxBackup_" + time.Now().Format("06-01-02_15-04-05") }

func safeName(s string) string {
	re := regexp.MustCompile("[^A-Za-z0-9._-]+")
	r := strings.Trim(re.ReplaceAllString(s, "_"), "_")
	if r == "" {
		return "item"
	}
	return r
}

func readJSON(p string) map[string]interface{} {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m map[string]interface{}
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

func writeJSON(p string, v interface{}) {
	os.MkdirAll(filepath.Dir(p), 0755)
	data, _ := json.MarshalIndent(v, "", "  ")
	os.WriteFile(p, data, 0644)
}

func isDir(p string) bool { fi, e := os.Stat(p); return e == nil && fi.IsDir() }

func isFile(p string) bool { fi, e := os.Stat(p); return e == nil && !fi.IsDir() }

func exists(p string) bool { _, e := os.Stat(p); return e == nil }

func osName() string { return runtime.GOOS }

// pathsEqualFold: case-insensitive on Windows, exact elsewhere.
func pathContains(parent, child string) bool {
	p := filepath.Clean(parent)
	c := filepath.Clean(child)
	if osName() == "windows" {
		p = strings.ToLower(p)
		c = strings.ToLower(c)
	}
	return c == p || strings.HasPrefix(c, p+string(os.PathSeparator))
}

// ----- byte-based progress (drives the @@P@@ bar; capped at 95, verify=97, done=100) -----
var progBytesDone, progBytesTot int64

var progPct int

var progCb func(string)

func progReset(total int64, cb func(string)) {
	progBytesDone, progBytesTot, progPct, progCb = 0, total, 0, cb
}

func progAdd(n int64) {
	if progCb == nil || progBytesTot <= 0 {
		return
	}
	progBytesDone += n
	pc := int(progBytesDone * 95 / progBytesTot)
	if pc > 95 {
		pc = 95
	}
	if pc != progPct {
		progPct = pc
		progCb(fmt.Sprintf("@@P@@%d", pc))
	}
}

// ----- zip helpers -----
func zipAddFileBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(filepath.ToSlash(name))
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// zipAddFileStream streams src into the archive (no whole-file allocation; master.db is 240+ MB).
func zipAddFileStream(zw *zip.Writer, name, src string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	w, err := zw.Create(filepath.ToSlash(name))
	if err != nil {
		return 0, err
	}
	return io.Copy(w, in)
}

func countTree(src string, exGlobs []string) (int, int64) {
	if !isDir(src) {
		return 0, 0
	}
	n := 0
	var t int64
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if matchGlob(d.Name(), exGlobs) {
			return nil
		}
		n++
		if fi, e := os.Stat(p); e == nil {
			t += fi.Size()
		}
		return nil
	})
	return n, t
}

// zipAddTreeB adds a whole tree under prefix, advancing byte progress.
func zipAddTreeB(zw *zip.Writer, src, prefix string, exGlobs []string, cb func(string)) (int, int64, int) {
	files, skipped := 0, 0
	var total int64
	filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if matchGlob(d.Name(), exGlobs) {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		n, err := zipAddFileStream(zw, prefix+"/"+filepath.ToSlash(rel), p)
		if err != nil {
			skipped++
			logln(cb, "  WARNING (skipped, in use?): %s", p)
			return nil
		}
		files++
		total += n
		progAdd(n)
		return nil
	})
	return files, total, skipped
}

func zipEntries(path string) map[string]int64 {
	m := map[string]int64{}
	if zr, err := zip.OpenReader(path); err == nil {
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() {
				m[f.Name] = int64(f.UncompressedSize64)
			}
		}
		zr.Close()
	}
	return m
}
