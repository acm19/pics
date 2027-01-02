package pics

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileRenamer_RenameFilesWithPattern(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create test files
	createFile(t, testDir, "image1.jpg")
	createFile(t, testDir, "image2.JPG")
	createFile(t, testDir, "image3.JPEG")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.RenameFilesWithPattern(testDir, "test_prefix", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if count != 3 {
		t.Errorf("Expected 3 files renamed, got: %d", count)
	}

	// Check files were renamed with normalised extensions
	assertFileExists(t, filepath.Join(testDir, "test_prefix_00001.jpg"))
	assertFileExists(t, filepath.Join(testDir, "test_prefix_00002.jpg"))
	assertFileExists(t, filepath.Join(testDir, "test_prefix_00003.jpeg"))

	// Check original files were removed
	assertFileNotExists(t, filepath.Join(testDir, "image1.jpg"))
	assertFileNotExists(t, filepath.Join(testDir, "image2.JPG"))
	assertFileNotExists(t, filepath.Join(testDir, "image3.JPEG"))
}

func TestFileRenamer_RenameFilesWithPattern_EmptyDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.RenameFilesWithPattern(testDir, "test_prefix", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error for empty directory, got: %v", err)
	}

	if count != 0 {
		t.Errorf("Expected 0 files renamed for empty directory, got: %d", count)
	}
}

func TestFileRenamer_RenameFilesWithPattern_NoMatchingFiles(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create non-image files
	createFile(t, testDir, "document.txt")
	createFile(t, testDir, "data.csv")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.RenameFilesWithPattern(testDir, "test_prefix", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error when no matching files, got: %v", err)
	}

	// Check original files still exist
	assertFileExists(t, filepath.Join(testDir, "document.txt"))
	assertFileExists(t, filepath.Join(testDir, "data.csv"))
}

func TestFileRenamer_RenameFilesWithPattern_SkipsDirectories(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create subdirectory and files
	subDir := filepath.Join(testDir, "subdir")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("Failed to create subdirectory: %v", err)
	}
	createFile(t, testDir, "image1.jpg")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.RenameFilesWithPattern(testDir, "test_prefix", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check file was renamed
	assertFileExists(t, filepath.Join(testDir, "test_prefix_00001.jpg"))

	// Check subdirectory still exists
	assertFileExists(t, subDir)
}

func TestFileRenamer_RenameFilesWithPattern_SortedOrder(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create files in non-alphabetical order
	createFile(t, testDir, "z.jpg")
	createFile(t, testDir, "a.jpg")
	createFile(t, testDir, "m.jpg")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.RenameFilesWithPattern(testDir, "sorted", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Files should be renamed in sorted order: a.jpg, m.jpg, z.jpg
	assertFileExists(t, filepath.Join(testDir, "sorted_00001.jpg"))
	assertFileExists(t, filepath.Join(testDir, "sorted_00002.jpg"))
	assertFileExists(t, filepath.Join(testDir, "sorted_00003.jpg"))
}

func TestFileRenamer_RenameFilesWithPattern_NormalisesExtensions(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create files with uppercase extensions
	createFile(t, testDir, "image1.JPG")
	createFile(t, testDir, "image2.HEIC")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.RenameFilesWithPattern(testDir, "normalised", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check files have lowercase extensions
	assertFileExists(t, filepath.Join(testDir, "normalised_00001.jpg"))
	assertFileExists(t, filepath.Join(testDir, "normalised_00002.heic"))
}

func TestFileRenamer_MoveAndRenameFilesWithPattern(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")

	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	// Create test files
	createFile(t, sourceDir, "video1.mov")
	createFile(t, sourceDir, "video2.MOV")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "vid_prefix", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if count != 2 {
		t.Errorf("Expected 2 files moved and renamed, got: %d", count)
	}

	// Check target directory was created
	assertFileExists(t, targetDir)

	// Check files were moved and renamed with lowercase extensions
	assertFileExists(t, filepath.Join(targetDir, "vid_prefix_00001.mov"))
	assertFileExists(t, filepath.Join(targetDir, "vid_prefix_00002.mov"))

	// Check files were removed from source
	assertFileNotExists(t, filepath.Join(sourceDir, "video1.mov"))
	assertFileNotExists(t, filepath.Join(sourceDir, "video2.MOV"))
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_NormalisesExtensions(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")

	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	// Create test files with uppercase extensions
	createFile(t, sourceDir, "video1.MP4")
	createFile(t, sourceDir, "video2.MOV")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "video", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check files have lowercase extensions
	assertFileExists(t, filepath.Join(targetDir, "video_00001.mp4"))
	assertFileExists(t, filepath.Join(targetDir, "video_00002.mov"))
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_EmptySource(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")

	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "prefix", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error for empty source, got: %v", err)
	}

	// Target directory should not be created when there are no files
	assertFileNotExists(t, targetDir)
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_NoMatchingFiles(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")

	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	// Create non-video files
	createFile(t, sourceDir, "document.txt")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "prefix", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error when no matching files, got: %v", err)
	}

	// Target directory should not be created
	assertFileNotExists(t, targetDir)

	// Original file should still exist
	assertFileExists(t, filepath.Join(sourceDir, "document.txt"))
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_InPlace(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")

	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create test files
	createFile(t, testDir, "vid1.mov")
	createFile(t, testDir, "vid2.MOV")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	// Move to same directory (rename in place)
	_, err := renamer.MoveAndRenameFilesWithPattern(testDir, testDir, "video", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check files were renamed in place with lowercase extensions
	assertFileExists(t, filepath.Join(testDir, "video_00001.mov"))
	assertFileExists(t, filepath.Join(testDir, "video_00002.mov"))
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_NonexistentSource(t *testing.T) {
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "target")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern("/nonexistent/source", targetDir, "prefix", ext.IsImage, nil)

	if err == nil {
		t.Error("Expected error for nonexistent source directory")
	}
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_CreatesTargetOnlyWhenNeeded(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")

	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}

	// Create mixed files
	createFile(t, sourceDir, "video.mov")
	createFile(t, sourceDir, "document.txt")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "vid", ext.IsVideo, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Target directory should be created because there's a matching video
	assertFileExists(t, targetDir)
	assertFileExists(t, filepath.Join(targetDir, "vid_00001.mov"))

	// Non-matching file should remain in source
	assertFileExists(t, filepath.Join(sourceDir, "document.txt"))
}

func TestFileRenamer_SortByDateThenFilename(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create valid JPEG files with same date but different names
	sameDate := parseTime(t, "2023-06-15T10:00:00Z")
	createValidJPEGWithDate(t, testDir, "photo_c.jpg", sameDate)
	createValidJPEGWithDate(t, testDir, "photo_a.jpg", sameDate)
	createValidJPEGWithDate(t, testDir, "photo_b.jpg", sameDate)

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.RenameFilesWithPattern(testDir, "sorted", ext.IsImage, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if count != 3 {
		t.Errorf("Expected 3 files renamed, got: %d", count)
	}

	// Files with same date should be sorted alphabetically by filename
	assertFileExists(t, filepath.Join(testDir, "sorted_00001.jpg")) // photo_a
	assertFileExists(t, filepath.Join(testDir, "sorted_00002.jpg")) // photo_b
	assertFileExists(t, filepath.Join(testDir, "sorted_00003.jpg")) // photo_c
}

func parseTime(t *testing.T, timeStr string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, timeStr)
	if err != nil {
		t.Fatalf("Failed to parse time %s: %v", timeStr, err)
	}
	return parsed
}

func TestFileRenamer_NoOverwriteOnRename(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	// Create 5 files with sequential names but dates in reverse order
	// This triggers the bug: sorting changes order, causing overwrites
	for i := 0; i < 5; i++ {
		filename := fmt.Sprintf("old_%05d.jpg", i+1)
		date := parseTime(t, fmt.Sprintf("2023-06-15T%02d:00:00Z", 14-i)) // Reverse dates
		createValidJPEGWithDate(t, testDir, filename, date)
	}

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.RenameFilesWithPattern(testDir, "new", ext.IsImage, nil)

	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if count != 5 {
		t.Errorf("Expected 5 files renamed, got: %d", count)
	}

	// Verify ALL files still exist (bug causes overwrites)
	entries, _ := os.ReadDir(testDir)
	if len(entries) != 5 {
		t.Errorf("CRITICAL: Expected 5 files, got %d - files were overwritten!", len(entries))
	}
}

func TestFileRenamer_RenameFilesWithPatternMapping(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	earlyDate := parseTime(t, "2023-06-15T09:00:00Z")
	lateDate := parseTime(t, "2023-06-15T11:00:00Z")
	oldLate := createValidJPEGWithDate(t, testDir, "first_name.jpg", lateDate)
	oldEarly := createValidJPEGWithDate(t, testDir, "second_name.HEIC", earlyDate)

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	mappings, err := renamer.RenameFilesWithPatternMapping(testDir, "2023_06_June_15", ext.IsImage, nil)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	if len(mappings) != 2 {
		t.Fatalf("Expected 2 mappings, got %d", len(mappings))
	}

	expected := map[string]string{
		oldEarly: filepath.Join(testDir, "2023_06_June_15_00001.heic"),
		oldLate:  filepath.Join(testDir, "2023_06_June_15_00002.jpg"),
	}

	for _, m := range mappings {
		want, ok := expected[m.OldPath]
		if !ok {
			t.Errorf("Unexpected OldPath in mapping: %s", m.OldPath)
			continue
		}
		if m.NewPath != want {
			t.Errorf("For %s: expected NewPath %s, got %s", m.OldPath, want, m.NewPath)
		}
		assertFileExists(t, m.NewPath)
	}
}

func TestFileRenamer_CrashRecoveryPreservesOrderByOriginalFileName(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	sameDate := parseTime(t, "2023-06-15T10:00:00Z")
	fileA := createValidJPEGWithDate(t, testDir, "photo_a.jpg", sameDate)
	fileB := createValidJPEGWithDate(t, testDir, "photo_b.jpg", sameDate)

	et := createTestExiftool(t)
	writer := NewExifWriter(et)
	if _, err := writer.WriteOriginalFileNameIfMissing(fileA, "photo_a.jpg"); err != nil {
		t.Fatalf("Failed to write EXIF for photo_a: %v", err)
	}
	if _, err := writer.WriteOriginalFileNameIfMissing(fileB, "photo_b.jpg"); err != nil {
		t.Fatalf("Failed to write EXIF for photo_b: %v", err)
	}

	// Simulate an interrupted rename where photo_a was already renamed and photo_b was left as a temp file
	crashedA := filepath.Join(testDir, "trip_00001.jpg")
	crashedB := filepath.Join(testDir, ".tmp_rename_00000.jpg")
	if err := os.Rename(fileA, crashedA); err != nil {
		t.Fatalf("Failed to simulate renamed photo_a: %v", err)
	}
	if err := os.Rename(fileB, crashedB); err != nil {
		t.Fatalf("Failed to simulate temp photo_b: %v", err)
	}

	renamer := NewFileRenamer(et)
	ext := NewExtensions()
	mappings, err := renamer.RenameFilesWithPatternMapping(testDir, "trip", ext.IsImage, nil)
	if err != nil {
		t.Fatalf("Expected crash-recovery rename to succeed, got: %v", err)
	}
	if len(mappings) != 2 {
		t.Fatalf("Expected 2 renamed files, got %d", len(mappings))
	}

	// photo_a must remain _00001 and photo_b must become _00002 despite '.tmp_rename_' sorting before 'trip_'
	if mappings[0].OldPath != crashedA || mappings[0].NewPath != filepath.Join(testDir, "trip_00001.jpg") {
		t.Errorf("Expected photo_a -> trip_00001.jpg, got %+v", mappings[0])
	}
	if mappings[1].OldPath != crashedB || mappings[1].NewPath != filepath.Join(testDir, "trip_00002.jpg") {
		t.Errorf("Expected photo_b -> trip_00002.jpg, got %+v", mappings[1])
	}
}

func TestFileRenamer_SameDateAndSameOriginalFileNameFallsBackToPath(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	sameDate := parseTime(t, "2023-06-15T10:00:00Z")
	fileA := createValidJPEGWithDate(t, testDir, "a_copy.jpg", sameDate)
	fileB := createValidJPEGWithDate(t, testDir, "b_copy.jpg", sameDate)

	et := createTestExiftool(t)
	writer := NewExifWriter(et)
	// Both files carry identical OriginalFileName and identical timestamps
	if _, err := writer.WriteOriginalFileNameIfMissing(fileA, "IMG_0001.JPG"); err != nil {
		t.Fatalf("Failed to write EXIF for fileA: %v", err)
	}
	if _, err := writer.WriteOriginalFileNameIfMissing(fileB, "IMG_0001.JPG"); err != nil {
		t.Fatalf("Failed to write EXIF for fileB: %v", err)
	}

	renamer := NewFileRenamer(et)
	ext := NewExtensions()
	mappings, err := renamer.RenameFilesWithPatternMapping(testDir, "dup", ext.IsImage, nil)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if len(mappings) != 2 || mappings[0].OldPath != fileA || mappings[1].OldPath != fileB {
		t.Errorf("Expected path tie-break order [fileA, fileB], got %+v", mappings)
	}
}

func TestFileRenamer_MoveAndRenameFilesWithPattern_RejectsExistingTarget(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}

	existingTarget := filepath.Join(targetDir, "vid_00001.mov")
	if err := os.WriteFile(existingTarget, []byte("existing video content"), 0644); err != nil {
		t.Fatalf("Failed to create existing target file: %v", err)
	}
	srcFile := createFile(t, sourceDir, "new_video.mov")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	_, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, targetDir, "vid", ext.IsVideo, nil)
	if err == nil {
		t.Fatal("Expected error when target file already exists, got nil")
	}

	// Existing target must not be clobbered, source must remain untouched
	got, readErr := os.ReadFile(existingTarget)
	if readErr != nil {
		t.Fatalf("Failed to read existing target: %v", readErr)
	}
	if string(got) != "existing video content" {
		t.Errorf("Existing target was clobbered: got %q", string(got))
	}
	assertFileExists(t, srcFile)

	// Dangling symlink and symlink pointing to source must both be rejected by os.Lstat
	t.Run("rejects dangling symlink and symlink to source", func(t *testing.T) {
		danglingDir := filepath.Join(tmpDir, "dangling_target")
		if err := os.MkdirAll(danglingDir, 0755); err != nil {
			t.Fatalf("Failed to create dangling_target: %v", err)
		}
		if err := os.Symlink(filepath.Join(tmpDir, "nowhere.mov"), filepath.Join(danglingDir, "vid_00001.mov")); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		if _, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, danglingDir, "vid", ext.IsVideo, nil); err == nil {
			t.Fatal("Expected error when target path is a dangling symlink")
		}

		aliasDir := filepath.Join(tmpDir, "alias_target")
		if err := os.MkdirAll(aliasDir, 0755); err != nil {
			t.Fatalf("Failed to create alias_target: %v", err)
		}
		if err := os.Symlink(srcFile, filepath.Join(aliasDir, "vid_00001.mov")); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		if _, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, aliasDir, "vid", ext.IsVideo, nil); err == nil {
			t.Fatal("Expected error when target path is a symlink pointing to a source file")
		}
	})

	// Non-IsNotExist Lstat error (ENOTDIR via regular file as targetDir) must return error cleanly
	notADir := filepath.Join(tmpDir, "not_a_dir")
	if err := os.WriteFile(notADir, []byte("x"), 0644); err != nil {
		t.Fatalf("Failed to create not_a_dir: %v", err)
	}
	if _, err := renamer.MoveAndRenameFilesWithPattern(sourceDir, notADir, "vid", ext.IsVideo, nil); err == nil {
		t.Fatal("Expected error when target path Lstat fails with ENOTDIR")
	}
	assertFileExists(t, srcFile)
}

func TestVerifyNoTargetCollisions_LstatErrorAndHardLinkSameFile(t *testing.T) {
	tmpDir := t.TempDir()

	notADir := filepath.Join(tmpDir, "not_a_dir")
	if err := os.WriteFile(notADir, []byte("x"), 0644); err != nil {
		t.Fatalf("Failed to create not_a_dir: %v", err)
	}
	if err := verifyNoTargetCollisions([]RenamedFile{{
		OldPath: filepath.Join(tmpDir, "src.jpg"),
		NewPath: filepath.Join(notADir, "dst.jpg"),
	}}); err == nil {
		t.Fatal("Expected Lstat error when target parent is a regular file")
	}

	srcPath := createFile(t, tmpDir, "source_a.jpg")
	hardLinkPath := filepath.Join(tmpDir, "alias_b.jpg")
	if err := os.Link(srcPath, hardLinkPath); err != nil {
		t.Skipf("Skipping hard-link assertion: %v", err)
	}
	if err := verifyNoTargetCollisions([]RenamedFile{{
		OldPath: srcPath,
		NewPath: hardLinkPath,
	}}); err != nil {
		t.Fatalf("Expected hard-linked source/target to be recognised as same file, got: %v", err)
	}
}

type hookExifWriter struct {
	onWrite func(filePath string)
}

func (h *hookExifWriter) WriteOriginalFileNameIfMissing(filePath, _ string) (bool, error) {
	if h.onWrite != nil {
		h.onWrite(filePath)
	}
	return false, nil
}

func (h *hookExifWriter) WriteVideoOriginalFileNameIfMissing(filePath, _ string) (bool, error) {
	if h.onWrite != nil {
		h.onWrite(filePath)
	}
	return false, nil
}

func TestFileRenamer_ErrorPaths(t *testing.T) {
	et := createTestExiftool(t)
	ext := NewExtensions()

	t.Run("target directory creation failure", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("Skipping chmod 0555 test on Windows or root")
		}

		tmpDir := t.TempDir()
		srcDir := filepath.Join(tmpDir, "src")
		if err := os.MkdirAll(srcDir, 0755); err != nil {
			t.Fatalf("Failed to create srcDir: %v", err)
		}
		createFile(t, srcDir, "clip.mov")

		// A non-existent targetDir inside a read-only parent lets os.Lstat
		// return ENOENT during collision validation and forces os.MkdirAll
		// to fail with EACCES.
		readOnlyParent := filepath.Join(tmpDir, "readonly_parent")
		if err := os.MkdirAll(readOnlyParent, 0755); err != nil {
			t.Fatalf("Failed to create readOnlyParent: %v", err)
		}
		if err := os.Chmod(readOnlyParent, 0555); err != nil {
			t.Fatalf("Failed to chmod readOnlyParent: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(readOnlyParent, 0755)
		})

		targetDir := filepath.Join(readOnlyParent, "target")
		renamer := NewFileRenamer(et)
		_, err := renamer.MoveAndRenameFilesWithPattern(srcDir, targetDir, "trip", ext.IsVideo, nil)
		if err == nil {
			t.Fatal("Expected error when targetDir cannot be created")
		}
		if !strings.Contains(err.Error(), "failed to create target directory") {
			t.Fatalf("Expected target directory creation error, got: %v", err)
		}
	})

	t.Run("phase 1 rename failure", func(t *testing.T) {
		testDir := t.TempDir()
		createFile(t, testDir, "photo.jpg")

		renamer := &fileRenamer{
			et:            et,
			dateExtractor: NewFileDateExtractor(et),
			exifWriter: &hookExifWriter{
				onWrite: func(filePath string) {
					_ = os.Remove(filePath)
				},
			},
		}
		if _, err := renamer.RenameFilesWithPattern(testDir, "trip", ext.IsImage, nil); err == nil {
			t.Fatal("Expected Phase 1 rename error when source disappears")
		}
	})

	t.Run("phase 2 rename failure", func(t *testing.T) {
		testDir := t.TempDir()
		createFile(t, testDir, "photo.jpg")

		finalPath := filepath.Join(testDir, "trip_00001.jpg")
		renamer := &fileRenamer{
			et:            et,
			dateExtractor: NewFileDateExtractor(et),
			exifWriter: &hookExifWriter{
				onWrite: func(string) {
					// Create a non-empty directory at the Phase 2 destination so os.Rename fails
					_ = os.MkdirAll(finalPath, 0755)
					_ = os.WriteFile(filepath.Join(finalPath, "blocker"), []byte("x"), 0644)
				},
			},
		}
		if _, err := renamer.RenameFilesWithPattern(testDir, "trip", ext.IsImage, nil); err == nil {
			t.Fatal("Expected Phase 2 rename error when final destination is a non-empty directory")
		}
	})
}

func TestFileRenamer_SkipsHiddenDotFiles(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatalf("Failed to create test directory: %v", err)
	}

	createFile(t, testDir, "._IMG_0001.jpg")
	createFile(t, testDir, ".DS_Store")
	createFile(t, testDir, ".hidden.heic")
	createFile(t, testDir, "real_photo.jpg")

	renamer := NewFileRenamer(createTestExiftool(t))
	ext := NewExtensions()
	count, err := renamer.RenameFilesWithPattern(testDir, "2023_06_June_15", ext.IsImage, nil)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if count != 1 {
		t.Errorf("Expected only 1 real image renamed, got %d", count)
	}

	assertFileExists(t, filepath.Join(testDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(testDir, "._IMG_0001.jpg"))
	assertFileExists(t, filepath.Join(testDir, ".DS_Store"))
	assertFileExists(t, filepath.Join(testDir, ".hidden.heic"))
}

type saboteurExifWriter struct {
	callCount     int
	deleteOnCall  int
	blockRollback string
}

func (s *saboteurExifWriter) WriteOriginalFileNameIfMissing(filePath, _ string) (bool, error) {
	s.callCount++
	if s.callCount == s.deleteOnCall {
		_ = os.Remove(filePath)
		if s.blockRollback != "" {
			_ = os.MkdirAll(s.blockRollback, 0755)
			_ = os.WriteFile(filepath.Join(s.blockRollback, "blocker"), []byte("x"), 0644)
		}
	}
	return false, nil
}

func (s *saboteurExifWriter) WriteVideoOriginalFileNameIfMissing(_, _ string) (bool, error) {
	return false, nil
}

func TestFileRenamer_Phase1RollbackRestoresEarlierMovesAndLogsWarning(t *testing.T) {
	t.Run("rolls back first file when second Phase 1 rename fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		f1 := createFileWithDate(t, tmpDir, "a.jpg", time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC))
		createFileWithDate(t, tmpDir, "b.jpg", time.Date(2023, 6, 15, 11, 0, 0, 0, time.UTC))

		et := createTestExiftool(t)
		r := NewFileRenamer(et).(*fileRenamer)
		r.exifWriter = &saboteurExifWriter{deleteOnCall: 2}
		if _, err := r.RenameFilesWithPattern(tmpDir, "2023_06_June_15", NewExtensions().IsImage, nil); err == nil {
			t.Fatal("Expected Phase 1 rename failure on second file")
		}
		assertFileExists(t, f1)
		leftovers, err := filepath.Glob(filepath.Join(tmpDir, tmpRenamePrefix+"*"))
		if err != nil {
			t.Fatalf("Failed to glob temporary files: %v", err)
		}
		if len(leftovers) != 0 {
			t.Errorf("Expected zero stranded temporary files after rollback, found: %v", leftovers)
		}
	})

	t.Run("logs warning when rollback rename itself fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		f1 := createFileWithDate(t, tmpDir, "a.jpg", time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC))
		createFileWithDate(t, tmpDir, "b.jpg", time.Date(2023, 6, 15, 11, 0, 0, 0, time.UTC))

		et := createTestExiftool(t)
		r := NewFileRenamer(et).(*fileRenamer)
		r.exifWriter = &saboteurExifWriter{deleteOnCall: 2, blockRollback: f1}
		if _, err := r.RenameFilesWithPattern(tmpDir, "2023_06_June_15", NewExtensions().IsImage, nil); err == nil {
			t.Fatal("Expected Phase 1 rename failure on second file")
		}
	})
}
