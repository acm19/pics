package pics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Helper functions

func createTestDirectory(t *testing.T, parentDir, dirName string) string {
	t.Helper()
	dirPath := filepath.Join(parentDir, dirName)
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		t.Fatalf("Failed to create directory %s: %v", dirPath, err)
	}
	return dirPath
}

func createTestImage(t *testing.T, dir, filename string) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test image"), 0644); err != nil {
		t.Fatalf("Failed to create image %s: %v", filePath, err)
	}
	return filePath
}

func createTestVideo(t *testing.T, dir, filename string) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test video"), 0644); err != nil {
		t.Fatalf("Failed to create video %s: %v", filePath, err)
	}
	return filePath
}

func assertDirExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("Expected directory to exist at %s", path)
	}
}

func assertFilesExist(t *testing.T, dir string, filenames []string) {
	t.Helper()
	for _, filename := range filenames {
		filePath := filepath.Join(dir, filename)
		if _, err := os.Stat(filePath); err != nil {
			t.Errorf("Expected file %s to exist", filename)
		}
	}
}

func TestNewDirectoryRenamer(t *testing.T) {
	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if renamer == nil {
		t.Error("Expected non-nil renamer")
	}
}

func TestDirectoryRenamer_RenameDirectory_WithImages(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a test directory with the expected format
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")

	// Create test images
	createTestImage(t, testDir, "img1.jpg")
	createTestImage(t, testDir, "img2.JPG")
	createTestImage(t, testDir, "img3.jpeg")

	// Rename directory
	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "vacation")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that directory was renamed
	newDirPath := filepath.Join(tmpDir, "2023 06 June 15 vacation")
	assertDirExists(t, newDirPath)

	// Check that images were renamed
	expectedFiles := []string{
		"2023_06_June_15_vacation_00001.jpg",
		"2023_06_June_15_vacation_00002.jpg",
		"2023_06_June_15_vacation_00003.jpeg",
	}
	assertFilesExist(t, newDirPath, expectedFiles)
}

func TestDirectoryRenamer_RenameDirectory_WithVideos(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a test directory with videos subdirectory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	videosDir := createTestDirectory(t, testDir, "videos")

	// Create test videos
	createTestVideo(t, videosDir, "vid1.mov")
	createTestVideo(t, videosDir, "vid2.MOV")

	// Rename directory
	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "trip")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that directory was renamed
	newDirPath := filepath.Join(tmpDir, "2023 06 June 15 trip")
	assertDirExists(t, newDirPath)

	// Check that videos were renamed with lowercase extensions
	newVideosDir := filepath.Join(newDirPath, "videos")
	expectedFiles := []string{
		"2023_06_June_15_trip_00001.mov",
		"2023_06_June_15_trip_00002.mov",
	}
	assertFilesExist(t, newVideosDir, expectedFiles)
}

func TestDirectoryRenamer_RenameDirectory_WithImagesAndVideos(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a test directory
	testDir := createTestDirectory(t, tmpDir, "2023 12 December 25")

	// Create test images
	createTestImage(t, testDir, "img1.jpg")
	createTestImage(t, testDir, "img2.heic")

	// Create videos subdirectory with videos
	videosDir := createTestDirectory(t, testDir, "videos")
	createTestVideo(t, videosDir, "vid1.mov")

	// Rename directory
	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "christmas")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that directory was renamed
	newDirPath := filepath.Join(tmpDir, "2023 12 December 25 christmas")
	assertDirExists(t, newDirPath)

	// Check images were renamed
	expectedImages := []string{
		"2023_12_December_25_christmas_00001.jpg",
		"2023_12_December_25_christmas_00002.heic",
	}
	assertFilesExist(t, newDirPath, expectedImages)

	// Check videos were renamed
	newVideosDir := filepath.Join(newDirPath, "videos")
	assertFilesExist(t, newVideosDir, []string{"2023_12_December_25_christmas_00001.mov"})
}

func TestDirectoryRenamer_RenameDirectory_EmptyName(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a test directory with existing name
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15 oldname")

	// Create test image
	createTestImage(t, testDir, "img1.jpg")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that directory was renamed (name removed)
	newDirPath := filepath.Join(tmpDir, "2023 06 June 15")
	if _, err := os.Stat(newDirPath); err != nil {
		t.Errorf("Expected directory to exist at %s", newDirPath)
	}

	// Check that image was renamed
	expectedFile := filepath.Join(newDirPath, "2023_06_June_15_00001.jpg")
	if _, err := os.Stat(expectedFile); err != nil {
		t.Errorf("Expected file to exist at %s", expectedFile)
	}
}

func TestDirectoryRenamer_RenameDirectory_NoChange(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a test directory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15 vacation")

	// Create test image
	createTestImage(t, testDir, "img1.jpg")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "vacation")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Directory should still exist with same name
	if _, err := os.Stat(testDir); err != nil {
		t.Errorf("Expected directory to still exist at %s", testDir)
	}

	// Image should be renamed to match the pattern
	expectedFile := filepath.Join(testDir, "2023_06_June_15_vacation_00001.jpg")
	if _, err := os.Stat(expectedFile); err != nil {
		t.Errorf("Expected file to exist at %s", expectedFile)
	}
}

func TestDirectoryRenamer_RenameDirectory_NonexistentDirectory(t *testing.T) {
	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory("/nonexistent/directory", "newname")

	if err == nil {
		t.Error("Expected error for nonexistent directory, got nil")
	}
}

func TestDirectoryRenamer_RenameDirectory_NotADirectory(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a file, not a directory
	filePath := filepath.Join(tmpDir, "notadir.txt")
	if err := os.WriteFile(filePath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(filePath, "newname")

	if err == nil {
		t.Error("Expected error for file instead of directory, got nil")
	}
}

func TestDirectoryRenamer_RenameDirectory_InvalidFormat(t *testing.T) {
	tmpDir := t.TempDir()

	// Create directory with invalid format (missing parts)
	testDir := createTestDirectory(t, tmpDir, "2023 06 June")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "newname")

	if err == nil {
		t.Error("Expected error for invalid directory name format, got nil")
	}
}

func TestDirectoryRenamer_RenameDirectory_TargetExists(t *testing.T) {
	tmpDir := t.TempDir()

	// Create source directory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")

	// Create target directory that will conflict
	createTestDirectory(t, tmpDir, "2023 06 June 15 vacation")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "vacation")

	if err == nil {
		t.Error("Expected error when target directory already exists, got nil")
	}
}

func TestDirectoryRenamer_RenameDirectory_NoFiles(t *testing.T) {
	tmpDir := t.TempDir()

	// Create empty directory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "empty")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that directory was renamed
	newDirPath := filepath.Join(tmpDir, "2023 06 June 15 empty")
	if _, err := os.Stat(newDirPath); err != nil {
		t.Errorf("Expected directory to exist at %s", newDirPath)
	}
}

func TestDirectoryRenamer_RenameDirectory_PreservesExtensionCase(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test directory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")

	// Create images with different extension cases
	createTestImage(t, testDir, "img1.JPG")
	createTestImage(t, testDir, "img2.jpeg")
	createTestImage(t, testDir, "img3.HEIC")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "test")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	newDirPath := filepath.Join(tmpDir, "2023 06 June 15 test")

	// Check that extensions are lowercased
	expectedFiles := []string{
		"2023_06_June_15_test_00001.jpg",
		"2023_06_June_15_test_00002.jpeg",
		"2023_06_June_15_test_00003.heic",
	}

	for _, filename := range expectedFiles {
		filePath := filepath.Join(newDirPath, filename)
		if _, err := os.Stat(filePath); err != nil {
			t.Errorf("Expected file %s to exist", filename)
		}
	}
}

func TestDirectoryRenamer_RenameDirectory_SortsFilesAlphabetically(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test directory
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")

	// Create images in non-alphabetical order
	createTestImage(t, testDir, "zzz.jpg")
	createTestImage(t, testDir, "aaa.jpg")
	createTestImage(t, testDir, "mmm.jpg")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	err := renamer.RenameDirectory(testDir, "sorted")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	newDirPath := filepath.Join(tmpDir, "2023 06 June 15 sorted")

	// Files should be renamed in alphabetical order
	// aaa.jpg -> _00001.jpg, mmm.jpg -> _00002.jpg, zzz.jpg -> _00003.jpg
	expectedFiles := []string{
		"2023_06_June_15_sorted_00001.jpg",
		"2023_06_June_15_sorted_00002.jpg",
		"2023_06_June_15_sorted_00003.jpg",
	}

	for _, filename := range expectedFiles {
		filePath := filepath.Join(newDirPath, filename)
		if _, err := os.Stat(filePath); err != nil {
			t.Errorf("Expected file %s to exist", filename)
		}
	}
}

func TestDirectoryRenamer_RenameDirectory_WithLiveVideosAndIndexShift(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	liveDir := createTestDirectory(t, testDir, "live_videos")
	videosDir := createTestDirectory(t, testDir, "videos")

	tEarly := time.Date(2023, 6, 15, 9, 0, 0, 0, time.UTC)
	t1 := time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2023, 6, 15, 10, 5, 0, 0, time.UTC)
	t3 := time.Date(2023, 6, 15, 10, 10, 0, 0, time.UTC)

	createFileWithDate(t, testDir, "2023_06_June_15_00001.jpg", t1)
	createFileWithDate(t, testDir, "2023_06_June_15_00002.heic", t2)
	createFileWithDate(t, liveDir, "2023_06_June_15_00002.mov", t2)
	createFileWithDate(t, testDir, "2023_06_June_15_00003.heic", t3)
	createFileWithDate(t, liveDir, "2023_06_June_15_00003.mov", t3)
	createFileWithDate(t, videosDir, "2023_06_June_15_00001.mov", t3)

	// User manually adds an earlier photo before running rename, shifting all subsequent indices
	createFileWithDate(t, testDir, "added_early.jpg", tEarly)

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, "vacation"); err != nil {
		t.Fatalf("First rename failed: %v", err)
	}

	vacationDir := filepath.Join(tmpDir, "2023 06 June 15 vacation")
	assertFilesExist(t, vacationDir, []string{
		"2023_06_June_15_vacation_00001.jpg",
		"2023_06_June_15_vacation_00002.jpg",
		"2023_06_June_15_vacation_00003.heic",
		"2023_06_June_15_vacation_00004.heic",
	})
	assertFilesExist(t, filepath.Join(vacationDir, "live_videos"), []string{
		"2023_06_June_15_vacation_00003.mov",
		"2023_06_June_15_vacation_00004.mov",
	})
	assertFileNotExists(t, filepath.Join(vacationDir, "live_videos", "2023_06_June_15_vacation_00001.mov"))
	assertFileNotExists(t, filepath.Join(vacationDir, "live_videos", "2023_06_June_15_vacation_00002.mov"))
	assertFilesExist(t, filepath.Join(vacationDir, "videos"), []string{
		"2023_06_June_15_vacation_00001.mov",
	})

	// Run a second rename on the already-renamed directory
	if err := renamer.RenameDirectory(vacationDir, "trip"); err != nil {
		t.Fatalf("Second rename failed: %v", err)
	}

	tripDir := filepath.Join(tmpDir, "2023 06 June 15 trip")
	assertFilesExist(t, tripDir, []string{
		"2023_06_June_15_trip_00003.heic",
		"2023_06_June_15_trip_00004.heic",
	})
	assertFilesExist(t, filepath.Join(tripDir, "live_videos"), []string{
		"2023_06_June_15_trip_00003.mov",
		"2023_06_June_15_trip_00004.mov",
	})
}

func TestDirectoryRenamer_RenameDirectory_OrphanedLiveVideoUntouched(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	liveDir := createTestDirectory(t, testDir, "live_videos")

	createTestImage(t, testDir, "2023_06_June_15_00001.heic")
	createTestVideo(t, liveDir, "2023_06_June_15_00001.mov")
	// Orphaned live video (matching _00002.heic was deleted by the user)
	createTestVideo(t, liveDir, "2023_06_June_15_00002.mov")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, "holiday"); err != nil {
		t.Fatalf("Expected no error when orphan does not collide, got: %v", err)
	}

	newDir := filepath.Join(tmpDir, "2023 06 June 15 holiday")
	assertFilesExist(t, newDir, []string{"2023_06_June_15_holiday_00001.heic"})
	assertFilesExist(t, filepath.Join(newDir, "live_videos"), []string{
		"2023_06_June_15_holiday_00001.mov",
		"2023_06_June_15_00002.mov", // Orphan left untouched
	})
}

func TestDirectoryRenamer_RenameDirectory_OrphanedLiveVideoCollisionReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	liveDir := createTestDirectory(t, testDir, "live_videos")

	// _00001.heic was deleted leaving _00001.mov as an orphan, while _00002.heic + _00002.mov remain.
	// Renaming with empty name renumbers _00002.heic -> _00001.heic, whose live video target collides with the orphan.
	createTestVideo(t, liveDir, "2023_06_June_15_00001.mov")
	createTestImage(t, testDir, "2023_06_June_15_00002.heic")
	createTestVideo(t, liveDir, "2023_06_June_15_00002.mov")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, ""); err == nil {
		t.Fatal("Expected error when renamed live video would collide with untouched orphan")
	}

	// Both files in live_videos/ must still exist (orphan was not overwritten)
	assertFilesExist(t, liveDir, []string{
		"2023_06_June_15_00001.mov",
		"2023_06_June_15_00002.mov",
	})
}

func TestDirectoryRenamer_RenameDirectory_NormalisesWhitespace(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	createTestImage(t, testDir, "img1.jpg")

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, "  summer \t  trip  "); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	newDir := filepath.Join(tmpDir, "2023 06 June 15 summer trip")
	assertDirExists(t, newDir)
	assertFilesExist(t, newDir, []string{"2023_06_June_15_summer_trip_00001.jpg"})

	// Whitespace-only name removes suffix cleanly
	if err := renamer.RenameDirectory(newDir, "   \t "); err != nil {
		t.Fatalf("Expected no error for whitespace-only name, got: %v", err)
	}
	strippedDir := filepath.Join(tmpDir, "2023 06 June 15")
	assertDirExists(t, strippedDir)
	assertFilesExist(t, strippedDir, []string{"2023_06_June_15_00001.jpg"})
}

func TestDirectoryRenamer_RenameDirectory_RejectsInvalidNewNamesBeforeMutation(t *testing.T) {
	invalidNames := []string{
		"a/b",
		`a\b`,
		"bad\x00name",
		".",
		"..",
		"   .   ",
		"  ..  ",
		"/escape",
	}

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	for _, badName := range invalidNames {
		tmpDir := t.TempDir()
		testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
		origImg := createTestImage(t, testDir, "original.jpg")

		if err := renamer.RenameDirectory(testDir, badName); err == nil {
			t.Errorf("Expected error for invalid newName %q, got nil", badName)
		}

		// Original directory and image must remain completely untouched
		assertDirExists(t, testDir)
		assertFileExists(t, origImg)
	}
}

func TestDirectoryRenamer_RenameDirectory_TargetStatError(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	origImg := createTestImage(t, testDir, "original.jpg")

	loopTarget := filepath.Join(tmpDir, "2023 06 June 15 holiday")
	if err := os.Symlink(loopTarget, loopTarget); err != nil {
		t.Fatalf("Failed to create symlink loop: %v", err)
	}

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, "holiday"); err == nil {
		t.Fatal("Expected error when target path stat fails with ELOOP")
	}

	assertDirExists(t, testDir)
	assertFileExists(t, origImg)
}

func TestDirectoryRenamer_RenameVideos_PropagatesStatError(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	createTestImage(t, testDir, "img1.jpg")

	// Symlink loop at videos/ causes os.Stat to return ELOOP (not IsNotExist)
	loopVideos := filepath.Join(testDir, "videos")
	if err := os.Symlink(loopVideos, loopVideos); err != nil {
		t.Fatalf("Failed to create videos symlink loop: %v", err)
	}

	renamer := NewDirectoryRenamer(createTestExiftool(t))
	if err := renamer.RenameDirectory(testDir, "trip"); err == nil {
		t.Fatal("Expected error when videos stat fails with non-IsNotExist error")
	}

	// Regular file named "videos" (not a directory) should still be ignored cleanly
	tmpDir2 := t.TempDir()
	testDir2 := createTestDirectory(t, tmpDir2, "2023 06 June 15")
	createTestImage(t, testDir2, "videos")
	if err := renamer.RenameDirectory(testDir2, "trip"); err != nil {
		t.Fatalf("Expected no error when videos path is a regular file, got: %v", err)
	}
	assertDirExists(t, filepath.Join(tmpDir2, "2023 06 June 15 trip"))
}

func TestDirectoryRenamer_RenameDirectory_CrashRecoveryWithMetadata(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := createTestDirectory(t, tmpDir, "2023 06 June 15")
	liveDir := createTestDirectory(t, testDir, "live_videos")

	et := createTestExiftool(t)
	writer := NewExifWriter(et)

	// Simulate an interrupted rename: HEIC still has original stem IMG_0005.HEIC while MOV was
	// left as a temp/stale filename inside live_videos/ with OriginalFileName=IMG_0005.MOV.
	t1 := time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2023, 6, 15, 10, 5, 0, 0, time.UTC)
	createFileWithDate(t, testDir, "2023_06_June_15_vacation_00001.jpg", t1)
	createFileWithDate(t, testDir, "IMG_0005.HEIC", t2)
	movPath := createValidMOV(t, liveDir, "IMG_0005.MOV")
	if _, err := writer.WriteVideoOriginalFileNameIfMissing(movPath, "IMG_0005.MOV"); err != nil {
		t.Fatalf("Failed to write OriginalFileName on MOV: %v", err)
	}
	staleMov := filepath.Join(liveDir, "2023_06_June_15_00002.mov")
	if err := os.Rename(movPath, staleMov); err != nil {
		t.Fatalf("Failed to simulate stale live video filename: %v", err)
	}

	renamer := NewDirectoryRenamer(et)
	if err := renamer.RenameDirectory(testDir, "vacation"); err != nil {
		t.Fatalf("Crash-recovery rename failed: %v", err)
	}

	newDir := filepath.Join(tmpDir, "2023 06 June 15 vacation")
	assertFilesExist(t, newDir, []string{
		"2023_06_June_15_vacation_00001.jpg",
		"2023_06_June_15_vacation_00002.heic",
	})
	assertFilesExist(t, filepath.Join(newDir, "live_videos"), []string{
		"2023_06_June_15_vacation_00002.mov",
	})
	assertFileNotExists(t, filepath.Join(newDir, "live_videos", "2023_06_June_15_00002.mov"))
}
