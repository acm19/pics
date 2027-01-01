package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestExtractBinariesFromFS_UnixWithLib(t *testing.T) {
	fsys := fstest.MapFS{
		"build/resources/linux/exiftool":                     {Data: []byte("#!/usr/bin/env perl\n")},
		"build/resources/linux/jpegoptim":                    {Data: []byte("fake-jpegoptim")},
		"build/resources/linux/lib/Image/ExifTool.pm":        {Data: []byte("package Image::ExifTool;")},
		"build/resources/linux/lib/Image/ExifTool/Writer.pm": {Data: []byte("package Writer;")},
	}

	etPath, joPath, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
	if err != nil {
		t.Fatalf("Expected extraction to succeed, got: %v", err)
	}
	defer os.RemoveAll(toolsDir)

	// Verify private 0700 temp directory with random suffix
	if !strings.HasPrefix(filepath.Base(toolsDir), "pics-ui-tools-") {
		t.Errorf("Expected per-process temp dir prefix pics-ui-tools-, got %s", toolsDir)
	}
	info, err := os.Stat(toolsDir)
	if err != nil {
		t.Fatalf("Failed to stat toolsDir: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0700 {
			t.Errorf("Expected toolsDir mode 0700, got %o", perm)
		}
	}

	// Verify binaries are extracted and executable
	for _, bin := range []string{etPath, joPath} {
		fi, err := os.Stat(bin)
		if err != nil {
			t.Fatalf("Expected extracted binary %s to exist: %v", bin, err)
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm()&0100 == 0 {
			t.Errorf("Expected binary %s to be executable, got mode %o", bin, fi.Mode().Perm())
		}
	}

	// Verify nested lib files extracted
	nested := filepath.Join(toolsDir, "lib", "Image", "ExifTool", "Writer.pm")
	data, err := os.ReadFile(nested)
	if err != nil {
		t.Fatalf("Expected nested lib file %s to exist: %v", nested, err)
	}
	if string(data) != "package Writer;" {
		t.Errorf("Unexpected nested file content: %q", string(data))
	}

	// Verify second call creates a distinct temp directory
	_, _, toolsDir2, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
	if err != nil {
		t.Fatalf("Expected second extraction to succeed, got: %v", err)
	}
	defer os.RemoveAll(toolsDir2)
	if toolsDir == toolsDir2 {
		t.Errorf("Expected unique temp directories per call, got same path %s", toolsDir)
	}
}

func TestExtractBinariesFromFS_WindowsWithExiftoolFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"build/resources/windows/exiftool.exe":                         {Data: []byte("MZ-exiftool")},
		"build/resources/windows/jpegoptim.exe":                        {Data: []byte("MZ-jpegoptim")},
		"build/resources/windows/exiftool_files/perl538.dll":           {Data: []byte("perl-dll")},
		"build/resources/windows/exiftool_files/lib/_charnames.pm":     {Data: []byte("underscore-module")},
		"build/resources/windows/exiftool_files/lib/Image/ExifTool.pm": {Data: []byte("win-exiftool-pm")},
	}

	etPath, joPath, toolsDir, err := extractBinariesFromFS(fsys, "windows", ".exe", "exiftool_files", true)
	if err != nil {
		t.Fatalf("Expected Windows extraction with exiftool_files to succeed, got: %v", err)
	}
	defer os.RemoveAll(toolsDir)

	if filepath.Base(etPath) != "exiftool.exe" {
		t.Errorf("Expected exiftool.exe, got %s", etPath)
	}
	if filepath.Base(joPath) != "jpegoptim.exe" {
		t.Errorf("Expected jpegoptim.exe, got %s", joPath)
	}

	dllData, err := os.ReadFile(filepath.Join(toolsDir, "exiftool_files", "perl538.dll"))
	if err != nil {
		t.Fatalf("Expected exiftool_files/perl538.dll to be extracted: %v", err)
	}
	if string(dllData) != "perl-dll" {
		t.Errorf("Unexpected DLL contents: %q", string(dllData))
	}

	underscorePM := filepath.Join(toolsDir, "exiftool_files", "lib", "_charnames.pm")
	if _, err := os.Stat(underscorePM); err != nil {
		t.Fatalf("Expected underscore-prefixed Perl module to be extracted: %v", err)
	}

	nestedPM := filepath.Join(toolsDir, "exiftool_files", "lib", "Image", "ExifTool.pm")
	if _, err := os.Stat(nestedPM); err != nil {
		t.Fatalf("Expected nested Windows exiftool_files file to be extracted: %v", err)
	}
}

func TestExtractBinariesFromFS_WindowsMissingRequiredExiftoolFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"build/resources/windows/exiftool.exe":  {Data: []byte("MZ-exiftool")},
		"build/resources/windows/jpegoptim.exe": {Data: []byte("MZ-jpegoptim")},
	}

	_, _, toolsDir, err := extractBinariesFromFS(fsys, "windows", ".exe", "exiftool_files", true)
	if err == nil {
		os.RemoveAll(toolsDir)
		t.Fatal("Expected error when required Windows exiftool_files directory is missing")
	}
}

func TestExtractBinariesFromFS_ErrorPaths(t *testing.T) {
	isolatedTmp := t.TempDir()
	if runtime.GOOS != "windows" {
		t.Setenv("TMPDIR", isolatedTmp)
		t.Cleanup(func() {
			leftovers, err := filepath.Glob(filepath.Join(isolatedTmp, "pics-ui-tools-*"))
			if err != nil {
				t.Fatalf("Failed to glob temporary directories: %v", err)
			}
			if len(leftovers) != 0 {
				t.Errorf("Expected zero leftover pics-ui-tools-* directories after extraction errors, found: %v", leftovers)
			}
		})
	}
	t.Run("missing exiftool", func(t *testing.T) {
		fsys := fstest.MapFS{
			"build/resources/linux/jpegoptim": {Data: []byte("jo")},
		}
		_, _, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
		if err == nil {
			os.RemoveAll(toolsDir)
			t.Fatal("Expected error when exiftool is missing")
		}
	})

	t.Run("missing required aux dir", func(t *testing.T) {
		fsys := fstest.MapFS{
			"build/resources/linux/exiftool":  {Data: []byte("et")},
			"build/resources/linux/jpegoptim": {Data: []byte("jo")},
		}
		_, _, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
		if err == nil {
			os.RemoveAll(toolsDir)
			t.Fatal("Expected error when required lib directory is missing")
		}
		if toolsDir != "" {
			t.Errorf("Expected empty toolsDir on error, got %q", toolsDir)
		}
	})

	t.Run("required aux path is a file not a directory", func(t *testing.T) {
		fsys := fstest.MapFS{
			"build/resources/linux/exiftool":  {Data: []byte("et")},
			"build/resources/linux/jpegoptim": {Data: []byte("jo")},
			"build/resources/linux/lib":       {Data: []byte("not-a-dir")},
		}
		_, _, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
		if err == nil {
			os.RemoveAll(toolsDir)
			t.Fatal("Expected error when required lib entry is not a directory")
		}
	})

	t.Run("missing jpegoptim", func(t *testing.T) {
		fsys := fstest.MapFS{
			"build/resources/linux/exiftool":              {Data: []byte("et")},
			"build/resources/linux/lib/Image/ExifTool.pm": {Data: []byte("pm")},
		}
		_, _, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "lib", true)
		if err == nil {
			os.RemoveAll(toolsDir)
			t.Fatal("Expected error when jpegoptim is missing")
		}
	})
}

func TestExtractBinaries_RealPlatformResources(t *testing.T) {
	etPath, joPath, toolsDir, err := ExtractBinaries()
	if err != nil {
		t.Fatalf("Expected ExtractBinaries to succeed: %v", err)
	}
	defer os.RemoveAll(toolsDir)

	if _, err := os.Stat(etPath); err != nil {
		t.Fatalf("Expected extracted exiftool at %s: %v", etPath, err)
	}
	if _, err := os.Stat(joPath); err != nil {
		t.Fatalf("Expected extracted jpegoptim at %s: %v", joPath, err)
	}
}

func TestExtractHelpers_ErrorPaths(t *testing.T) {
	t.Run("extractBinariesFromFS fails when TMPDIR does not exist", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("TMPDIR is Unix-specific")
		}
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing-tmpdir"))
		fsys := fstest.MapFS{
			"build/resources/linux/exiftool":  {Data: []byte("et")},
			"build/resources/linux/jpegoptim": {Data: []byte("jo")},
		}
		if _, _, toolsDir, err := extractBinariesFromFS(fsys, "linux", "", "", false); err == nil {
			_ = os.RemoveAll(toolsDir)
			t.Fatal("Expected error when TMPDIR does not exist")
		}
	})

	t.Run("extractFile fails when destination parent is a file", func(t *testing.T) {
		tmpDir := t.TempDir()
		blocker := filepath.Join(tmpDir, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
			t.Fatalf("Failed to create blocker file: %v", err)
		}
		fsys := fstest.MapFS{"src.txt": {Data: []byte("hello")}}
		if err := extractFile(fsys, "src.txt", filepath.Join(blocker, "out.txt"), 0600); err == nil {
			t.Fatal("Expected extractFile error when parent is a regular file")
		}
	})

	t.Run("extractDir fails when destination is a regular file", func(t *testing.T) {
		tmpDir := t.TempDir()
		blocker := filepath.Join(tmpDir, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
			t.Fatalf("Failed to create blocker file: %v", err)
		}
		fsys := fstest.MapFS{"dir/a.txt": {Data: []byte("hello")}}
		if err := extractDir(fsys, "dir", blocker); err == nil {
			t.Fatal("Expected extractDir error when destination is a regular file")
		}
	})

	t.Run("extractDir propagates nested subdir and file errors", func(t *testing.T) {
		tmpDir := t.TempDir()
		nestedDest := filepath.Join(tmpDir, "dest1")
		if err := os.MkdirAll(nestedDest, 0700); err != nil {
			t.Fatalf("Failed to create dest1: %v", err)
		}
		if err := os.WriteFile(filepath.Join(nestedDest, "sub"), []byte("x"), 0600); err != nil {
			t.Fatalf("Failed to create blocking file: %v", err)
		}
		fsysSub := fstest.MapFS{"dir/sub/file.txt": {Data: []byte("hello")}}
		if err := extractDir(fsysSub, "dir", nestedDest); err == nil {
			t.Fatal("Expected extractDir error when nested subdir path is a regular file")
		}

		fileDest := filepath.Join(tmpDir, "dest2")
		if err := os.MkdirAll(filepath.Join(fileDest, "file.txt"), 0700); err != nil {
			t.Fatalf("Failed to create blocking directory: %v", err)
		}
		fsysFile := fstest.MapFS{"dir/file.txt": {Data: []byte("hello")}}
		if err := extractDir(fsysFile, "dir", fileDest); err == nil {
			t.Fatal("Expected extractDir error when nested file path is a directory")
		}
	})
}
