# Finessed Rekordbox Migrator

Back up and move your **rekordbox** DJ library between computers (Windows and Mac).
One file, no setup — a single binary that opens its UI in your browser.

Built by **Roger Martinez** · Powered by [Unicornus.ai](https://unicornus.ai) and [The Finessed Hub](https://finessedhub.com)

## What it backs up

**Rekordbox core (always):**
- Windows: `%APPDATA%\Pioneer\rekordbox6` and `%APPDATA%\Pioneer\rekordboxAgent`
- macOS: `~/Library/Application Support/Pioneer/{rekordbox6, rekordboxAgent}` and `~/Library/Pioneer/rekordbox`
- **Plus** the library/database folder wherever it actually lives — the app reads
  `rekordboxAgent/storage/options.json` (`db-path`, `analysis-data-root-path`) and falls back to
  `rekordbox3.settings` (`masterDbDirectory`), so a library on another drive
  (e.g. `D:\PIONEER\Master`) is detected and included automatically. Works for any username.

The core carries your database, playlists, cues, beatgrids, history and the links to
streamed tracks (Beatport, TIDAL, SoundCloud…).

**Your music files (your choice):** an automatic scan of Music/Desktop/Documents/Downloads
and secondary drives lists every folder containing audio (mp3, wav, aiff, flac, m4a, ogg,
wma, aac) with sizes — tick what travels, or add any folder manually. App bundles and
system folders are excluded.

## Backup layout (hybrid)

```
RekordboxBackup_YY-MM-DD_HH-MM-SS/
├── 01_Rekordbox_Core.zip   (verified archive of the core + manifest)
├── 02_Music/               (your audio files, mirrored as plain folders)
├── manifest.json           (what was backed up, from where)
└── README_RESTORE.txt
```

Music is copied as plain files (fast for 100+ GB collections, browsable, merge-friendly);
the core is a single verified zip.

## Restoring

Run the app on the new computer → **Import** tab → pick the backup folder →
**Preview (dry run)** shows exactly what will happen → confirm → **Restore backup**.

- ⚠ **Restoring overwrites existing rekordbox files and it can't be undone.** Music merges
  into pre-existing folders of the same name; nothing already there disappears unless a
  same-named file is replaced.
- Import refuses to run while rekordbox is open.
- Nothing is ever deleted — files are only added or overwritten.
- Mac ↔ Windows moves are supported best-effort: files restore to this OS's equivalent
  locations, but rekordbox stores absolute paths in its (encrypted) database — use
  rekordbox's own **Relocate** / missing-file feature afterwards. The app guides you.

## Running it

- **Windows:** double-click `RekordboxMigrator-win.exe` (SmartScreen → *More info → Run anyway*; unsigned).
- **macOS:** expand `RekordboxMigrator-mac.tar.gz`, right-click `RekordboxMigrator.app` → **Open** (unsigned).

Close rekordbox before exporting or importing.

## Building from source

Go 1.22+:

```
./scripts/build.sh    # → dist/RekordboxMigrator-win.exe + dist/RekordboxMigrator-mac.tar.gz
go test ./...         # self-test suite (fixtures; never touches your real library)
```

Debug helpers: `RekordboxMigrator scan` prints what would be detected; `selftest` runs the test suite; `version` prints the version.

MIT License.
