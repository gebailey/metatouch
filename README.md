# metatouch

Set a file's modification time from a date stored *inside* the file, like
`touch -d` but with the date read from the file's own metadata.

Pure Go, standard library only, builds to a single static binary.

## Install

```
go install github.com/gebailey/metatouch@latest
```

Or download a prebuilt binary for Linux, macOS or Windows from the
[Releases page](https://github.com/gebailey/metatouch/releases) (checksums are in
`SHA256SUMS`), or build from a checkout: `go build -o metatouch .`

A man page is included in the source as [`metatouch.1`](metatouch.1) (it is not
part of the prebuilt release archives). To install it by hand:
`install -Dm644 metatouch.1 /usr/local/share/man/man1/metatouch.1`.
Packagers should install it to `%{_mandir}/man1/`.

## Usage

```
metatouch [options] file|dir ...
```

| Option | Meaning |
|--------|---------|
| `-n`, `--dry-run` | Print what would change, modify nothing |
| `-v`, `--verbose` | Also report unchanged files and files skipped (unsupported type / no date) |
| `-r`, `--recursive` | Recurse into directories |
| `-u`, `--utc` | Treat timestamps with no timezone info as UTC instead of local time |
| `-V`, `--version` | Print the version and exit |
| `--formats` | List supported file formats and exit |
| `-h`, `--help` | Show usage |

Files are identified by their contents (magic bytes), not their extension.
Only the modification time is changed; the access time is left alone.
Exit status is 1 if any file could not be read or updated. Unsupported files
and files without a usable date are skipped silently (see `--verbose`) and do not
cause a failure.

## Supported file types (initial version)

| Type | Detected by | Date used (in priority order) |
|------|-------------|-------------------------------|
| **bzip2** (`.tar.bz2`) | `BZh` + block magic | bzip2 has no date field, so only a tar payload is handled: newest tar entry. Plain `.bz2` is skipped. |
| **DEB** | `!<arch>` + `debian-binary` member | Newest `ar` member mtime, which `dpkg-deb` sets to the build time (honors `SOURCE_DATE_EPOCH`). The xz/zstd members are not decompressed. |
| **gzip** (`.gz`, `.tar.gz`) | `1F 8B` | Header `MTIME` (UTC) if non-zero. If it is 0 and the payload is a tar archive, the newest tar entry. |
| **ISO 9660** (`.iso`) | `CD001` at offset 32769 | Primary Volume Descriptor modification date, else creation date (zone offset honored). The expiration and effective dates are ignored; they are policy dates, not build times. |
| **JPEG** | `FF D8 FF` | EXIF `DateTimeOriginal`, `DateTimeDigitized`, `DateTime`. Honors `OffsetTime*` tags when present, otherwise local time (or UTC with `--utc`). Zeroed/blank dates are ignored. |
| **MP4 / MOV** | `ftyp`/`moov`/... box at offset 4 | `mvhd` modification time, else creation time |
| **ODF** (`.odt` `.ods` `.odp`) | ZIP containing `meta.xml` | `dc:date` (last modified), else `meta:creation-date`. A date without a zone is treated as local time. Without a readable `meta.xml` (e.g. password-protected files) it falls back to the newest entry time, with DOS-only entry times read as UTC because LibreOffice writes them in UTC. |
| **OLE2** (`.doc` `.xls` `.ppt`) | `D0 CF 11 E0 A1 B1 1A E1` | `SummaryInformation` last-saved time, else creation time (UTC). |
| **OOXML** (`.docx` `.xlsx` `.pptx`) | ZIP containing `docProps/core.xml` | `dcterms:modified`, falling back to the ZIP rule above |
| **PE** (`.exe` `.dll` `.sys`, incl. installers such as InstallShield, NSIS, Inno Setup, MSI bootstrappers) | `MZ` + `PE` header | Authenticode countersignature time (legacy counter-signature or RFC 3161, including nested dual signatures), else the COFF link time. The link time is ignored when it is 0, in the future, or a reproducible-build hash (`/Brepro`). Signatures are not verified. The installer payload is not inspected. |
| **PDF** | `%PDF-` in first 1 KiB | Info dictionary `/ModDate`, else `/CreationDate`, found by following `startxref` (xref tables and xref streams, including Info dicts in compressed object streams; encrypted files are read when the user password is empty). If that fails, falls back to a raw text scan where the last occurrence wins (incremental updates). Missing timezone is treated as local time. |
| **PNG** | PNG signature | `tIME` chunk (UTC), else `eXIf` chunk (same rules as JPEG) |
| **RPM** | lead magic `ED AB EE DB` | Main header `BUILDTIME` (what `rpm -q --qf '%{BUILDTIME}'` reports). Signatures and digests are not verified. |
| **tar** | `ustar` at offset 257 | Newest entry mtime (zero mtimes ignored). |
| **ZIP** | `PK` signature | Newest entry time, same as `zip -o`. DOS-only entry times are interpreted as local time. |

Notes:
- `.jar`, `.apk` and other zip-based formats work via the plain ZIP rule.
- Files that lack the relevant metadata are left alone.

## Known limitations

- Compressed tar archives are read by decompressing the stream up to a 4 GiB
  cap (only when the gzip MTIME is unset). `.xz` and `.zst` are not supported.
- Tar entry times include directory entries, like the ZIP rule.
- PDF: encrypted files that need a password, filters other than FlateDecode,
  and files that only have XMP metadata are not handled by the structured lookup. The raw-text
  fallback searches only the first and last 1 MiB of the file.
- EXIF: only JPEG and PNG containers. TIFF, HEIC, WebP and RAW are not yet supported.
- EXIF dates without `OffsetTime` have no timezone, so local time is assumed.
  Use `--utc` to change that.
- ODF files without a readable `meta.xml` assume DOS entry times are UTC, as
  LibreOffice writes them. ODF files from writers that use local time (and
  have no `meta.xml`) will be off by the UTC offset. `--utc` has no effect here.
- MP4/MOV `mvhd` values that look like Unix-epoch rather than 1904-epoch are skipped.

## Build and test

```
go build -o metatouch .
go test ./...

# cross-compile examples
GOOS=linux  GOARCH=arm64 go build -o metatouch-linux-arm64 .
GOOS=darwin GOARCH=arm64 go build -o metatouch-darwin-arm64 .
```

## Examples

```
metatouch -n -r ~/Pictures        # preview
metatouch -r ~/Pictures ~/Documents
metatouch --utc report.pdf backup.zip
```
