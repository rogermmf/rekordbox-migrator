# Changelog

## 1.2.0 — 2026-11-22

Folds in what a real Windows → Mac repair taught, and adds the Mac → Windows direction.
**The Windows build has not been run on real Windows.** Its logic is tested through fixtures on a Mac.

- **One repair flow everywhere.** `fixpaths` now previews, asks (`y`/`yes` in any case, or `--yes`), asks
  rekordbox to quit, applies, re-checks from disk, and prints the healthy line or the exact items left.
  The app's *Repair rekordbox settings* button and both one-click launchers use the same flow.
- **Graceful quit.** rekordbox is asked to quit and given 60 seconds. It is never force-closed. If it stays
  open, nothing is written.
- **Safer arguments.** An unknown flag now changes nothing. In 1.1.0 a typo such as `--dryrun` applied the repair.
- **Local API locked to the app's own page.** Exact Host and Origin checks; repair is POST only.
- **Mac → Windows mapping.** Only real Mac locations count as Mac paths; `/Users/Shared` is never taken for
  the old home; `~/Library` paths are not mapped to a meaningless Windows folder; library keys always point
  at this computer's library; `db-path` uses Windows backslashes.
- **Library and analysis folders stay separate.** When the database and the analysis data live in
  different folders, `pioneerDirectory`, `masterDbDirectory` and `options.json` each keep the right one.
- **Safer writes.** Atomic replace, originals never overwritten, XML and JSON values preserved exactly.
- **Windows console tool.** `RekordboxFix.exe` is a console build, because the windowed app has no
  input or output when started from a `.bat`. New launchers: `Fix rekordbox.command`, `Fix rekordbox.bat`.
- **Build.** Uses `lipo` when `makefat` is absent and no longer downloads a tool.
- Self-test: 271 checks, plus 2 launcher tests. New behaviour was mutation-tested, and an independent
  review with planted faults added the checks for what the suite had missed.

## 1.1.0 — 2026-11-13

Fixes the Windows → Mac failure "Unable to use or edit track analysis data", seen on a real move:
rekordbox's settings were restored verbatim and still pointed at `C:/Users/…/AppData/Roaming/Pioneer/rekordbox`.

- **Settings repair on restore.** `rekordbox3.settings` (and rekordbox's own `rekordbox3.backup.settings*`)
  and `rekordboxAgent/storage/options.json` are rewritten for the new computer: library and settings
  folders map to where they were restored, `<old home>/…` maps to `<new home>/…` (Windows *Videos* ↔
  Mac *Movies*), and paths with no equivalent (e.g. `D:/…` on a Mac) are removed so rekordbox uses its
  default — except the library keys, which point at the restored library. Every changed file keeps its
  original next to it as `*.before-pathfix-<stamp>`. The dry run lists each change.
- **Library lands in the right place.** A library from the source's default location now restores to
  this computer's default (`~/Library/Pioneer/rekordbox` on Mac, `%APPDATA%\Pioneer\rekordbox` on
  Windows) instead of a fallback folder; a same-OS move to a new username no longer restores into the
  old user's folder.
- **Safety copy before overwrite.** Existing `master.db` (+ `-wal`/`-shm`), `masterPlaylists6.xml`,
  `rekordbox3.settings` and `options.json` are copied to `~/RekordboxPreRestore_<stamp>/` first; the
  restore stops if that copy fails.
- **Repair for libraries already moved with 1.0.** *Scan my system* flags settings that still point at
  the other OS and offers **Repair rekordbox settings** (preview first); CLI: `RekordboxMigrator fixpaths
  [--dry-run]`. Refuses while rekordbox is running.
- Restore guidance: streaming tracks (Beatport, TIDAL…) need no relocating; only local files may.
- Self-test: 38 new checks (78 total) (Windows → Mac restore, live repair, unmappable library drive), each new
  behaviour mutation-tested.

## 1.0.0 — 2026-07-23

First release.

- Export: auto-detects the rekordbox core on Windows (`%APPDATA%\Pioneer\rekordbox6` + `rekordboxAgent`)
  and macOS (`~/Library/Application Support/Pioneer/*` + `~/Library/Pioneer/rekordbox`), for any username.
- Reads `rekordboxAgent/storage/options.json` (`db-path`) with `rekordbox3.settings`
  (`masterDbDirectory`) fallback to find a library living on another drive (e.g. `D:\PIONEER\Master`)
  and includes it automatically.
- Music scan: background walk of Music/Desktop/Documents/Downloads + secondary drives; folders
  listed with audio-only sizes and checkboxes; manual "Add folder…"; app bundles and system dirs excluded.
- Hybrid backup: verified `01_Rekordbox_Core.zip` + plain-mirrored `02_Music/` + `manifest.json`
  + `README_RESTORE.txt` in one dated folder.
- Import: dry-run preview first; overwrite/merge warning with required confirmation; refuses while
  rekordbox is running; never deletes anything; cross-OS best-effort with post-restore guidance
  (rekordbox Relocate).
- Single self-contained binary per OS (Go, no dependencies); UI in the browser; byte-accurate
  progress streaming.
