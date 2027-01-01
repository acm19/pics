//go:build windows

package main

import "embed"

// Embed the Windows binaries and the full exiftool_files directory (using all:
// so Strawberry Perl stdlib files starting with '_' or '.' are preserved).
//
//go:embed build/resources/windows/exiftool.exe build/resources/windows/jpegoptim.exe all:build/resources/windows/exiftool_files
var resources embed.FS

const platformDir = "windows"
const platformExt = ".exe"
const auxDirName = "exiftool_files"
const auxDirRequired = true
