package pics

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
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

	// Non-IsNotExist Lstat error (ENOTDIR when parent is a file)
	notADir := createFile(t, tmpDir, "not_a_dir")
	if _, err := uniquePathInDir(notADir, "clip.mov"); err == nil {
		t.Error("Expected error from uniquePathInDir when parent path is a file")
	}
	// Symlink loop at suffixed candidate is treated as occupied by os.Lstat, advancing to _3
	t.Run("symlink loop candidate treated as occupied", func(t *testing.T) {
		loopCandidate := filepath.Join(tmpDir, "clip_2.mov")
		if err := os.Symlink(loopCandidate, loopCandidate); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		gotNext, err := uniquePathInDir(tmpDir, "clip.mov")
		if err != nil {
			t.Fatalf("Expected uniquePathInDir to skip occupied symlink loop, got: %v", err)
		}
		if wantNext := filepath.Join(tmpDir, "clip_3.mov"); gotNext != wantNext {
			t.Errorf("Expected %s, got %s", wantNext, gotNext)
		}
	})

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

	// Non-IsNotExist Lstat error inside existing videos/ during incremental uniquePathInDir resolution
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		_, incTarget := createDirs(t, t.TempDir())
		incDateDir := createDateDir(t, incTarget, "2023 06 June 15")
		incVideos := createDateDir(t, incDateDir, "videos")
		createFile(t, incDateDir, "dup.mov")
		if err := os.Chmod(incVideos, 0000); err != nil {
			t.Fatalf("Failed to chmod incVideos: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(incVideos, 0755) })
		if err := organiser.OrganiseVideosAndRenameImages(incTarget, nil); err == nil {
			t.Error("Expected error when uniquePathInDir fails with EACCES inside existing videos/")
		}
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

func TestFileOrganiser_OrganiseVideosAndRenameImages_HiddenDirsAndNamedDateDirs(t *testing.T) {
	tmpDir := t.TempDir()
	_, targetDir := createDirs(t, tmpDir)

	// Hidden dot directory must be skipped cleanly
	hiddenDir := createDateDir(t, targetDir, ".Spotlight-V100")
	createFile(t, hiddenDir, "ignored.jpg")

	// Named date directory with more than 4 parts must be accepted with full baseName preserved
	namedDir := createDateDir(t, targetDir, "2023 06 June 15 summer trip")
	createFile(t, namedDir, "img1.jpg")
	createFile(t, namedDir, "vid1.mov")

	progressChan := make(chan ProgressEvent, 10)
	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseVideosAndRenameImages(targetDir, progressChan); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	close(progressChan)

	var progressEvents []ProgressEvent
	for ev := range progressChan {
		progressEvents = append(progressEvents, ev)
	}
	if len(progressEvents) == 0 {
		t.Fatal("Expected at least one progress event from OrganiseVideosAndRenameImages")
	}
	for _, ev := range progressEvents {
		if ev.Total != 1 {
			t.Errorf("Expected progress Total == 1 (excluding hidden .Spotlight-V100), got %d", ev.Total)
		}
	}

	// Hidden dir untouched
	assertFileExists(t, filepath.Join(hiddenDir, "ignored.jpg"))

	// Named date directory preserves full joined baseName
	assertFileExists(t, filepath.Join(namedDir, "2023_06_June_15_summer_trip_00001.jpg"))
	assertFileExists(t, filepath.Join(namedDir, "videos", "2023_06_June_15_summer_trip_00001.mov"))

	// Invalid 4-token date directories must be rejected
	invalidNames := []string{
		"not a valid date",
		"2023 06 July 15",
		"2023 02 February 30",
	}
	for _, bad := range invalidNames {
		_, badTarget := createDirs(t, t.TempDir())
		createDateDir(t, badTarget, bad)
		if err := organiser.OrganiseVideosAndRenameImages(badTarget, nil); err == nil {
			t.Errorf("Expected error for invalid date directory %q, got nil", bad)
		}
	}
}

func TestFileOrganiser_MoveFile_CrossDeviceFallback(t *testing.T) {
	tmpDir := t.TempDir()
	modTime := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	// 1. Successful EXDEV fallback copies atomically preserving mtime/perms and removes source
	src := createFileWithDate(t, tmpDir, "cross_src.jpg", modTime)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(src, 0640); err != nil {
			t.Fatalf("Failed to chmod src: %v", err)
		}
	}
	dst := filepath.Join(tmpDir, "cross_dst.jpg")

	origRename := renameFile
	origRemove := removeFile
	t.Cleanup(func() {
		renameFile = origRename
		removeFile = origRemove
	})
	renameFile = func(oldpath, newpath string) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
	}

	if err := moveFile(src, dst); err != nil {
		t.Fatalf("Expected EXDEV fallback to succeed, got: %v", err)
	}
	assertFileNotExists(t, src)
	assertFileExists(t, dst)
	dstInfo, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("Failed to stat moved file: %v", err)
	}
	assertTimeEqual(t, modTime, dstInfo.ModTime())
	if runtime.GOOS != "windows" && dstInfo.Mode().Perm() != 0640 {
		t.Errorf("Expected preserved mode 0640, got %o", dstInfo.Mode().Perm())
	}

	// 2. EXDEV fallback propagates copy error when destination directory does not exist
	src2 := createFileWithDate(t, tmpDir, "cross_src2.jpg", modTime)
	if err := moveFile(src2, filepath.Join(tmpDir, "missing_dir", "dst.jpg")); err == nil {
		t.Error("Expected error when EXDEV copy fails")
	}
	assertFileExists(t, src2)

	// 3. EXDEV fallback does not clobber existing destination and cleans up temp file if rename fails
	existingDirDst := filepath.Join(tmpDir, "occupied_dir")
	if err := os.MkdirAll(existingDirDst, 0755); err != nil {
		t.Fatalf("Failed to create occupied_dir: %v", err)
	}
	sentinel := createFileWithDate(t, existingDirDst, "keep.txt", modTime)
	if err := moveFile(src2, existingDirDst); err == nil {
		t.Error("Expected error when atomic rename onto directory fails")
	}
	assertFileExists(t, src2)
	assertFileExists(t, sentinel)
	leftovers, _ := filepath.Glob(filepath.Join(tmpDir, ".pics-move-*"))
	if len(leftovers) != 0 {
		t.Errorf("Expected temp files to be cleaned up on failure, found: %v", leftovers)
	}

	// 4. EXDEV fallback propagates stat error when source does not exist
	if err := moveFile(filepath.Join(tmpDir, "missing_src.jpg"), filepath.Join(tmpDir, "out_missing.jpg")); err == nil {
		t.Error("Expected error when source does not exist during EXDEV fallback")
	}

	// 5. EXDEV fallback propagates remove error cleanly on all platforms
	removeFile = func(string) error {
		return errors.New("simulated remove failure")
	}
	src3 := createFileWithDate(t, tmpDir, "cross_src3.jpg", modTime)
	if err := moveFile(src3, filepath.Join(tmpDir, "copied_dst.jpg")); err == nil {
		t.Error("Expected error when removing source file fails")
	}
	removeFile = origRemove

	// 6. Non-EXDEV rename error is returned directly
	renameFile = origRename
	if err := moveFile(filepath.Join(tmpDir, "does_not_exist.jpg"), filepath.Join(tmpDir, "out.jpg")); err == nil {
		t.Error("Expected non-EXDEV error for nonexistent source")
	}
}


func TestMoveFile_EXDEVAdditionalErrorPathsAndOrganiserPropagation(t *testing.T) {
	tmpDir := t.TempDir()
	modTime := time.Date(2023, 6, 15, 10, 0, 0, 0, time.Local)

	origRename := renameFile
	t.Cleanup(func() { renameFile = origRename })

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadable := createFileWithDate(t, tmpDir, "unreadable.jpg", modTime)
		if err := os.Chmod(unreadable, 0000); err != nil {
			t.Fatalf("Failed to chmod unreadable file: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0644) })
		renameFile = func(oldpath, newpath string) error {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		if err := moveFile(unreadable, filepath.Join(tmpDir, "unreadable_dst.jpg")); err == nil {
			t.Error("Expected EXDEV fallback error when source file cannot be opened")
		}
	}

	if runtime.GOOS != "windows" {
		srcDirAsFile := filepath.Join(tmpDir, "dir_as_src")
		if err := os.MkdirAll(srcDirAsFile, 0755); err != nil {
			t.Fatalf("Failed to create dir_as_src: %v", err)
		}
		renameFile = func(oldpath, newpath string) error {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		if err := moveFile(srcDirAsFile, filepath.Join(tmpDir, "dir_dst.jpg")); err == nil {
			t.Error("Expected EXDEV fallback error when copying from a directory")
		}
	}

	organiser := NewFileOrganiser(createTestExiftool(t))
	srcDir, tgtDir := createDirs(t, t.TempDir())
	createFileWithDate(t, srcDir, "photo.jpg", modTime)
	renameFile = func(oldpath, newpath string) error {
		return os.ErrPermission
	}
	if err := organiser.OrganiseByDate(srcDir, tgtDir, nil); err == nil {
		t.Error("Expected OrganiseByDate to propagate moveFile error")
	}

	_, vidTarget := createDirs(t, t.TempDir())
	dateDir := createDateDir(t, vidTarget, "2023 06 June 15")
	createDateDir(t, dateDir, "videos")
	createFile(t, dateDir, "clip.mov")
	renameFile = func(oldpath, newpath string) error {
		return os.ErrPermission
	}
	if err := organiser.OrganiseVideosAndRenameImages(vidTarget, nil); err == nil {
		t.Error("Expected OrganiseVideosAndRenameImages to propagate moveFile error")
	}
}

func TestMoveFile_EXDEVChtimesError(t *testing.T) {
	tmpDir := t.TempDir()
	modTime := time.Date(2023, 6, 15, 10, 0, 0, 0, time.Local)
	src := createFileWithDate(t, tmpDir, "chtimes_src.jpg", modTime)

	origRename := renameFile
	origChtimes := chtimesFile
	t.Cleanup(func() {
		renameFile = origRename
		chtimesFile = origChtimes
	})
	renameFile = func(oldpath, newpath string) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
	}
	chtimesFile = func(string, time.Time, time.Time) error {
		return errors.New("simulated chtimes failure")
	}

	if err := moveFile(src, filepath.Join(tmpDir, "chtimes_dst.jpg")); err == nil {
		t.Fatal("Expected error when preserving timestamps fails during EXDEV fallback")
	}
	assertFileExists(t, src)
}

func TestFileOrganiser_SkipsHiddenDotFiles(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	// Hidden AppleDouble / OS files in source must be skipped during OrganiseByDate
	createFileWithDate(t, sourceDir, "._IMG_0001.jpg", testDate)
	createFileWithDate(t, sourceDir, ".DS_Store", testDate)
	createFileWithDate(t, sourceDir, "IMG_0001.jpg", testDate)

	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseByDate(sourceDir, targetDir, nil); err != nil {
		t.Fatalf("OrganiseByDate failed: %v", err)
	}

	dateDir := filepath.Join(targetDir, "2023 06 June 15")
	assertFileExists(t, filepath.Join(dateDir, "IMG_0001.jpg"))
	assertFileNotExists(t, filepath.Join(dateDir, "._IMG_0001.jpg"))
	assertFileNotExists(t, filepath.Join(dateDir, ".DS_Store"))

	// Hidden video dot file inside date dir must be skipped by OrganiseVideosAndRenameImages
	createFileWithDate(t, dateDir, "._CLIP_0001.mov", testDate)
	if err := organiser.OrganiseVideosAndRenameImages(targetDir, nil); err != nil {
		t.Fatalf("OrganiseVideosAndRenameImages failed: %v", err)
	}

	assertFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertFileExists(t, filepath.Join(dateDir, "._CLIP_0001.mov"))
	assertFileNotExists(t, filepath.Join(dateDir, "videos"))

	// Incremental path when videos/ already exists must also skip hidden dot video files
	videosDir := createDateDir(t, dateDir, "videos")
	createFileWithDate(t, dateDir, "CLIP_0002.mov", testDate)
	if err := organiser.OrganiseVideosAndRenameImages(targetDir, nil); err != nil {
		t.Fatalf("Incremental OrganiseVideosAndRenameImages failed: %v", err)
	}
	assertFileExists(t, filepath.Join(dateDir, "._CLIP_0001.mov"))
	assertFileNotExists(t, filepath.Join(videosDir, "._CLIP_0001.mov"))
	assertFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
}

func TestFileOrganiser_OrganiseByDate_CollisionResolution(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createDirs(t, tmpDir)
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.Local)
	destDir := createDateDir(t, targetDir, "2023 06 June 15")

	// Pre-existing files in target date dir that must NOT be overwritten
	if err := os.WriteFile(filepath.Join(destDir, "photo.jpg"), []byte("existing-photo"), 0644); err != nil {
		t.Fatalf("Failed to write existing photo: %v", err)
	}
	// Pre-existing HEIC only (no MOV) to verify paired HEIC+MOV both receive _1 suffix together
	if err := os.WriteFile(filepath.Join(destDir, "IMG_0001.HEIC"), []byte("existing-heic"), 0644); err != nil {
		t.Fatalf("Failed to write existing heic: %v", err)
	}
	// Pre-existing MOV for a case-different pair where MOV sorts before HEIC ('I' < 'i')
	if err := os.WriteFile(filepath.Join(destDir, "IMG_0002.MOV"), []byte("existing-mov"), 0644); err != nil {
		t.Fatalf("Failed to write existing mov: %v", err)
	}

	// Incoming files (lowercase img_0001.MOV sorts after IMG_0001_1.mov so reservedPaths is exercised directly before img_0001.MOV is moved)
	createFileWithDate(t, sourceDir, "photo.jpg", testDate)
	createFileWithDate(t, sourceDir, "IMG_0001.HEIC", testDate)
	createFileWithDate(t, sourceDir, "img_0001.MOV", testDate)
	// Incoming unpaired file with differing case (.mov vs reserved .MOV) must not collide on case-insensitive FS
	createFileWithDate(t, sourceDir, "IMG_0001_1.mov", testDate)
	// Pair where MOV ('I') sorts alphabetically before HEIC ('i'), testing movToHEIC branch
	createFileWithDate(t, sourceDir, "IMG_0002.MOV", testDate)
	createFileWithDate(t, sourceDir, "img_0002.heic", testDate)

	organiser := NewFileOrganiser(createTestExiftool(t))
	if err := organiser.OrganiseByDate(sourceDir, targetDir, nil); err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	// Existing files preserved untouched
	gotPhoto, err := os.ReadFile(filepath.Join(destDir, "photo.jpg"))
	if err != nil {
		t.Fatalf("Failed to read existing photo.jpg: %v", err)
	}
	if string(gotPhoto) != "existing-photo" {
		t.Errorf("Existing photo.jpg was overwritten: got %q", string(gotPhoto))
	}
	gotHeic, err := os.ReadFile(filepath.Join(destDir, "IMG_0001.HEIC"))
	if err != nil {
		t.Fatalf("Failed to read existing IMG_0001.HEIC: %v", err)
	}
	if string(gotHeic) != "existing-heic" {
		t.Errorf("Existing IMG_0001.HEIC was overwritten: got %q", string(gotHeic))
	}
	gotMov, err := os.ReadFile(filepath.Join(destDir, "IMG_0002.MOV"))
	if err != nil {
		t.Fatalf("Failed to read existing IMG_0002.MOV: %v", err)
	}
	if string(gotMov) != "existing-mov" {
		t.Errorf("Existing IMG_0002.MOV was overwritten: got %q", string(gotMov))
	}

	// Unpaired collision resolved to _1
	assertFileExists(t, filepath.Join(destDir, "photo_1.jpg"))

	// Paired IMG_0001 HEIC & MOV stayed synced at _1
	assertFileExists(t, filepath.Join(destDir, "IMG_0001_1.HEIC"))
	assertFileExists(t, filepath.Join(destDir, "IMG_0001_1.MOV"))
	// Incoming unpaired IMG_0001_1.mov avoided the case-insensitively reserved IMG_0001_1.MOV path
	assertFileExists(t, filepath.Join(destDir, "IMG_0001_1_1.mov"))

	// Paired img_0002.heic & IMG_0002.MOV stayed synced on the HEIC stem at _1
	assertFileExists(t, filepath.Join(destDir, "img_0002_1.heic"))
	assertFileExists(t, filepath.Join(destDir, "img_0002_1.MOV"))
}

func TestFileOrganiser_UniquePairPathsInDir_StatErrors(t *testing.T) {
	tmpDir := t.TempDir()

	// Dangling symlink at candidate must be treated as occupied by os.Lstat
	t.Run("dangling symlink treated as occupied", func(t *testing.T) {
		dangling := filepath.Join(tmpDir, "dangling.jpg")
		if err := os.Symlink(filepath.Join(tmpDir, "missing-target.jpg"), dangling); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		free, err := pathAvailable(dangling, nil)
		if err != nil {
			t.Fatalf("Expected nil error for dangling symlink, got: %v", err)
		}
		if free {
			t.Error("Expected dangling symlink candidate to be treated as occupied")
		}
	})

	// Regular file used as parent dir triggers ENOTDIR on os.Lstat
	notADir := filepath.Join(tmpDir, "not_a_dir")
	if err := os.WriteFile(notADir, []byte("x"), 0644); err != nil {
		t.Fatalf("Failed to create not_a_dir: %v", err)
	}
	if _, _, err := uniquePairPathsInDir(notADir, "loop.HEIC", "loop.MOV", nil); err == nil {
		t.Error("Expected error when HEIC candidate Lstat fails with ENOTDIR")
	}

	// MOV candidate Lstat failure when HEIC candidate is free (tested via non-existent HEIC + unreadable MOV check or ENOTDIR)
	if _, _, err := uniquePairPathsInDir(tmpDir, "free.HEIC", filepath.Join("not_a_dir", "bad.MOV"), nil); err == nil {
		t.Error("Expected error when MOV candidate Lstat fails with ENOTDIR")
	}

	// Error propagation through resolveOrganiseDestPath for heicToMov, movToHEIC, and unpaired
	if _, err := resolveOrganiseDestPath("/src/loop.HEIC", "loop.HEIC", notADir, map[string]string{"/src/loop.HEIC": "/src/loop.MOV"}, nil, map[string]string{}, map[string]bool{}); err == nil {
		t.Error("Expected error from resolveOrganiseDestPath for heicToMov")
	}
	if _, err := resolveOrganiseDestPath("/src/loop.MOV", "loop.MOV", notADir, nil, map[string]string{"/src/loop.MOV": "/src/loop.HEIC"}, map[string]string{}, map[string]bool{}); err == nil {
		t.Error("Expected error from resolveOrganiseDestPath for movToHEIC")
	}
	if _, err := resolveOrganiseDestPath("/src/loop.HEIC", "loop.HEIC", notADir, nil, nil, map[string]string{}, map[string]bool{}); err == nil {
		t.Error("Expected error from resolveOrganiseDestPath for unpaired file")
	}

	// OrganiseByDate propagates resolveOrganiseDestPath error (EACCES on Lstat inside locked dateDir)
	organiser := NewFileOrganiser(createTestExiftool(t))
	testDate := time.Date(2023, 6, 15, 10, 0, 0, 0, time.Local)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		srcDir, tgtDir := createDirs(t, t.TempDir())
		createFileWithDate(t, srcDir, "bad.jpg", testDate)
		dateDir := createDateDir(t, tgtDir, "2023 06 June 15")
		if err := os.Chmod(dateDir, 0000); err != nil {
			t.Fatalf("Failed to chmod dateDir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dateDir, 0755) })
		if err := organiser.OrganiseByDate(srcDir, tgtDir, nil); err == nil {
			t.Error("Expected OrganiseByDate to return error when destination Lstat fails with EACCES")
		}
	}

	// OrganiseByDate propagates os.Rename error (EACCES when dateDir is read-only)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		srcDir2, tgtDir2 := createDirs(t, t.TempDir())
		createFileWithDate(t, srcDir2, "ok.jpg", testDate)
		dateDir2 := createDateDir(t, tgtDir2, "2023 06 June 15")
		if err := os.Chmod(dateDir2, 0555); err != nil {
			t.Fatalf("Failed to chmod dateDir2: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dateDir2, 0755) })
		if err := organiser.OrganiseByDate(srcDir2, tgtDir2, nil); err == nil {
			t.Error("Expected OrganiseByDate to propagate rename error")
		}
	}
}
