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
- A safety copy of your current database and settings goes to `~/RekordboxPreRestore_<date>/`
  before anything is overwritten.
- **Mac ↔ Windows (or a new username):** files restore to this computer's equivalent locations
  and rekordbox's own settings are **repaired** to point at them (library folder, recording /
  sampler folders, Videos ↔ Movies…). Without this, rekordbox fails with *"Unable to use or edit
  track analysis data"*. Each changed settings file keeps its original as `*.before-pathfix-*`.
- Streaming tracks (Beatport, TIDAL, SoundCloud…) need nothing. **Local** music files may show as
  missing after a Mac ↔ Windows move (their paths live in rekordbox's encrypted database) — use
  rekordbox's **Relocate** / missing-file feature. The app guides you.

## Already moved with 1.0 and seeing "Unable to use or edit track analysis data"?

Close rekordbox, run the app, click **Scan my system** — if your settings still point at the
old computer it says so and offers **Repair rekordbox settings** (with a preview). Command line:
`RekordboxMigrator fixpaths --dry-run`, then `RekordboxMigrator fixpaths`.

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

Debug helpers: `RekordboxMigrator scan` prints what would be detected (and flags settings that point at
another computer); `fixpaths [--dry-run]` repairs them; `selftest` runs the test suite; `version` prints the version.

MIT License.
