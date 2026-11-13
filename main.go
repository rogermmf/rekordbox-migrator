package main

import (
	"fmt"
	"os"
)

const VERSION = "1.1.0"

const TOOL = "Finessed Rekordbox Migrator"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "scan" {
		cmdScan()
		return
	}
	if len(args) > 0 && args[0] == "selftest" {
		os.Exit(selftest())
	}
	if len(args) > 0 && args[0] == "fixpaths" {
		// Repair rekordbox settings that still point at another computer's folders.
		// `fixpaths --dry-run` lists the changes without writing.
		home, _ := os.UserHomeDir()
		dry := len(args) > 1 && args[1] == "--dry-run"
		os.Exit(fixLivePaths(osName(), home, appDataDir(osName(), home), dry, nil)) // logln already prints
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Println(TOOL, VERSION)
		return
	}
	runUI()
}

func cmdScan() {
	home, _ := os.UserHomeDir()
	roots, appVer, warns := rekordboxRootsFrom(osName(), home, appDataDir(osName(), home))
	fmt.Println("rekordbox version:", appVer)
	fmt.Println("running:", rbRunning())
	for _, r := range roots {
		fmt.Printf("[%s] %s\n    %s (exists=%v, %d files, %s)\n", r.Key, r.Label, r.Path, r.Exists, r.Files, mb(r.Bytes))
	}
	for _, w := range warns {
		fmt.Println("WARNING:", w)
	}
}

func mb(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
}
