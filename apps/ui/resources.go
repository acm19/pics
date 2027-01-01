package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// ExtractBinaries extracts the platform-specific exiftool and jpegoptim binaries
// to a private per-process temporary directory and returns their paths along with
// the temporary directory path for cleanup on shutdown.
func ExtractBinaries() (exiftoolPath, jpegoptimPath, toolsDir string, err error) {
	return extractBinariesFromFS(resources, platformDir, platformExt, hasLib)
}

func extractBinariesFromFS(fsys fs.FS, dir, ext string, includeLib bool) (exiftoolPath, jpegoptimPath, toolsDir string, err error) {
	// Create a private per-process temporary directory (0700) for extracted binaries
	tempDir, err := os.MkdirTemp("", "pics-ui-tools-*")
	if err != nil {
		return "", "", "", fmt.Errorf("failed to create temp directory: %w", err)
	}
	if err := os.Chmod(tempDir, 0700); err != nil {
		_ = os.RemoveAll(tempDir)
		return "", "", "", fmt.Errorf("failed to secure temp directory: %w", err)
	}

	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = os.RemoveAll(tempDir)
		}
	}()

	binPerm := os.FileMode(0600)
	if ext == "" {
		binPerm = 0700
	}

	// Extract exiftool using forward-slash embed.FS paths
	exiftoolSrc := path.Join("build/resources", dir, "exiftool"+ext)
	exiftoolPath = filepath.Join(tempDir, "exiftool"+ext)
	if err := extractFile(fsys, exiftoolSrc, exiftoolPath, binPerm); err != nil {
		return "", "", "", fmt.Errorf("failed to extract exiftool: %w", err)
	}

	// Extract lib directory for exiftool on Unix platforms
	if includeLib {
		libSrc := path.Join("build/resources", dir, "lib")
		libDest := filepath.Join(tempDir, "lib")
		if err := extractDir(fsys, libSrc, libDest); err != nil {
			return "", "", "", fmt.Errorf("failed to extract exiftool lib: %w", err)
		}
	}

	// Extract jpegoptim
	jpegoptimSrc := path.Join("build/resources", dir, "jpegoptim"+ext)
	jpegoptimPath = filepath.Join(tempDir, "jpegoptim"+ext)
	if err := extractFile(fsys, jpegoptimSrc, jpegoptimPath, binPerm); err != nil {
		return "", "", "", fmt.Errorf("failed to extract jpegoptim: %w", err)
	}

	cleanupOnErr = false
	return exiftoolPath, jpegoptimPath, tempDir, nil
}

// extractFile extracts a single file from the embedded filesystem to the destination path.
func extractFile(fsys fs.FS, src, dst string, perm os.FileMode) error {
	data, err := fs.ReadFile(fsys, src)
	if err != nil {
		return fmt.Errorf("failed to read embedded file %s: %w", src, err)
	}

	if err := os.WriteFile(dst, data, perm); err != nil {
		return fmt.Errorf("failed to write file %s: %w", dst, err)
	}

	return nil
}

// extractDir recursively extracts a directory from the embedded filesystem.
func extractDir(fsys fs.FS, src, dst string) error {
	entries, err := fs.ReadDir(fsys, src)
	if err != nil {
		return fmt.Errorf("failed to read embedded dir %s: %w", src, err)
	}

	if err := os.MkdirAll(dst, 0700); err != nil {
		return fmt.Errorf("failed to create dir %s: %w", dst, err)
	}

	for _, entry := range entries {
		// embed.FS always uses forward slashes regardless of host OS
		srcPath := path.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if entry.IsDir() {
			if err := extractDir(fsys, srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := extractFile(fsys, srcPath, dstPath, 0600); err != nil {
				return err
			}
		}
	}

	return nil
}
