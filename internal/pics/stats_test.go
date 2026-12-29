package pics

import (
	"os"
	"path/filepath"
	"testing"
)

// Helper functions

func createTestDir(t *testing.T, parentDir, name string) string {
	t.Helper()
	dirPath := filepath.Join(parentDir, name)
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		t.Fatalf("Failed to create directory %s: %v", dirPath, err)
	}
	return dirPath
}

func createTestFile(t *testing.T, dir, filename string) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create file %s: %v", filePath, err)
	}
	return filePath
}

func TestFileStats_ValidateDirectories(t *testing.T) {
	tmpDir := t.TempDir()

	// Create source and target directories
	sourceDir := createTestDir(t, tmpDir, "source")
	targetDir := createTestDir(t, tmpDir, "target")

	stats := NewFileStats()
	err := stats.ValidateDirectories(sourceDir, targetDir)

	if err != nil {
		t.Errorf("Expected no error for valid directories, got: %v", err)
	}
}

func TestFileStats_ValidateDirectories_NonexistentSource(t *testing.T) {
	tmpDir := t.TempDir()

	// Create only target directory
	targetDir := createTestDir(t, tmpDir, "target")
	nonexistentSource := filepath.Join(tmpDir, "nonexistent")

	stats := NewFileStats()
	err := stats.ValidateDirectories(nonexistentSource, targetDir)

	if err == nil {
		t.Error("Expected error for nonexistent source directory")
	}
}

func TestFileStats_ValidateDirectories_NonexistentTarget(t *testing.T) {
	tmpDir := t.TempDir()

	// Create only source directory
	sourceDir := createTestDir(t, tmpDir, "source")
	nonexistentTarget := filepath.Join(tmpDir, "nonexistent")

	stats := NewFileStats()
	err := stats.ValidateDirectories(sourceDir, nonexistentTarget)

	if err == nil {
		t.Error("Expected error for nonexistent target directory")
	}
}

func TestFileStats_ValidateDirectories_SourceIsFile(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a file instead of source directory
	sourceFile := createTestFile(t, tmpDir, "source.txt")
	targetDir := createTestDir(t, tmpDir, "target")

	stats := NewFileStats()
	err := stats.ValidateDirectories(sourceFile, targetDir)

	if err == nil {
		t.Error("Expected error when source is a file, not a directory")
	}
}

func TestFileStats_ValidateDirectories_TargetIsFile(t *testing.T) {
	tmpDir := t.TempDir()

	// Create source directory and target file
	sourceDir := createTestDir(t, tmpDir, "source")
	targetFile := createTestFile(t, tmpDir, "target.txt")

	stats := NewFileStats()
	err := stats.ValidateDirectories(sourceDir, targetFile)

	if err == nil {
		t.Error("Expected error when target is a file, not a directory")
	}
}

func TestFileStats_GetFileCount(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test files in root directory
	createTestFile(t, tmpDir, "file1.txt")
	createTestFile(t, tmpDir, "file2.jpg")
	createTestFile(t, tmpDir, "file3.mov")

	// Create subdirectory with files
	subDir := createTestDir(t, tmpDir, "subdir")
	createTestFile(t, subDir, "file4.txt")
	createTestFile(t, subDir, "file5.jpg")

	stats := NewFileStats()
	count, err := stats.GetFileCount(tmpDir)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should count only 3 supported media files (ignoring .txt files)
	if count != 3 {
		t.Errorf("Expected count 3, got %d", count)
	}
}

func TestFileStats_GetFileCount_EmptyDirectory(t *testing.T) {
	tmpDir := t.TempDir()

	stats := NewFileStats()
	count, err := stats.GetFileCount(tmpDir)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should count 0 files in empty directory
	if count != 0 {
		t.Errorf("Expected count 0, got %d", count)
	}
}

func TestFileStats_GetFileCount_NonexistentDirectory(t *testing.T) {
	stats := NewFileStats()
	_, err := stats.GetFileCount("/nonexistent/directory")

	if err == nil {
		t.Error("Expected error for nonexistent directory, got nil")
	}
}

func TestFileStats_GetFileCount_SkipsDotFiles(t *testing.T) {
	tmpDir := t.TempDir()

	// Create regular files
	createTestFile(t, tmpDir, "file1.txt")
	createTestFile(t, tmpDir, "file2.jpg")

	// Create dot files (should be skipped)
	createTestFile(t, tmpDir, ".hidden")
	createTestFile(t, tmpDir, ".DS_Store")

	// Create dot directory with files (should be skipped)
	dotDir := createTestDir(t, tmpDir, ".dotdir")
	createTestFile(t, dotDir, "file3.txt")

	stats := NewFileStats()
	count, err := stats.GetFileCount(tmpDir)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should count only 1 supported media file (file2.jpg), skipping dot files and unsupported formats
	if count != 1 {
		t.Errorf("Expected count 1, got %d", count)
	}
}

func TestFileStats_GetFileCount_NestedDirectories(t *testing.T) {
	tmpDir := t.TempDir()

	// Create files at multiple nesting levels
	createTestFile(t, tmpDir, "root1.txt")
	createTestFile(t, tmpDir, "root2.txt")

	level1 := createTestDir(t, tmpDir, "level1")
	createTestFile(t, level1, "file1.txt")

	level2 := createTestDir(t, level1, "level2")
	createTestFile(t, level2, "file2.txt")
	createTestFile(t, level2, "file3.txt")

	level3 := createTestDir(t, level2, "level3")
	createTestFile(t, level3, "file4.txt")

	stats := NewFileStats()
	count, err := stats.GetFileCount(tmpDir)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should count 0 files - all are unsupported .txt files
	if count != 0 {
		t.Errorf("Expected count 0, got %d", count)
	}
}

func TestFileStats_GetFileCount_OnlyDirectories(t *testing.T) {
	tmpDir := t.TempDir()

	// Create only directories, no files
	createTestDir(t, tmpDir, "dir1")
	createTestDir(t, tmpDir, "dir2")
	subDir := createTestDir(t, tmpDir, "dir3")
	createTestDir(t, subDir, "subdir1")

	stats := NewFileStats()
	count, err := stats.GetFileCount(tmpDir)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should count 0 files (directories don't count)
	if count != 0 {
		t.Errorf("Expected count 0, got %d", count)
	}
}

func TestFileStats_ValidateDirectories_OverlappingPaths(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := createTestDir(t, tmpDir, "photos")
	nestedInSource := createTestDir(t, sourceDir, "nested")
	deepInSource := createTestDir(t, nestedInSource, "deep")
	siblingWithPrefix := createTestDir(t, tmpDir, "photos2")

	stats := NewFileStats()

	t.Run("same directory", func(t *testing.T) {
		if err := stats.ValidateDirectories(sourceDir, sourceDir); err == nil {
			t.Error("Expected error when source and target are the same directory")
		}
	})

	t.Run("same directory with uncleaned path", func(t *testing.T) {
		unclean := sourceDir + string(filepath.Separator) + "."
		if err := stats.ValidateDirectories(sourceDir, unclean); err == nil {
			t.Error("Expected error when uncleaned paths refer to the same directory")
		}
	})

	t.Run("same directory via symlink", func(t *testing.T) {
		symlinkToSource := filepath.Join(tmpDir, "photos-link")
		if err := os.Symlink(sourceDir, symlinkToSource); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		if err := stats.ValidateDirectories(sourceDir, symlinkToSource); err == nil {
			t.Error("Expected error when target is a symlink to source")
		}
	})

	t.Run("target inside source", func(t *testing.T) {
		if err := stats.ValidateDirectories(sourceDir, nestedInSource); err == nil {
			t.Error("Expected error when target is inside source")
		}
		if err := stats.ValidateDirectories(sourceDir, deepInSource); err == nil {
			t.Error("Expected error when target is deeply nested inside source")
		}
	})

	t.Run("source inside target", func(t *testing.T) {
		if err := stats.ValidateDirectories(nestedInSource, sourceDir); err == nil {
			t.Error("Expected error when source is inside target")
		}
		if err := stats.ValidateDirectories(deepInSource, sourceDir); err == nil {
			t.Error("Expected error when source is deeply nested inside target")
		}
	})

	t.Run("sibling directory sharing name prefix is allowed", func(t *testing.T) {
		if err := stats.ValidateDirectories(sourceDir, siblingWithPrefix); err != nil {
			t.Errorf("Expected sibling directory with shared prefix to be valid, got: %v", err)
		}
	})
}

func TestIsSubpath_RootDirectory(t *testing.T) {
	sep := string(filepath.Separator)
	child := filepath.Join(sep, "tmp", "photos")

	if !isSubpath(sep, child) {
		t.Errorf("Expected %q to be recognised as inside %q", child, sep)
	}
	if isSubpath(child, sep) {
		t.Errorf("Expected %q not to be recognised as inside %q", sep, child)
	}
	if isSubpath(sep, sep) {
		t.Errorf("Expected %q not to be strictly nested inside itself", sep)
	}
}

func TestFileStats_GetFileCount_ExcludesZeroByteAndNonRegular(t *testing.T) {
	tmpDir := t.TempDir()

	validFile := createTestFile(t, tmpDir, "valid.jpg")
	emptyFile := filepath.Join(tmpDir, "empty.jpg")
	if err := os.WriteFile(emptyFile, []byte{}, 0644); err != nil {
		t.Fatalf("Failed to create 0-byte file: %v", err)
	}

	stats := NewFileStats()

	t.Run("excludes zero-byte files", func(t *testing.T) {
		count, err := stats.GetFileCount(tmpDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if count != 1 {
			t.Errorf("Expected count 1 (excluding 0-byte file), got %d", count)
		}
	})

	t.Run("excludes symlinks from count and unsupported files", func(t *testing.T) {
		validLink := filepath.Join(tmpDir, "link.jpg")
		if err := os.Symlink(validFile, validLink); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		brokenLink := filepath.Join(tmpDir, "broken.txt")
		if err := os.Symlink(filepath.Join(tmpDir, "missing.txt"), brokenLink); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}

		count, err := stats.GetFileCount(tmpDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if count != 1 {
			t.Errorf("Expected count 1 (excluding symlinks), got %d", count)
		}

		unsupported, err := stats.GetUnsupportedFiles(tmpDir)
		if err != nil {
			t.Fatalf("Expected no error from GetUnsupportedFiles, got: %v", err)
		}
		if len(unsupported) != 0 {
			t.Errorf("Expected symlinks to be excluded from unsupported files, got: %v", unsupported)
		}
	})

	t.Run("symlinked root directory with and without trailing slash", func(t *testing.T) {
		realDir := createTestDir(t, t.TempDir(), "real_src")
		createTestFile(t, realDir, "photo.jpg")
		createTestFile(t, realDir, "notes.txt")

		linkRoot := filepath.Join(t.TempDir(), "src_link")
		if err := os.Symlink(realDir, linkRoot); err != nil {
			t.Skipf("Skipping symlink root assertion: %v", err)
		}

		for _, root := range []string{linkRoot, linkRoot + string(filepath.Separator)} {
			count, err := stats.GetFileCount(root)
			if err != nil {
				t.Fatalf("GetFileCount(%q) failed: %v", root, err)
			}
			if count != 1 {
				t.Errorf("GetFileCount(%q) = %d, expected 1", root, count)
			}
			unsupported, err := stats.GetUnsupportedFiles(root)
			if err != nil {
				t.Fatalf("GetUnsupportedFiles(%q) failed: %v", root, err)
			}
			if len(unsupported) != 1 {
				t.Errorf("GetUnsupportedFiles(%q) returned %d files, expected 1", root, len(unsupported))
			}
		}
	})
}

func TestFileStats_GetFileCount_DotPrefixedAndRelativeRoots(t *testing.T) {
	tmpDir := t.TempDir()
	dotRoot := createTestDir(t, tmpDir, ".hidden_root")
	createTestFile(t, dotRoot, "photo1.jpg")
	createTestFile(t, dotRoot, ".hidden.jpg")
	createTestFile(t, createTestDir(t, dotRoot, ".dotdir"), "ignored.jpg")
	subDir := createTestDir(t, dotRoot, "sub")
	createTestFile(t, subDir, "photo2.jpg")

	stats := NewFileStats()

	count, err := stats.GetFileCount(dotRoot)
	if err != nil {
		t.Fatalf("Expected no error for dot-prefixed root, got: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected count 2 for dot-prefixed root, got %d", count)
	}

	t.Chdir(dotRoot)
	count, err = stats.GetFileCount(".")
	if err != nil {
		t.Fatalf("Expected no error for '.', got: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected count 2 for '.', got %d", count)
	}

	t.Chdir(subDir)
	count, err = stats.GetFileCount("..")
	if err != nil {
		t.Fatalf("Expected no error for '..', got: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected count 2 for '..', got %d", count)
	}
}

func TestFileStats_GetUnsupportedFiles_DotPrefixedAndRelativeRoots(t *testing.T) {
	tmpDir := t.TempDir()
	dotRoot := createTestDir(t, tmpDir, ".hidden_root")
	createTestFile(t, dotRoot, "photo.jpg")
	createTestFile(t, dotRoot, "notes.txt")
	createTestFile(t, dotRoot, ".secret.txt")
	createTestFile(t, createTestDir(t, dotRoot, ".dotdir"), "ignored.txt")
	subDir := createTestDir(t, dotRoot, "sub")
	createTestFile(t, subDir, "readme.md")

	stats := NewFileStats()

	unsupported, err := stats.GetUnsupportedFiles(dotRoot)
	if err != nil {
		t.Fatalf("Expected no error for dot-prefixed root, got: %v", err)
	}
	if len(unsupported) != 2 {
		t.Errorf("Expected 2 unsupported files in dot-prefixed root, got %d: %v", len(unsupported), unsupported)
	}

	t.Chdir(dotRoot)
	unsupported, err = stats.GetUnsupportedFiles(".")
	if err != nil {
		t.Fatalf("Expected no error for '.', got: %v", err)
	}
	if len(unsupported) != 2 {
		t.Errorf("Expected 2 unsupported files for '.', got %d: %v", len(unsupported), unsupported)
	}

	t.Chdir(subDir)
	unsupported, err = stats.GetUnsupportedFiles("..")
	if err != nil {
		t.Fatalf("Expected no error for '..', got: %v", err)
	}
	if len(unsupported) != 2 {
		t.Errorf("Expected 2 unsupported files for '..', got %d: %v", len(unsupported), unsupported)
	}

	if _, err := stats.GetUnsupportedFiles("/nonexistent/directory"); err == nil {
		t.Error("Expected error for nonexistent directory, got nil")
	}
}
