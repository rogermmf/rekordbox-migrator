# Changelog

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
