package main

import (
	"fmt"
	"os"
)

const VERSION = "1.2.0"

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
		o, help, err := parseFixArgs(args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			fmt.Fprint(os.Stderr, fixUsage)
			os.Exit(2) // nothing was changed
		}
		if help {
			fmt.Print(fixUsage)
			return
		}
		home, _ := os.UserHomeDir()
		os.Exit(runFixFlow(osName(), home, appDataDir(osName(), home), o, os.Stdin, nil)) // logln already prints
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Println(TOOL, VERSION)
		return
	}
	runUI()
}

const fixUsage = `Usage: RekordboxMigrator fixpaths [--dry-run] [--yes] [--help]

  Repairs rekordbox settings that still point at another computer's folders.
  It shows every change first, then asks before writing anything.

  --dry-run   show the changes and stop; nothing is changed
  --yes       do not ask for confirmation
  --help      show this text

  rekordbox is asked to quit (never forced); save your work first.
  Exit codes: 0 healthy or repaired, 1 failed or items remain, 2 declined or bad option.
`

// parseFixArgs reads the arguments after "fixpaths". Only --dry-run, --yes and
// --help exist, in any order; anything else is an error (a typo such as
// "--dryrun" must never fall through to a real repair).
func parseFixArgs(args []string) (o fixOpts, help bool, err error) {
	for _, a := range args {
		switch a {
		case "--dry-run":
			o.DryRun = true
		case "--yes":
			o.Yes = true
		case "--help":
			help = true
		default:
			return fixOpts{}, false, fmt.Errorf("unknown option %q", a)
		}
	}
	return o, help, nil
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
