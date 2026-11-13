# Changelog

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
