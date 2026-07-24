# Security Policy

## Supported versions

Only the latest release is supported.

## Reporting a vulnerability

Please use GitHub's private vulnerability reporting, under the Security tab on
this repository. You should get a response within a few days. Please do not open
public issues for security reports.

## Scope notes

- The UI listens on 127.0.0.1 only, on a random port, and the process exits when
  the page closes.
- Backups are written in the clear, not encrypted. Treat a backup like the data
  it contains, and keep it on encrypted storage if that matters to you.
- The binaries are currently unsigned. Build from source if you need to verify.
