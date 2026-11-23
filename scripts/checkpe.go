//go:build ignore

// checkpe verifies the Windows subsystem of built executables, without Python:
//
//	go run scripts/checkpe.go gui dist/RekordboxMigrator-win.exe console dist/RekordboxFix.exe
//
// The GUI exe must not open a console window (subsystem 2); the fix exe needs a
// console so a .bat can give it stdin/stdout (subsystem 3). Exit 1 on any mismatch.
package main

import (
	"debug/pe"
	"fmt"
	"os"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 || len(args)%2 != 0 {
		fmt.Fprintln(os.Stderr, "usage: checkpe (gui|console) file.exe [...]")
		os.Exit(2)
	}
	want := map[string]uint16{"gui": pe.IMAGE_SUBSYSTEM_WINDOWS_GUI, "console": pe.IMAGE_SUBSYSTEM_WINDOWS_CUI}
	bad := 0
	for i := 0; i < len(args); i += 2 {
		kind, path := args[i], args[i+1]
		w, ok := want[kind]
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown kind %q (use gui or console)\n", kind)
			os.Exit(2)
		}
		f, err := pe.Open(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %s: %v\n", path, err)
			bad++
			continue
		}
		var sub uint16
		switch oh := f.OptionalHeader.(type) {
		case *pe.OptionalHeader64:
			sub = oh.Subsystem
		case *pe.OptionalHeader32:
			sub = oh.Subsystem
		default:
			fmt.Fprintf(os.Stderr, "FAIL %s: no optional header\n", path)
			bad++
			f.Close()
			continue
		}
		f.Close()
		if sub != w {
			fmt.Fprintf(os.Stderr, "FAIL %s: subsystem %d, wanted %s (%d)\n", path, sub, kind, w)
			bad++
			continue
		}
		fmt.Printf("ok   %s: %s subsystem (%d)\n", path, kind, sub)
	}
	if bad > 0 {
		os.Exit(1)
	}
}
