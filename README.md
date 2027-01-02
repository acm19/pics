# Pics

[![Tests](https://github.com/acm19/pics/actions/workflows/test.yml/badge.svg)](https://github.com/acm19/pics/actions/workflows/test.yml)
[![Release](https://img.shields.io/github/v/release/acm19/pics)](https://github.com/acm19/pics/releases)
[![codecov](https://codecov.io/github/acm19/pics/graph/badge.svg?token=NGC1P4AZLU)](https://codecov.io/github/acm19/pics)
[![Licence: GPL v3](https://img.shields.io/badge/Licence-GPLv3-blue.svg)](LICENSE)

A Go application for organising and compressing photos and videos. Replicates the functionality of the original `parse-pics.sh` bash script with improved error handling and structured logging.

For maintainers: see [RELEASING.md](RELEASING.md) for the release process.

## Features

- Copies media files from source subdirectories.
  - **Supported image formats:** JPG, JPEG, HEIC, PNG
  - **Supported video formats:** MOV, MP4, AVI, MKV, WEBM, FLV, WMV, M4V, 3GP, M2TS, MTS, OGV, TS
- Optional JPEG compression with configurable quality.
- Organises files into date-based directories (YYYY MM Month DD) using EXIF creation date when available.
- Moves regular videos to `videos/` and iPhone Live Photo `.mov` clips (paired with `.heic` photos) to `live_videos/`, keeping live video filenames matched 1:1 with their corresponding `.heic` images across `parse` and `rename`.
- Stores `OriginalFileName` metadata on images and live videos for origin tracking and idempotent recovery.
- Renames images sequentially (preserves original file extensions).
- Preserves file modification times.
- Structured logging with debug mode.
- Backup directories to S3 Glacier Deep Archive with deduplication (MD5 hash comparison).
- Thaw archived Glacier / Deep Archive backups and restore directories from S3 with date-range filtering.

## Requirements

- Go 1.24 or later.
- `exiftool` - for reading EXIF metadata to organise files by photo creation date (optional, falls back to file modification time if not installed).
- `jpegoptim` - for JPEG compression with EXIF preservation.
- AWS credentials configured (for S3 backup feature) - via environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION`) or `~/.aws/credentials` file.

### Installing ExifTool

**Ubuntu/Debian:**
```bash
sudo apt install libimage-exiftool-perl
```

**macOS:**
```bash
brew install exiftool
```

**Fedora/RHEL:**
```bash
sudo dnf install perl-Image-ExifTool
```

**Arch Linux:**
```bash
sudo pacman -S perl-image-exiftool
```

**Note:** If ExifTool is not installed, the application will automatically fall back to using file modification times for organising photos.

### Installing jpegoptim

**Ubuntu/Debian:**
```bash
sudo apt install jpegoptim
```

**macOS:**
```bash
brew install jpegoptim
```

**Fedora/RHEL:**
```bash
sudo dnf install jpegoptim
```

**Arch Linux:**
```bash
sudo pacman -S jpegoptim
```

## Building

```bash
make build
```

This creates a `pics` binary in the current directory.

## Shell Autocomplete

The `pics` CLI supports shell autocomplete for bash, zsh, fish, and powershell.

### Installation

Install autocomplete for your current shell:

```bash
pics install-autocomplete
```

The command will automatically detect your shell and install the completion script.

### Manual Installation

To install for a specific shell:

```bash
pics install-autocomplete --shell bash
pics install-autocomplete --shell zsh
pics install-autocomplete --shell fish
pics install-autocomplete --shell powershell
```

### Uninstallation

Remove autocomplete:

```bash
pics uninstall-autocomplete
```

### Supported Features

Autocomplete provides suggestions for:
- Commands: `parse`, `rename`, `backup`, `thaw`, `restore`
- Per-command flags:
  - `parse`: `--compress`, `--rate`, `--temp-dir`
  - `backup`: `--max-concurrent`
  - `thaw`: `--max-concurrent`, `--from`, `--to`, `--tier`, `--restore-days`
  - `restore`: `--max-concurrent`, `--from`, `--to`
- File paths and directories

## Usage

### Parse and organise media files

```bash
# Basic usage with default settings (quality 50)
./pics parse SOURCE_DIR TARGET_DIR

# Custom compression quality
./pics parse SOURCE_DIR TARGET_DIR --rate 75
./pics parse SOURCE_DIR TARGET_DIR -r 75

# Stage temporary files elsewhere when TARGET_DIR's parent is read-only
./pics parse SOURCE_DIR TARGET_DIR --temp-dir /fast/scratch

# Using make
make run ARGS="parse /path/to/source /path/to/target --rate 75"
```

**Arguments:**
- `SOURCE_DIR` - Directory containing subdirectories with media files.
- `TARGET_DIR` - Directory where organised files will be placed.

**Flags:**
- `--rate, -r` - JPEG compression quality (0-100, default: 50).
- `--temp-dir` - Parent directory for the staging directory used during parsing (default: a hidden sibling of `TARGET_DIR`, e.g. `.pics-tmp-*`). Staging next to `TARGET_DIR` keeps temporary files on the same filesystem as the target so they can be moved into place with an atomic rename, avoiding a cross-device copy and preventing large libraries from filling a RAM-backed `/tmp`. Set this flag when the parent of `TARGET_DIR` is read-only or on a different filesystem; it must be an existing directory that is neither `SOURCE_DIR` nor inside it.

### Rename a date-based directory

```bash
./pics rename DIRECTORY NAME

# Using make
make run ARGS="rename '/path/to/2025 12 December 15' Vacation"
```

**Arguments:**
- `DIRECTORY` - Path to the date-based directory (format: YYYY MM Month DD [current-name]).
- `NAME` - New name to append or replace after the date.

**Examples:**
```bash
# Add name to unnamed directory
./pics rename "/pics/2025 12 December 15" "Vacation"
# Result: /pics/2025 12 December 15 Vacation/
#         Images: 2025_12_December_15_Vacation_00001.jpg

# Replace existing name
./pics rename "/pics/2025 12 December 15 OldName" "NewName"
# Result: /pics/2025 12 December 15 NewName/
#         Images: 2025_12_December_15_NewName_00001.jpg
```

### Backup directories to S3

```bash
# Basic backup with default concurrency (5)
./pics backup SOURCE_DIR BUCKET

# Custom concurrency level
./pics backup SOURCE_DIR BUCKET --max-concurrent 3
./pics backup SOURCE_DIR BUCKET -c 3

# Using make
make run ARGS="backup /path/to/organised/pics my-backup-bucket --max-concurrent 3"
```

**Arguments:**
- `SOURCE_DIR` - Directory containing date-based subdirectories to backup.
- `BUCKET` - S3 bucket name where archives will be uploaded.

**Flags:**
- `--max-concurrent, -c` - Maximum concurrent operations (default: 5).

**How it works:**
- Creates tar.gz archives of each subdirectory in a temporary location (`/tmp/<random>_pic`).
- Counts images, videos, and live videos in each directory and includes counts in the S3 object key.
- Checks if objects already exist in S3 using MD5 hash comparison.
- Skips upload if identical archive already exists.
- Fails with error if object exists but hash differs (manual intervention required).
- Uploads new archives to S3 directly into Glacier Deep Archive (`DEEP_ARCHIVE`) with format: `directory-name (X images, Y videos, Z live videos).tar.gz`.
- Processes directories in parallel (configurable, default 5).
- Automatically cleans up temporary files after each upload.

**S3 object naming:**
Archives are named with image, video, and live video counts:
- `2025 12 December 15 Vacation (42 images, 3 videos, 12 live videos).tar.gz`
- `2025 11 November 20 (15 images, 0 videos, 0 live videos).tar.gz`

### Thaw archived backups in Glacier / Deep Archive

Archived backups in S3 Glacier or Glacier Deep Archive must be thawed before downloading them with `pics restore`:

```bash
# Initiate Bulk thaw (cheapest, up to 48h, keeps thawed copy for 7 days)
./pics thaw BUCKET

# Thaw a specific date range using Standard tier (up to 12h) for 14 days
./pics thaw BUCKET --from 08/2024 --to 03/2025 --tier Standard --restore-days 14
```

**Flags:**
- `--from` - Lower bound in format `YYYY` or `MM/YYYY`.
- `--to` - Upper bound in format `YYYY` or `MM/YYYY`.
- `--tier` - Retrieval tier: `Bulk` (default, cheapest, up to 48h), `Standard` (up to 12h), or `Expedited` (`GLACIER` Flexible Retrieval only).
- `--restore-days` - Number of days thawed objects remain downloadable (default: 7).
- `--max-concurrent, -c` - Maximum concurrent thaw requests (default: 5).

### Restore directories from S3

```bash
# Restore all backups
./pics restore BUCKET TARGET_DIR

# Restore only 2025 backups
./pics restore BUCKET TARGET_DIR --from 2025 --to 2025

# Restore from August 2024 onwards
./pics restore BUCKET TARGET_DIR --from 08/2024

# Restore up to June 2025
./pics restore BUCKET TARGET_DIR --to 06/2025

# Restore specific range: August 2024 to March 2025
./pics restore BUCKET TARGET_DIR --from 08/2024 --to 03/2025

# Custom concurrency
./pics restore BUCKET TARGET_DIR --max-concurrent 3 -c 3

# Using make
make run ARGS="restore my-backup-bucket /path/to/restore --from 2024 --to 2025"
```

**Arguments:**
- `BUCKET` - S3 bucket name containing the backups.
- `TARGET_DIR` - Directory where backups will be restored.

**Flags:**
- `--from` - Lower bound in format `YYYY` or `MM/YYYY` (e.g., `2024` or `08/2024`). If not set, no lower bound.
- `--to` - Upper bound in format `YYYY` or `MM/YYYY` (e.g., `2025` or `06/2025`). If not set, no upper bound.
- `--max-concurrent, -c` - Maximum concurrent operations (default: 5).

**How it works:**
- Lists all backup archives in the S3 bucket.
- Filters based on optional date range (year/month).
- Checks upfront whether any matching Glacier / Deep Archive objects still need thawing (instructing you to run `pics thaw` first if not ready).
- Downloads and extracts archives in parallel (configurable, default 5).
- Fails if a directory already exists (no overwriting).
- Automatically cleans up temporary files after extraction.
- Each archive is extracted to its original directory name (e.g., `2025 12 December 15 Vacation`).

### Environment Variables

- `DEBUG` - Enable debug logging (set to any non-empty value).

**Examples:**
```bash
# Enable debug logging
DEBUG=1 ./pics parse /source /target

# Debug with backup
DEBUG=1 ./pics backup /pics/organised my-backup-bucket

# Debug with restore
DEBUG=1 ./pics restore my-backup-bucket /restore --from 2025
```

## Logging

The application uses structured logging with two levels:

### Info Level (Default)

Shows major operations:
- Creating temporary directory.
- Copying media files.
- Compressing JPEGs.
- Organising by date.
- Final organisation.
- Summary statistics.

```
time=2025-12-15T10:30:00.000Z level=INFO msg="Starting media parsing" source=/source target=/target
time=2025-12-15T10:30:01.000Z level=INFO msg="Copying media files" source=/source target=/target/tmp_image
time=2025-12-15T10:30:05.000Z level=INFO msg="Compressing JPEGs" quality=50
time=2025-12-15T10:30:10.000Z level=INFO msg="Processing complete"
```

### Debug Level

Shows detailed operations including individual files:
- Processing each subdirectory.
- Copying individual files.
- Compressing individual files.

```bash
# Enable with DEBUG environment variable
DEBUG=1 ./pics parse /source /target
```

```
time=2025-12-15T10:30:02.000Z level=DEBUG msg="Processing subdirectory" dir=vacation
time=2025-12-15T10:30:02.000Z level=DEBUG msg="Copying file" from=/source/vacation/IMG_001.JPG to=/target/tmp_image/vacation-IMG_001.JPG
time=2025-12-15T10:30:05.000Z level=DEBUG msg="Found JPEG files" count=42
time=2025-12-15T10:30:05.000Z level=DEBUG msg="Compressing file" path=/target/tmp_image/vacation-IMG_001.JPG
```

## How It Works

1. **Validation**: Checks that source and target directories exist.
2. **Copy**: Copies all image files (JPG, JPEG, HEIC) and video files (MOV) from source subdirectories to a temporary directory, prefixing filenames with their subdirectory name.
3. **Compress** (optional): Re-encodes JPEG files at the specified quality level.
4. **Organise by Date**: Moves files into date-based directories based on EXIF creation date (falls back to file modification time if EXIF data is unavailable).
5. **Final Organisation**:
   - Moves regular video files into `videos/` subdirectories (numbered sequentially).
   - Moves iPhone Live Photo `.mov` files (those paired with a matching `.heic` file) into `live_videos/` subdirectories, matching the exact filename stem assigned to their paired `.heic` image.
   - Renames image files sequentially while preserving their original extensions (e.g., `2025_12_December_15_00001.jpg`, `2025_12_December_15_00002.heic`).
6. **Cleanup**: Removes temporary directory.

## Configuration Options

Compression can be disabled in code by modifying `ParseOptions`:

```go
opts := DefaultParseOptions()
opts.CompressJPEGs = false  // Skip compression
```

By default, compression is enabled with quality 50.

## Development

### Running Tests

```bash
make test
```

### Clean Build Artefacts

```bash
make clean
```

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request for guidelines on licensing, British English spelling, commit formatting, and testing. By submitting a contribution, you agree that your work is licensed under the GNU General Public License v3.0.

## Licence

Pics is licensed under the **GNU General Public License v3.0 (GPL-3.0)** — see [LICENSE](LICENSE) for the full text.

Desktop UI release packages bundle third-party command-line tools (`jpegoptim`, licensed under GPL-3.0+, and `ExifTool`, dual-licensed under the Artistic License 1.0 / GPL-1.0+) invoked as external subprocesses.

## Original Script

This replaces the functionality of `parse-pics.sh` with the following improvements:

- No external dependencies (no `jpegoptim` required).
- Better error handling and reporting.
- Structured logging.
- Type safety.
- Easier to test and maintain.
