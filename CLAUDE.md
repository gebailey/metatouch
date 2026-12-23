# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

`metatouch` sets a file's mtime from a date stored inside the file (like `touch -d`, with the date read from the file's metadata). Pure Go, standard library only (keep it that way: single static binary). See README.md for the user-facing flags and the table of supported formats and limitations; update that table when adding or changing a format.

## Commands

```
go build -o metatouch .     # the built binary is gitignored
go test ./...
go test -run TestName .     # single test
go vet ./...
```

## Architecture

Single `main` package, flat layout. Flow in `main.go`:

1. `process()` reads the first 1024 bytes and `detect()` identifies the type by magic bytes (never by extension).
2. The kind string is looked up in the `handlers` map. Each handler has the signature `func(f *os.File, size int64) (time.Time, string, error)`, taking a file positioned at offset 0 and returning the date plus a short description of its source.
3. `process()` compares against the current mtime, then applies `os.Chtimes` (zero atime = leave atime untouched) unless `--dry-run`.

Error contract: handlers return `errNoDate` for files that lack a usable date. `errUnsupported` means an unrecognized type. Both are skipped silently (shown with `--verbose`) and do not affect the exit status. Any other error is reported on stderr and makes the exit status 1.

Options are registered in `main()` under both a short and a long name via stdlib `flag` (no bundling like `-rn`; stdlib-only is deliberate).

Timestamps without timezone info (EXIF without OffsetTime, DOS zip times, PDF dates without an offset) must use the package-level `naiveLoc` (local time, or UTC with `--utc`), not `time.Local` directly. Exception: DOS entry times in ODF zips are read as UTC, because LibreOffice writes them that way.

Handler files: `exif.go` (JPEG/EXIF, shared with PNG's `eXIf` chunk), `png.go`, `pdf.go` + `pdfinfo.go` + `pdfcrypt.go` (structured xref/Info-dict lookup, with a raw-text scan fallback; pdfcrypt decrypts empty-user-password files), `zip.go` (plain ZIP, OOXML and ODF), `archive.go` (gzip/bzip2/tar, including newest entry in compressed tars), `rpm.go`, `mp4.go`.

To add a format: add a magic-byte case to `detect()`, write a handler, register it in `handlers`, add an entry to the `formats` table in `formats.go` (for `--formats`; a test enforces it matches `handlers`), add a test. Also update the format and option descriptions in the man page `metatouch.1` (hand-written roff, shipped in the source tarball but not in the release archives); lint it with `groff -man -ww -z metatouch.1`.

## Tests

Tests build fixture files in memory and write them to temp dirs (`tmpFile` helper in `metatouch_test.go`) rather than using checked-in binaries. `metatouch_test.go` sets `naiveLoc = time.UTC` in `init()` so results don't depend on the machine's timezone. The `check` helper runs detection plus the handler and compares the time.

## Releasing

Versions are semver tags `vX.Y.Z` (pre-1.0: minor bumps may break). Releases are built by GoReleaser (`.goreleaser.yaml`) from `.github/workflows/release.yml` when a `v*` tag is pushed; `ci.yml` runs vet and tests on pushes and PRs. To release: make sure `main` is green and pushed, then `git tag -a vX.Y.Z -m "metatouch X.Y.Z" && git push origin vX.Y.Z`. Never move or delete a pushed tag (the Go module proxy caches it); fix forward with a new patch version.
