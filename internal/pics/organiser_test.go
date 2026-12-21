package pics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Helper functions

func createDirs(t *testing.T, tmpDir string) (string, string) {
	t.Helper()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}
	return sourceDir, targetDir
}

func createFileWithDate(t *testing.T, dir, filename string, modTime time.Time) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create file %s: %v", filename, err)
	}
	if err := os.Chtimes(filePath, modTime, modTime); err != nil {
		t.Fatalf("Failed to set file times: %v", err)
	}
	return filePath
}

func createDateDir(t *testing.T, parentDir, dateName string) string {
	t.Helper()
	dirPath := filepath.Join(parentDir, dateName)
	if err := os.MkdirAll(dirPath, 0755); err != nil {
		t.Fatalf("Failed to create date directory: %v", err)
	}
	return dirPath
}

func createFile(t *testing.T, dir, filename string) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create file %s: %v", filename, err)
	}
	return filePath
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("Expected file to exist at %s", path)
	}
}

func assertFileNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Expected file to not exist at %s", path)
	}
}

func TestFileOrganiser_OrganiseByDate(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)

	// Create test files with specific modification times
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	file1 := createFileWithDate(t, sourceDir, "image1.jpg", testDate)
	file2 := createFileWithDate(t, sourceDir, "image2.jpeg", testDate)

	// Organise files by date
	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseByDate(sourceDir, targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that files were moved to date-based directory
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertFileExists(t, expectedDir)
	assertFileExists(t, filepath.Join(expectedDir, "image1.jpg"))
	assertFileExists(t, filepath.Join(expectedDir, "image2.jpeg"))

	// Check files were removed from source
	assertFileNotExists(t, file1)
	assertFileNotExists(t, file2)
}

func TestFileOrganiser_OrganiseByDate_MultipleDates(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)

	// Create files with different dates
	date1 := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	date2 := time.Date(2023, 7, 20, 14, 0, 0, 0, time.UTC)

	createFileWithDate(t, sourceDir, "june.jpg", date1)
	createFileWithDate(t, sourceDir, "july.jpg", date2)

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseByDate(sourceDir, targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check both date directories were created
	assertFileExists(t, filepath.Join(targetDir, "2023 06 June 15", "june.jpg"))
	assertFileExists(t, filepath.Join(targetDir, "2023 07 July 20", "july.jpg"))
}

func TestFileOrganiser_OrganiseByDate_SkipsDirectories(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)

	// Create a subdirectory in source
	subDir := filepath.Join(sourceDir, "subdir")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("Failed to create subdirectory: %v", err)
	}

	// Create a file in source root
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createFileWithDate(t, sourceDir, "image1.jpg", testDate)

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseByDate(sourceDir, targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check file was moved
	assertFileExists(t, filepath.Join(targetDir, "2023 06 June 15", "image1.jpg"))

	// Check subdirectory still exists in source
	assertFileExists(t, subDir)
}

func TestFileOrganiser_OrganiseByDate_NonexistentSource(t *testing.T) {
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "target")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseByDate("/nonexistent/source", targetDir, nil)

	if err == nil {
		t.Error("Expected error for nonexistent source directory")
	}
}

func TestFileOrganiser_OrganiseVideosAndRenameImages(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create test images and videos
	createFile(t, dateDir, "img1.jpg")
	createFile(t, dateDir, "img2.heic")
	createFile(t, dateDir, "vid1.mov")
	createFile(t, dateDir, "vid2.MOV")

	// Organise videos and rename images
	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check images were renamed
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.heic"))

	// Check videos were moved to subdirectory and renamed with lowercase extensions
	videosDir := filepath.Join(dateDir, "videos")
	assertFileExists(t, videosDir)
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00002.mov"))

	// Check videos were removed from root
	assertFileNotExists(t, filepath.Join(dateDir, "vid1.mov"))
	assertFileNotExists(t, filepath.Join(dateDir, "vid2.MOV"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_OnlyImages(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create only images
	createFile(t, dateDir, "img1.jpg")
	createFile(t, dateDir, "img2.jpeg")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check images were renamed
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.jpeg"))

	// Check videos subdirectory was not created
	assertFileNotExists(t, filepath.Join(dateDir, "videos"))
	// Check live_videos subdirectory was not created
	assertFileNotExists(t, filepath.Join(dateDir, "live_videos"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_OnlyVideos(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create only videos
	createFile(t, dateDir, "vid1.mov")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check videos subdirectory was created
	videosDir := filepath.Join(dateDir, "videos")
	assertFileExists(t, videosDir)
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_EmptyDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)

	// Create an empty date-based directory
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Directory should still exist
	assertFileExists(t, dateDir)
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_InvalidDirectoryFormat(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)

	// Create a directory with invalid format
	invalidDir := createDateDir(t, targetDir, "invalid format")

	// Create a file in the invalid directory
	createFile(t, invalidDir, "img.jpg")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err == nil {
		t.Error("Expected error for invalid directory format")
	}
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_SkipsFiles(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create a file directly in target (should be skipped)
	createFile(t, targetDir, "random.txt")

	// Create an image in the date directory
	createFile(t, dateDir, "img1.jpg")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check image was renamed
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))

	// Check random file still exists and was not processed
	assertFileExists(t, filepath.Join(targetDir, "random.txt"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_NonexistentTarget(t *testing.T) {
	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages("/nonexistent/target", nil)

	if err == nil {
		t.Error("Expected error for nonexistent target directory")
	}
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_NormalisesExtensions(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create images with different extension cases
	createFile(t, dateDir, "img1.JPG")
	createFile(t, dateDir, "img2.HEIC")

	// Create video with uppercase extension
	createFile(t, dateDir, "vid1.MOV")

	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check images have lowercase extensions
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.heic"))

	// Check video also has lowercase extension
	videosDir := filepath.Join(dateDir, "videos")
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_MP4Videos(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Create test images and MP4 videos
	createFile(t, dateDir, "img1.jpg")
	createFile(t, dateDir, "vid1.mp4")
	createFile(t, dateDir, "vid2.MP4")

	// Organise videos and rename images
	organiser := NewFileOrganiser(createTestExiftool(t))
	err := organiser.OrganiseVideosAndRenameImages(targetDir, nil)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check image was renamed
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))

	// Check MP4 videos were moved to subdirectory and renamed with lowercase extensions
	videosDir := filepath.Join(dateDir, "videos")
	assertFileExists(t, videosDir)
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mp4"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00002.mp4"))

	// Check videos were removed from root
	assertFileNotExists(t, filepath.Join(dateDir, "vid1.mp4"))
	assertFileNotExists(t, filepath.Join(dateDir, "vid2.MP4"))
}

func TestFileOrganiser_OrganiseByDate_LiveVideoUsesHEICDate(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)

	heicDate := time.Date(2023, 6, 15, 23, 59, 59, 0, time.Local)
	nextDay := time.Date(2023, 6, 16, 0, 0, 2, 0, time.Local)

	createFileWithDate(t, sourceDir, "IMG_0001.HEIC", heicDate)
	createFileWithDate(t, sourceDir, "IMG_0001.MOV", nextDay)
	createFileWithDate(t, sourceDir, "VID_9999.MOV", nextDay)

	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseByDate(sourceDir, targetDir, nil); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	// Live MOV must follow its paired HEIC into June 15 despite June 16 timestamp
	june15 := filepath.Join(targetDir, "2023 06 June 15")
	assertFileExists(t, filepath.Join(june15, "IMG_0001.HEIC"))
	assertFileExists(t, filepath.Join(june15, "IMG_0001.MOV"))

	// Unpaired normal MOV must stay in its own June 16 date directory
	june16 := filepath.Join(targetDir, "2023 06 June 16")
	assertFileExists(t, filepath.Join(june16, "VID_9999.MOV"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_SeparatesLiveVideos(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")

	t1 := time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2023, 6, 15, 10, 5, 0, 0, time.UTC)
	t3 := time.Date(2023, 6, 15, 10, 10, 0, 0, time.UTC)
	t4 := time.Date(2023, 6, 15, 10, 15, 0, 0, time.UTC)
	t5 := time.Date(2023, 6, 15, 10, 20, 0, 0, time.UTC)
	t6 := time.Date(2023, 6, 15, 10, 25, 0, 0, time.UTC)

	createFileWithDate(t, dateDir, "img1.jpg", t1)
	createFileWithDate(t, dateDir, "img2.heic", t2)
	createFileWithDate(t, dateDir, "img2.mov", t2)
	createFileWithDate(t, dateDir, "img3.heic", t3) // HEIC without live video
	createFileWithDate(t, dateDir, "img4.HEIC", t4)
	createFileWithDate(t, dateDir, "img4.MOV", t4)
	createFileWithDate(t, dateDir, "normal1.mov", t5)
	createFileWithDate(t, dateDir, "normal2.mp4", t6)

	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseVideosAndRenameImages(targetDir, nil); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	// Root images numbered 1..4
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.heic"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00003.heic"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00004.heic"))

	// Live videos match their HEIC indices (_00002 and _00004, NOT _00001 and _00002)
	liveDir := filepath.Join(dateDir, "live_videos")
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00002.mov"))
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00004.mov"))
	assertFileNotExists(t, filepath.Join(liveDir, "2023_06_June_15_00001.mov"))
	assertFileNotExists(t, filepath.Join(liveDir, "2023_06_June_15_00003.mov"))

	// Normal videos go into videos/ numbered 1..2
	videosDir := filepath.Join(dateDir, "videos")
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00002.mp4"))
	assertFileNotExists(t, filepath.Join(videosDir, "2023_06_June_15_00003.mov"))
}

func TestFileOrganiser_OrganiseVideosAndRenameImages_IncrementalPreservesExistingLiveVideos(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")
	liveDir := createDateDir(t, dateDir, "live_videos")
	videosDir := createDateDir(t, dateDir, "videos")

	tEarly := time.Date(2023, 6, 15, 9, 0, 0, 0, time.UTC)
	tExistingHEIC := time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC)
	tNewLive := time.Date(2023, 6, 15, 11, 0, 0, 0, time.UTC)
	tNewVid := time.Date(2023, 6, 15, 11, 30, 0, 0, time.UTC)
	tExistingVid := time.Date(2023, 6, 15, 12, 0, 0, 0, time.UTC)

	// Previously organised files
	createFileWithDate(t, dateDir, "2023_06_June_15_00001.heic", tExistingHEIC)
	createFileWithDate(t, liveDir, "2023_06_June_15_00001.mov", tExistingHEIC)
	createFileWithDate(t, videosDir, "2023_06_June_15_00001.mov", tExistingVid)

	// Newly arrived files from an incremental parse
	createFileWithDate(t, dateDir, "root-early.jpg", tEarly)
	createFileWithDate(t, dateDir, "root-new_live.heic", tNewLive)
	createFileWithDate(t, dateDir, "root-new_live.mov", tNewLive)
	createFileWithDate(t, dateDir, "root-new_vid.mov", tNewVid)

	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseVideosAndRenameImages(targetDir, nil); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	// Early photo becomes _00001, existing HEIC shifts to _00002, new live HEIC becomes _00003
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.heic"))
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00003.heic"))

	// Both existing and new live videos match their final HEIC indices
	assertFileNotExists(t, filepath.Join(liveDir, "2023_06_June_15_00001.mov"))
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00002.mov"))
	assertFileExists(t, filepath.Join(liveDir, "2023_06_June_15_00003.mov"))

	// Existing and new normal videos both preserved without overwrite
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00002.mov"))
}

func TestFileOrganiser_UniquePathInDir_AndIncrementalNoNewVideos(t *testing.T) {
	tmpDir := t.TempDir()

	// Test uniquePathInDir disambiguation across multiple existing collisions
	createFile(t, tmpDir, "clip.mov")
	createFile(t, tmpDir, "clip_1.mov")
	got, err := uniquePathInDir(tmpDir, "clip.mov")
	if err != nil {
		t.Fatalf("Expected no error from uniquePathInDir, got: %v", err)
	}
	want := filepath.Join(tmpDir, "clip_2.mov")
	if got != want {
		t.Errorf("Expected %s, got %s", want, got)
	}

	// Non-IsNotExist stat error (e.g. ENOTDIR when parent is a file, or ELOOP on suffixed candidate)
	notADir := createFile(t, tmpDir, "not_a_dir")
	if _, err := uniquePathInDir(notADir, "clip.mov"); err == nil {
		t.Error("Expected error from uniquePathInDir when parent path is a file")
	}
	loopCandidate := filepath.Join(tmpDir, "clip_2.mov")
	if err := os.Symlink(loopCandidate, loopCandidate); err != nil {
		t.Fatalf("Failed to create symlink loop: %v", err)
	}
	if _, err := uniquePathInDir(tmpDir, "clip.mov"); err == nil {
		t.Error("Expected error from uniquePathInDir when suffixed candidate stat fails with ELOOP")
	}

	// Non-IsNotExist stat error on videos/ directory in organiseVideos
	organiser := NewFileOrganiser(createTestExiftool(t))
	_, loopTarget := createDirs(t, t.TempDir())
	loopDateDir := createDateDir(t, loopTarget, "2023 06 June 15")
	loopVideos := filepath.Join(loopDateDir, "videos")
	if err := os.Symlink(loopVideos, loopVideos); err != nil {
		t.Fatalf("Failed to create videos symlink loop: %v", err)
	}
	if err := organiser.OrganiseVideosAndRenameImages(loopTarget, nil); err == nil {
		t.Error("Expected error when stat on videos/ fails with ELOOP")
	}

	// Non-IsNotExist stat error inside existing videos/ during incremental uniquePathInDir resolution
	_, incTarget := createDirs(t, t.TempDir())
	incDateDir := createDateDir(t, incTarget, "2023 06 June 15")
	incVideos := createDateDir(t, incDateDir, "videos")
	createFile(t, incDateDir, "dup.mov")
	loopDup := filepath.Join(incVideos, "dup.mov")
	if err := os.Symlink(loopDup, loopDup); err != nil {
		t.Fatalf("Failed to create dup symlink loop: %v", err)
	}
	if err := organiser.OrganiseVideosAndRenameImages(incTarget, nil); err == nil {
		t.Error("Expected error when uniquePathInDir fails inside existing videos/")
	}

	// Test incremental OrganiseVideosAndRenameImages when videos/ exists with no new normal videos
	_, targetDir := createDirs(t, t.TempDir())
	dateDir := createDateDir(t, targetDir, "2023 06 June 15")
	videosDir := createDateDir(t, dateDir, "videos")
	createFile(t, videosDir, "2023_06_June_15_00001.mov")
	createFile(t, dateDir, "img1.jpg")
	// Also include an empty 0-byte file in OrganiseByDate
	sourceDir, targetDir2 := createDirs(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(sourceDir, "corrupt.heic"), []byte{}, 0644); err != nil {
		t.Fatalf("Failed to create corrupt file: %v", err)
	}
	createFileWithDate(t, sourceDir, "ok.jpg", time.Date(2023, 6, 15, 12, 0, 0, 0, time.Local))

	if err := organiser.OrganiseVideosAndRenameImages(targetDir, nil); err != nil {
		t.Fatalf("Expected no error when videos/ has no new videos, got: %v", err)
	}
	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))

	if err := organiser.OrganiseByDate(sourceDir, targetDir2, nil); err != nil {
		t.Fatalf("Expected OrganiseByDate to skip 0-byte file cleanly, got: %v", err)
	}
	assertFileExists(t, filepath.Join(targetDir2, "2023 06 June 15", "ok.jpg"))
	assertFileNotExists(t, filepath.Join(targetDir2, "2023 06 June 15", "corrupt.heic"))
}
