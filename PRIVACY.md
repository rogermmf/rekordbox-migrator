# Privacy and Compliance

## What this tool does with your data

Rekordbox Migrator runs **entirely on your computer**. It reads your local
rekordbox folders and whatever music folders you tick, writes one backup to a
destination you choose, and restores from that backup. That is all.

- **No network calls.** The only "server" is a localhost web page used as the UI,
  bound to 127.0.0.1 on a random port and unreachable from the network.
- **No telemetry, no analytics, no accounts.** There is no "us" in the data path.
- **No third-party code.** Pure Go standard library, so the supply-chain surface
  is the Go toolchain itself.
- Machine-bound credentials and streaming-service logins are not part of a
  backup. Your library keeps the links to streamed tracks; you sign in again on
  the new machine.

## GDPR

The tool processes personal data only on your device, under your control. Nothing
is transmitted to the author or any third party, so no controller or processor
relationship arises. Your backup may contain personal data. Store and transfer it
as carefully as the original, and delete it when you are done. That is the whole
erasure story: delete the file.

## Your music files

Music you select is copied verbatim. The tool makes no judgement about
licensing, DRM or ownership of the audio it moves. Moving your own library
between your own machines is what it is for.

## Verifying the binary

Builds are reproducible from source. `scripts/build.sh` is the release path, and
`go build .` is the entire process if you would rather not trust a download.
