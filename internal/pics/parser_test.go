package pics

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Test-level options used across all tests
var testParseOptions = ParseOptions{
	CompressJPEGs:  false, // Disable compression since test files aren't real JPEGs
	JPEGQuality:    50,
	MaxConcurrency: 100,
}

func createTestParser(t *testing.T) MediaParser {
	t.Helper()
	et := createTestExiftool(t)
	organiser := NewFileOrganiser(et)
	exifWriter := NewExifWriter(et)
	return NewMediaParser("", organiser, exifWriter)
}

// Helper functions

func createSourceAndTarget(t *testing.T, tmpDir string) (string, string) {
	t.Helper()
	sourceDir := filepath.Join(tmpDir, "source")
	targetDir := filepath.Join(tmpDir, "target")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source directory: %v", err)
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatalf("Failed to create target directory: %v", err)
	}
	return sourceDir, targetDir
}

func createMediaFile(t *testing.T, dir, filename string, modTime time.Time) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test media content"), 0644); err != nil {
		t.Fatalf("Failed to create file %s: %v", filename, err)
	}
	if err := os.Chtimes(filePath, modTime, modTime); err != nil {
		t.Fatalf("Failed to set file times: %v", err)
	}
	return filePath
}

func createSubdir(t *testing.T, parentDir, name string) string {
	t.Helper()
	subdirPath := filepath.Join(parentDir, name)
	if err := os.MkdirAll(subdirPath, 0755); err != nil {
		t.Fatalf("Failed to create subdirectory: %v", err)
	}
	return subdirPath
}

func assertMediaFileExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("Expected file to exist at %s", path)
	}
}

func assertMediaFileNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Expected file to not exist at %s", path)
	}
}

func assertFileModTime(t *testing.T, path string, expectedModTime time.Time) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Failed to stat file %s: %v", path, err)
	}
	// Compare modification times with 1 second tolerance
	actualModTime := info.ModTime()
	if actualModTime.Sub(expectedModTime).Abs() > time.Second {
		t.Errorf("Expected mod time %v, got %v", expectedModTime, actualModTime)
	}
}

func TestMediaParser_Parse(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create test files with specific modification times
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createMediaFile(t, sourceDir, "image1.jpg", testDate)
	createMediaFile(t, sourceDir, "image2.jpeg", testDate)
	createMediaFile(t, sourceDir, "video1.mov", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that files were organised into date-based directory
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, expectedDir)

	// Check images were renamed
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00001.jpg"))
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00002.jpeg"))

	// Check videos were moved to subdirectory and renamed
	videosDir := filepath.Join(expectedDir, "videos")
	assertMediaFileExists(t, videosDir)
	assertMediaFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
}

func TestMediaParser_Parse_EmptySource(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Parse with no files in source
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error for empty source, got: %v", err)
	}
}

func TestMediaParser_Parse_MultipleDates(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create files with different dates
	date1 := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	date2 := time.Date(2023, 7, 20, 14, 0, 0, 0, time.UTC)

	createMediaFile(t, sourceDir, "june.jpg", date1)
	createMediaFile(t, sourceDir, "july.jpg", date2)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check both date directories were created
	assertMediaFileExists(t, filepath.Join(targetDir, "2023 06 June 15", "2023_06_June_15_00001.jpg"))
	assertMediaFileExists(t, filepath.Join(targetDir, "2023 07 July 20", "2023_07_July_20_00001.jpg"))
}

func TestMediaParser_Parse_WithSubdirectories(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create files in subdirectories
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	subdir1 := createSubdir(t, sourceDir, "folder1")
	subdir2 := createSubdir(t, sourceDir, "folder2")

	createMediaFile(t, subdir1, "image1.jpg", testDate)
	createMediaFile(t, subdir2, "image2.jpeg", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check that files from subdirectories were processed
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, expectedDir)

	// Files should exist with prefixed names
	entries, err := os.ReadDir(expectedDir)
	if err != nil {
		t.Fatalf("Failed to read target directory: %v", err)
	}

	// Should have 2 image files
	imageCount := 0
	for _, entry := range entries {
		if !entry.IsDir() && (filepath.Ext(entry.Name()) == ".jpg" || filepath.Ext(entry.Name()) == ".jpeg") {
			imageCount++
		}
	}

	if imageCount != 2 {
		t.Errorf("Expected 2 images, got %d", imageCount)
	}
}

func TestMediaParser_Parse_SkipsDotFiles(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create regular file and dot file
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createMediaFile(t, sourceDir, "image.jpg", testDate)
	createMediaFile(t, sourceDir, ".hidden.jpg", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check only 1 file was processed (dot file should be skipped)
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	entries, err := os.ReadDir(expectedDir)
	if err != nil {
		t.Fatalf("Failed to read target directory: %v", err)
	}

	fileCount := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			fileCount++
		}
	}

	if fileCount != 1 {
		t.Errorf("Expected 1 file (dot file should be skipped), got %d", fileCount)
	}
}

func TestMediaParser_Parse_SkipsDotDirectories(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create file in regular directory and dot directory
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	regularSubdir := createSubdir(t, sourceDir, "photos")
	dotSubdir := createSubdir(t, sourceDir, ".hidden")

	createMediaFile(t, regularSubdir, "image1.jpg", testDate)
	createMediaFile(t, dotSubdir, "image2.jpg", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check only 1 file was processed (file in dot directory should be skipped)
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	entries, err := os.ReadDir(expectedDir)
	if err != nil {
		t.Fatalf("Failed to read target directory: %v", err)
	}

	fileCount := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			fileCount++
		}
	}

	if fileCount != 1 {
		t.Errorf("Expected 1 file (files in dot directories should be skipped), got %d", fileCount)
	}
}

func TestMediaParser_Parse_MixedFileTypes(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create various media file types
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createMediaFile(t, sourceDir, "image.jpg", testDate)
	createMediaFile(t, sourceDir, "photo.jpeg", testDate)
	createMediaFile(t, sourceDir, "picture.heic", testDate)
	createMediaFile(t, sourceDir, "video.mov", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check all file types were processed (sorted alphabetically: image.jpg, photo.jpeg, picture.heic)
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00001.jpg"))
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00002.jpeg"))
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00003.heic"))

	videosDir := filepath.Join(expectedDir, "videos")
	assertMediaFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mov"))
}

func TestMediaParser_Parse_IgnoresUnsupportedFiles(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create supported and unsupported files
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createMediaFile(t, sourceDir, "image.jpg", testDate)
	createMediaFile(t, sourceDir, "document.txt", testDate)
	createMediaFile(t, sourceDir, "video.avi", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check only supported file was processed
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00001.jpg"))

	// Unsupported files should not be in target
	assertMediaFileNotExists(t, filepath.Join(expectedDir, "document.txt"))
	assertMediaFileNotExists(t, filepath.Join(expectedDir, "video.avi"))
}

func TestMediaParser_Parse_MP4Videos(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create MP4 videos and images
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	createMediaFile(t, sourceDir, "image.jpg", testDate)
	createMediaFile(t, sourceDir, "video1.mp4", testDate)
	createMediaFile(t, sourceDir, "video2.MP4", testDate)

	// Parse files
	err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check image was processed
	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, filepath.Join(expectedDir, "2023_06_June_15_00001.jpg"))

	// Check MP4 videos were moved to subdirectory and renamed with lowercase extensions
	videosDir := filepath.Join(expectedDir, "videos")
	assertMediaFileExists(t, videosDir)
	assertMediaFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00001.mp4"))
	assertMediaFileExists(t, filepath.Join(videosDir, "2023_06_June_15_00002.mp4"))
}

func TestCopyFilePreserveTime(t *testing.T) {
	tmpDir := t.TempDir()

	// Create source file with specific mod time
	srcPath := filepath.Join(tmpDir, "source.txt")
	modTime := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	if err := os.WriteFile(srcPath, []byte("test content"), 0644); err != nil {
		t.Fatalf("Failed to create source file: %v", err)
	}
	if err := os.Chtimes(srcPath, modTime, modTime); err != nil {
		t.Fatalf("Failed to set file times: %v", err)
	}

	// Copy file
	dstPath := filepath.Join(tmpDir, "destination.txt")
	err := copyFilePreserveTime(srcPath, dstPath)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Check destination file exists
	assertMediaFileExists(t, dstPath)

	// Check content was copied
	content, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("Failed to read destination file: %v", err)
	}
	if string(content) != "test content" {
		t.Errorf("Expected 'test content', got %s", string(content))
	}

	// Check modification time was preserved
	assertFileModTime(t, dstPath, modTime)
}

func TestCopyFilePreserveTime_NonexistentSource(t *testing.T) {
	tmpDir := t.TempDir()

	srcPath := filepath.Join(tmpDir, "nonexistent.txt")
	dstPath := filepath.Join(tmpDir, "destination.txt")

	err := copyFilePreserveTime(srcPath, dstPath)

	if err == nil {
		t.Error("Expected error for nonexistent source file")
	}
}

func TestCopyFilePreserveTime_InvalidDestination(t *testing.T) {
	tmpDir := t.TempDir()

	// Create source file
	srcPath := filepath.Join(tmpDir, "source.txt")
	if err := os.WriteFile(srcPath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create source file: %v", err)
	}

	// Try to copy to invalid destination (directory that doesn't exist)
	dstPath := filepath.Join(tmpDir, "nonexistent_dir", "destination.txt")

	err := copyFilePreserveTime(srcPath, dstPath)

	if err == nil {
		t.Error("Expected error for invalid destination path")
	}
}

func TestDefaultParseOptions(t *testing.T) {
	opts := DefaultParseOptions()

	// Check default values
	if !opts.CompressJPEGs {
		t.Error("Expected CompressJPEGs to be true by default")
	}

	if opts.JPEGQuality != 50 {
		t.Errorf("Expected JPEGQuality to be 50, got %d", opts.JPEGQuality)
	}

	if opts.TempDir != "" {
		t.Errorf("Expected TempDir to be empty by default, got %q", opts.TempDir)
	}

	if opts.MaxConcurrency != 100 {
		t.Errorf("Expected MaxConcurrency to be 100, got %d", opts.MaxConcurrency)
	}
}

func TestMediaParser_ParseWithProgressChannel(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)

	// Create test files
	subdir := filepath.Join(sourceDir, "vacation")
	if err := os.MkdirAll(subdir, 0755); err != nil {
		t.Fatalf("Failed to create subdirectory: %v", err)
	}

	testFiles := []string{"photo1.jpg", "photo2.jpg", "video.mov"}
	for _, filename := range testFiles {
		filePath := filepath.Join(subdir, filename)
		if err := os.WriteFile(filePath, []byte("test content"), 0644); err != nil {
			t.Fatalf("Failed to create test file %s: %v", filename, err)
		}
	}

	// Create progress channel with buffer
	progressChan := make(chan ProgressEvent, 100)

	// Run parse with progress channel
	opts := testParseOptions
	opts.ProgressChan = progressChan

	// Run parse in goroutine so we can read from channel
	done := make(chan error)
	go func() {
		done <- createTestParser(t).Parse(sourceDir, targetDir, opts)
	}()

	// Collect progress events
	var events []ProgressEvent
	timeout := time.After(5 * time.Second)
	isDone := false

	for !isDone {
		select {
		case event := <-progressChan:
			events = append(events, event)
		case err := <-done:
			// Parse finished, drain any remaining events
			close(progressChan)
			for event := range progressChan {
				events = append(events, event)
			}
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			isDone = true
		case <-timeout:
			t.Fatal("Test timed out waiting for parse to complete")
		}
	}

	// Verify we received progress events
	if len(events) == 0 {
		t.Fatal("Expected to receive progress events, got none")
	}

	t.Logf("Received %d progress events", len(events))

	// Verify event structure
	stages := make(map[string]int)

	for i, event := range events {
		stages[event.Stage]++

		// Verify required fields are set
		if event.Stage == "" {
			t.Errorf("Event %d: missing Stage", i)
		}
		if event.Message == "" {
			t.Errorf("Event %d: missing Message", i)
		}
		if event.Current < 0 {
			t.Errorf("Event %d: invalid Current value: %d", i, event.Current)
		}
		if event.Total < 0 {
			t.Errorf("Event %d: invalid Total value: %d", i, event.Total)
		}
		if event.Current > event.Total {
			t.Errorf("Event %d: Current (%d) exceeds Total (%d)", i, event.Current, event.Total)
		}
		if event.Total > 0 && event.Current == 0 {
			t.Errorf("Event %d: Current is 0 but Total is %d", i, event.Total)
		}
	}

	// Verify we got expected stages
	expectedStages := []string{"copying", "organising", "renaming"}
	for _, stage := range expectedStages {
		if count, found := stages[stage]; !found {
			t.Errorf("Expected to see stage '%s' but it was not present", stage)
		} else {
			t.Logf("Stage '%s': %d events", stage, count)
		}
	}

	// Print sample events for debugging
	if len(events) > 0 {
		t.Logf("Sample event: Stage=%s, Current=%d, Total=%d, Message=%s",
			events[0].Stage, events[0].Current, events[0].Total, events[0].Message)
	}
}

func TestMediaParser_Parse_LiveVideosAndNormalVideos(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)
	subDir := createSubdir(t, sourceDir, "iphone")

	t1 := time.Date(2023, 6, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2023, 6, 15, 10, 5, 0, 0, time.UTC)
	t3 := time.Date(2023, 6, 15, 10, 10, 0, 0, time.UTC)
	nextDay := time.Date(2023, 6, 16, 0, 0, 5, 0, time.UTC)

	createMediaFile(t, subDir, "IMG_0001.JPG", t1)
	createMediaFile(t, subDir, "IMG_0002.HEIC", t2)
	liveMovPath := createValidMOV(t, subDir, "IMG_0002.MOV")
	if err := os.Chtimes(liveMovPath, nextDay, nextDay); err != nil {
		t.Fatalf("Failed to set live MOV mod time: %v", err)
	}
	createMediaFile(t, subDir, "IMG_0003.HEIC", t3) // HEIC without live video
	createMediaFile(t, subDir, "VID_0001.MOV", t3)  // Normal video
	// Add a dot-file, nested subdir, and a dummy-byte live MOV pair (exercises warning-and-continue on metadata write)
	createMediaFile(t, subDir, ".DS_Store", t1)
	createSubdir(t, subDir, "nested")
	createMediaFile(t, subDir, "IMG_0004.HEIC", t3)
	createMediaFile(t, subDir, "IMG_0004.MOV", t3)

	et := createTestExiftool(t)
	organiser := NewFileOrganiser(et)
	exifWriter := NewExifWriter(et)
	parser := NewMediaParser("", organiser, exifWriter)

	if err := parser.Parse(sourceDir, targetDir, testParseOptions); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	dateDir := filepath.Join(targetDir, "2023 06 June 15")
	assertMediaFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00001.jpg"))
	assertMediaFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00002.heic"))
	assertMediaFileExists(t, filepath.Join(dateDir, "2023_06_June_15_00003.heic"))

	// Live video moved into live_videos/ matching IMG_0002.HEIC (_00002), even though its own timestamp was next day
	liveVideoDest := filepath.Join(dateDir, "live_videos", "2023_06_June_15_00002.mov")
	assertMediaFileExists(t, liveVideoDest)
	assertMediaFileNotExists(t, filepath.Join(dateDir, "live_videos", "2023_06_June_15_00001.mov"))

	// Normal video moved into videos/
	assertMediaFileExists(t, filepath.Join(dateDir, "videos", "2023_06_June_15_00001.mov"))

	// OriginalFileName metadata on live video must record IMG_0002.MOV (without subdir prefix)
	fileInfos := et.ExtractMetadata(liveVideoDest)
	if len(fileInfos) == 0 || fileInfos[0].Err != nil {
		t.Fatalf("Failed to read metadata from %s", liveVideoDest)
	}
	origName, err := fileInfos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Expected OriginalFileName on live video, got error: %v", err)
	}
	if origName != "IMG_0002.MOV" {
		t.Errorf("Expected OriginalFileName 'IMG_0002.MOV', got '%s'", origName)
	}

	// FileStats source/target count parity must hold
	stats := NewFileStats()
	srcCount, err := stats.GetFileCount(sourceDir)
	if err != nil {
		t.Fatalf("Failed to count source files: %v", err)
	}
	dstCount, err := stats.GetFileCount(targetDir)
	if err != nil {
		t.Fatalf("Failed to count target files: %v", err)
	}
	if srcCount != dstCount {
		t.Errorf("Source count (%d) != target count (%d)", srcCount, dstCount)
	}
}

func TestMediaParser_HasSiblingHEIC_UnreadableDir(t *testing.T) {
	p := &mediaParser{extensions: NewExtensions()}
	cache := make(map[string]map[string]struct{})
	if p.hasSiblingHEIC("/nonexistent/dir/IMG_0001.MOV", cache) {
		t.Error("Expected false when directory cannot be read")
	}
}

func TestMediaParser_DiscoverFiles_DotPrefixedAndRelativeRoots(t *testing.T) {
	tmpDir := t.TempDir()
	dotRoot := createSubdir(t, tmpDir, ".hidden_source")
	tmpTarget := createSubdir(t, tmpDir, "tmp")
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	createMediaFile(t, dotRoot, "visible.jpg", testDate)
	createMediaFile(t, dotRoot, ".hidden.jpg", testDate)
	createMediaFile(t, createSubdir(t, dotRoot, ".nested_hidden"), "ignored.jpg", testDate)
	subDir := createSubdir(t, dotRoot, "sub")
	createMediaFile(t, subDir, "nested.jpg", testDate)

	p := &mediaParser{extensions: NewExtensions()}

	collect := func(src string) []fileToProcess {
		jobs := make(chan fileToProcess, 16)
		p.discoverFiles(src, tmpTarget, jobs)
		var out []fileToProcess
		for j := range jobs {
			out = append(out, j)
		}
		return out
	}

	// Dot-prefixed root directory should be traversed while child dot entries remain skipped.
	if got := collect(dotRoot); len(got) != 2 {
		t.Errorf("Expected 2 files in dot-prefixed root, got %d", len(got))
	}

	// Relative "." root directory should be traversed.
	t.Chdir(dotRoot)
	if got := collect("."); len(got) != 2 {
		t.Errorf("Expected 2 files when walking '.', got %d", len(got))
	}

	// Relative ".." root directory should be traversed.
	t.Chdir(subDir)
	if got := collect(".."); len(got) != 2 {
		t.Errorf("Expected 2 files when walking '..', got %d", len(got))
	}
}

func TestMediaParser_DiscoverFiles_SkipsNonRegularAndZeroByteFiles(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := createSubdir(t, tmpDir, "source")
	tmpTarget := createSubdir(t, tmpDir, "tmp")
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	validPath := createMediaFile(t, sourceDir, "valid.jpg", testDate)
	emptyPath := filepath.Join(sourceDir, "empty.jpg")
	if err := os.WriteFile(emptyPath, []byte{}, 0644); err != nil {
		t.Fatalf("Failed to create 0-byte file: %v", err)
	}

	p := &mediaParser{extensions: NewExtensions()}
	collect := func(src string) []fileToProcess {
		jobs := make(chan fileToProcess, 8)
		p.discoverFiles(src, tmpTarget, jobs)
		var out []fileToProcess
		for j := range jobs {
			out = append(out, j)
		}
		return out
	}

	t.Run("skips zero-byte files", func(t *testing.T) {
		discovered := collect(sourceDir)
		if len(discovered) != 1 || discovered[0].srcPath != validPath {
			t.Errorf("Expected only %q to be discovered, got %+v", validPath, discovered)
		}
	})

	t.Run("skips symlinks and ignores symlinked sibling HEIC", func(t *testing.T) {
		symlinkPath := filepath.Join(sourceDir, "link.jpg")
		if err := os.Symlink(validPath, symlinkPath); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}
		movPath := createMediaFile(t, sourceDir, "IMG_0001.MOV", testDate)
		heicTarget := createMediaFile(t, tmpDir, "external.HEIC", testDate)
		if err := os.Symlink(heicTarget, filepath.Join(sourceDir, "IMG_0001.HEIC")); err != nil {
			t.Skipf("Skipping symlink assertion: %v", err)
		}

		discovered := collect(sourceDir)
		if len(discovered) != 2 {
			t.Fatalf("Expected 2 regular files (valid.jpg and IMG_0001.MOV), got %+v", discovered)
		}
		for _, job := range discovered {
			if job.srcPath == movPath && job.isLiveVideo {
				t.Error("Expected MOV next to symlinked HEIC not to be treated as live video")
			}
		}
	})

	t.Run("follows symlinked root directory with and without trailing slash", func(t *testing.T) {
		linkRoot := filepath.Join(tmpDir, "source-link")
		if err := os.Symlink(sourceDir, linkRoot); err != nil {
			t.Skipf("Skipping symlink root assertion: %v", err)
		}
		for _, root := range []string{linkRoot, linkRoot + string(filepath.Separator)} {
			discovered := collect(root)
			if len(discovered) == 0 {
				t.Errorf("Expected files to be discovered through symlinked root %q", root)
			}
		}
	})
}

func TestMediaParser_Parse_ValidatesOverlappingDirectories(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := createSubdir(t, tmpDir, "source")
	nestedDir := createSubdir(t, sourceDir, "nested")

	p := createTestParser(t)
	if err := p.Parse("", nestedDir, testParseOptions); err == nil {
		t.Error("Expected error for empty source directory")
	}
	if err := p.Parse(sourceDir, sourceDir, testParseOptions); err == nil {
		t.Error("Expected error when sourceDir equals targetDir")
	}
	if err := p.Parse(sourceDir, nestedDir, testParseOptions); err == nil {
		t.Error("Expected error when targetDir is nested inside sourceDir")
	}
	if err := p.Parse(nestedDir, sourceDir, testParseOptions); err == nil {
		t.Error("Expected error when sourceDir is nested inside targetDir")
	}
}

func TestMediaParser_CopyAndCompressFiles_MultipleErrorsNoDeadlock(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := createSubdir(t, tmpDir, "source")
	missingTarget := filepath.Join(tmpDir, "missing-target")

	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	filenames := []string{"img1.jpg", "img2.jpg", "img3.jpg", "img4.jpg", "img5.jpg"}
	for _, name := range filenames {
		createMediaFile(t, sourceDir, name, testDate)
	}

	p := &mediaParser{
		compressor: NewImageCompressorWithPath(""),
		extensions: NewExtensions(),
		stats:      NewFileStats(),
	}

	for _, concurrency := range []int{1, 2} {
		t.Run(fmt.Sprintf("concurrency_%d", concurrency), func(t *testing.T) {
			opts := ParseOptions{
				CompressJPEGs:  false,
				MaxConcurrency: concurrency, // Deliberately smaller than error count to catch deadlocks and race on errsMu
			}

			done := make(chan error, 1)
			go func() {
				done <- p.copyAndCompressFiles(sourceDir, missingTarget, opts)
			}()

			select {
			case err := <-done:
				if err == nil {
					t.Fatal("Expected errors when destination directory does not exist, got nil")
				}
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("Expected joined error to wrap os.ErrNotExist, got: %v", err)
				}
				errText := err.Error()
				for _, name := range filenames {
					if !strings.Contains(errText, name) {
						t.Errorf("Expected joined error to mention %q, got: %s", name, errText)
					}
				}
			case <-time.After(5 * time.Second):
				t.Fatal("copyAndCompressFiles deadlocked when copy errors exceeded worker count")
			}
		})
	}
}

type failingWriteCloser struct {
	buf      bytes.Buffer
	writeErr error
	closeErr error
	closed   bool
}

func (f *failingWriteCloser) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.buf.Write(p)
}

func (f *failingWriteCloser) Close() error {
	f.closed = true
	return f.closeErr
}

func TestCopyAndClose(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		dst := &failingWriteCloser{}
		n, err := copyAndClose(dst, strings.NewReader("hello"))
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if n != 5 || dst.buf.String() != "hello" || !dst.closed {
			t.Errorf("Unexpected result: n=%d buf=%q closed=%v", n, dst.buf.String(), dst.closed)
		}
	})

	t.Run("write error still closes destination", func(t *testing.T) {
		writeErr := errors.New("disk full")
		dst := &failingWriteCloser{writeErr: writeErr, closeErr: errors.New("close failed")}
		_, err := copyAndClose(dst, strings.NewReader("hello"))
		if !errors.Is(err, writeErr) {
			t.Fatalf("Expected write error %v, got: %v", writeErr, err)
		}
		if !dst.closed {
			t.Error("Expected destination to be closed even after write error")
		}
	})

	t.Run("close error is returned", func(t *testing.T) {
		closeErr := errors.New("flush failed")
		dst := &failingWriteCloser{closeErr: closeErr}
		_, err := copyAndClose(dst, strings.NewReader("hello"))
		if !errors.Is(err, closeErr) {
			t.Fatalf("Expected close error %v, got: %v", closeErr, err)
		}
		if !dst.closed {
			t.Error("Expected destination Close to be called")
		}
	})
}

func TestCopyFilePreserveTime_CopyError(t *testing.T) {
	tmpDir := t.TempDir()
	// Opening a directory succeeds on Linux, while io.Copy fails with EISDIR.
	srcDir := createSubdir(t, tmpDir, "dir_as_source")
	dstPath := filepath.Join(tmpDir, "destination.txt")

	if err := copyFilePreserveTime(srcDir, dstPath); err == nil {
		t.Error("Expected error when copying from a directory")
	}
	if _, statErr := os.Stat(dstPath); !os.IsNotExist(statErr) {
		t.Errorf("Expected partial destination file %s to be removed on copy failure, stat err: %v", dstPath, statErr)
	}
}

func TestMediaParser_DiscoverFiles_InjectiveFlattening(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir := createSubdir(t, tmpDir, "source")
	tmpTarget := createSubdir(t, tmpDir, "tmp")

	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	rootPhoto := createMediaFile(t, sourceDir, "photo.jpg", testDate)
	rootSubPhoto := createMediaFile(t, createSubdir(t, sourceDir, "root"), "photo.jpg", testDate)

	nestedClip := createMediaFile(t, createSubdir(t, createSubdir(t, sourceDir, "a"), "b"), "clip.jpg", testDate)
	dashedClip := createMediaFile(t, createSubdir(t, sourceDir, "a-b"), "clip.jpg", testDate)

	iphoneDir := createSubdir(t, sourceDir, "iphone")
	liveHEIC := createMediaFile(t, iphoneDir, "IMG_0001.HEIC", testDate)
	liveMOV := createMediaFile(t, iphoneDir, "IMG_0001.MOV", testDate)

	otherDir := createSubdir(t, sourceDir, "other")
	otherMOV := createMediaFile(t, otherDir, "IMG_0001.MOV", testDate)

	p := &mediaParser{extensions: NewExtensions()}
	jobs := make(chan fileToProcess, 16)

	p.discoverFiles(sourceDir, tmpTarget, jobs)

	bySrc := make(map[string]fileToProcess)
	seenDest := make(map[string]string)
	for job := range jobs {
		bySrc[job.srcPath] = job
		if prev, dup := seenDest[job.destPath]; dup {
			t.Errorf("Destination path collision at %s between %s and %s", job.destPath, prev, job.srcPath)
		}
		seenDest[job.destPath] = job.srcPath

		base := filepath.Base(job.destPath)
		if len(base) < 8 || base[0] != 'd' || base[7] != '-' {
			t.Errorf("Expected monotonic dXXXXXX- prefix, got %q", base)
		}
	}

	if len(bySrc) != 7 {
		t.Fatalf("Expected 7 discovered files, got %d", len(bySrc))
	}

	if bySrc[rootPhoto].destPath == bySrc[rootSubPhoto].destPath {
		t.Errorf("Expected distinct destinations for root and root/ subdir: %s", bySrc[rootPhoto].destPath)
	}
	if bySrc[nestedClip].destPath == bySrc[dashedClip].destPath {
		t.Errorf("Expected distinct destinations for a/b and a-b subdirs: %s", bySrc[nestedClip].destPath)
	}

	if fileStem(bySrc[liveHEIC].destPath) != fileStem(bySrc[liveMOV].destPath) {
		t.Errorf("Expected sibling HEIC and MOV to share flattened stem, got %q and %q",
			fileStem(bySrc[liveHEIC].destPath), fileStem(bySrc[liveMOV].destPath))
	}
	if !bySrc[liveMOV].isLiveVideo {
		t.Error("Expected sibling MOV to be detected as a live video")
	}
	if fileStem(bySrc[liveHEIC].destPath) == fileStem(bySrc[otherMOV].destPath) {
		t.Errorf("Expected MOV in different directory to have a different prefix from HEIC")
	}
	if bySrc[otherMOV].isLiveVideo {
		t.Error("Expected MOV without sibling HEIC in its directory not to be a live video")
	}
}

func TestMediaParser_Parse_CollidingSubdirNamesPreserved(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDir, targetDir := createSourceAndTarget(t, tmpDir)
	testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)

	writeFileWithPayload := func(dir, name, payload string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(payload), 0644); err != nil {
			t.Fatalf("Failed to write %s: %v", p, err)
		}
		if err := os.Chtimes(p, testDate, testDate); err != nil {
			t.Fatalf("Failed to set mtime on %s: %v", p, err)
		}
	}

	rootSub := createSubdir(t, sourceDir, "root")
	nestedAB := createSubdir(t, createSubdir(t, sourceDir, "a"), "b")
	dashedAB := createSubdir(t, sourceDir, "a-b")

	expectedPayloads := map[string]bool{
		"payload-root":        false,
		"payload-root-subdir": false,
		"payload-a-slash-b":   false,
		"payload-a-dash-b":    false,
	}
	writeFileWithPayload(sourceDir, "photo.jpg", "payload-root")
	writeFileWithPayload(rootSub, "photo.jpg", "payload-root-subdir")
	writeFileWithPayload(nestedAB, "clip.jpg", "payload-a-slash-b")
	writeFileWithPayload(dashedAB, "clip.jpg", "payload-a-dash-b")

	// Also place colliding IMG_0001.HEIC + IMG_0001.MOV Live Photo pairs in a/b and a-b
	expectedHEICPayloads := map[string]bool{
		"heic-a-slash-b": false,
		"heic-a-dash-b":  false,
	}
	expectedLiveMOVPayloads := map[string]bool{
		"mov-a-slash-b": false,
		"mov-a-dash-b":  false,
	}
	writeFileWithPayload(nestedAB, "IMG_0001.HEIC", "heic-a-slash-b")
	writeFileWithPayload(nestedAB, "IMG_0001.MOV", "mov-a-slash-b")
	writeFileWithPayload(dashedAB, "IMG_0001.HEIC", "heic-a-dash-b")
	writeFileWithPayload(dashedAB, "IMG_0001.MOV", "mov-a-dash-b")

	if err := createTestParser(t).Parse(sourceDir, targetDir, testParseOptions); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	expectedDir := filepath.Join(targetDir, "2023 06 June 15")
	entries, err := os.ReadDir(expectedDir)
	if err != nil {
		t.Fatalf("Failed to read date directory: %v", err)
	}

	jpgCount := 0
	heicCount := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(expectedDir, entry.Name()))
		if err != nil {
			t.Fatalf("Failed to read output file %s: %v", entry.Name(), err)
		}
		content := string(data)
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".jpg":
			jpgCount++
			if _, ok := expectedPayloads[content]; ok {
				expectedPayloads[content] = true
			}
		case ".heic":
			heicCount++
			if _, ok := expectedHEICPayloads[content]; ok {
				expectedHEICPayloads[content] = true
			}
		}
	}
	if jpgCount != 4 {
		t.Errorf("Expected all 4 JPG images from colliding paths to be preserved, got %d", jpgCount)
	}
	for payload, found := range expectedPayloads {
		if !found {
			t.Errorf("Expected JPG payload %q to survive without overwrite", payload)
		}
	}
	if heicCount != 2 {
		t.Errorf("Expected both HEIC images from colliding a/b and a-b paths to be preserved, got %d", heicCount)
	}
	for payload, found := range expectedHEICPayloads {
		if !found {
			t.Errorf("Expected HEIC payload %q to survive without overwrite", payload)
		}
	}

	liveDir := filepath.Join(expectedDir, "live_videos")
	liveEntries, err := os.ReadDir(liveDir)
	if err != nil {
		t.Fatalf("Failed to read live_videos directory: %v", err)
	}
	if len(liveEntries) != 2 {
		t.Errorf("Expected both live MOV clips from colliding a/b and a-b paths to be paired, got %d", len(liveEntries))
	}
	for _, entry := range liveEntries {
		data, err := os.ReadFile(filepath.Join(liveDir, entry.Name()))
		if err != nil {
			t.Fatalf("Failed to read live video %s: %v", entry.Name(), err)
		}
		if _, ok := expectedLiveMOVPayloads[string(data)]; ok {
			expectedLiveMOVPayloads[string(data)] = true
		}
	}
	for payload, found := range expectedLiveMOVPayloads {
		if !found {
			t.Errorf("Expected live MOV payload %q to survive without overwrite", payload)
		}
	}
}

type stagingSpyOrganiser struct {
	inner          FileOrganiser
	seenStagingDir string
	stagingExisted bool
}

func (s *stagingSpyOrganiser) OrganiseByDate(sourceDir, targetDir string, progressChan chan<- ProgressEvent) error {
	s.seenStagingDir = sourceDir
	if info, err := os.Stat(sourceDir); err == nil && info.IsDir() {
		s.stagingExisted = true
	}
	return s.inner.OrganiseByDate(sourceDir, targetDir, progressChan)
}

func (s *stagingSpyOrganiser) OrganiseVideosAndRenameImages(targetDir string, progressChan chan<- ProgressEvent) error {
	return s.inner.OrganiseVideosAndRenameImages(targetDir, progressChan)
}

func TestMediaParser_Parse_StagingTempDirectory(t *testing.T) {
	t.Run("defaults to hidden sibling next to targetDir and cleans up", func(t *testing.T) {
		tmpDir := t.TempDir()
		sourceDir, targetDir := createSourceAndTarget(t, tmpDir)
		testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
		createMediaFile(t, sourceDir, "photo.jpg", testDate)

		et := createTestExiftool(t)
		spy := &stagingSpyOrganiser{inner: NewFileOrganiser(et)}
		p := NewMediaParser("", spy, NewExifWriter(et))

		if err := p.Parse(sourceDir, targetDir, testParseOptions); err != nil {
			t.Fatalf("Expected Parse to succeed, got: %v", err)
		}
		if !spy.stagingExisted {
			t.Fatal("Expected staging directory to exist during OrganiseByDate")
		}
		wantParent := filepath.Dir(resolveDirPath(targetDir))
		if gotParent := filepath.Dir(spy.seenStagingDir); gotParent != wantParent {
			t.Errorf("Expected staging directory parent %q (sibling of targetDir), got %q", wantParent, gotParent)
		}
		if base := filepath.Base(spy.seenStagingDir); !strings.HasPrefix(base, ".pics-tmp-") {
			t.Errorf("Expected hidden .pics-tmp-* staging directory name, got %q", base)
		}
		if _, err := os.Stat(spy.seenStagingDir); !os.IsNotExist(err) {
			t.Errorf("Expected staging directory %s to be removed after Parse, stat err: %v", spy.seenStagingDir, err)
		}
		assertMediaFileExists(t, filepath.Join(targetDir, "2023 06 June 15", "2023_06_June_15_00001.jpg"))
	})

	t.Run("honours custom TempDir override including targetDir itself", func(t *testing.T) {
		tmpDir := t.TempDir()
		sourceDir, targetDir := createSourceAndTarget(t, tmpDir)
		customStaging := createSubdir(t, tmpDir, "custom_staging")
		testDate := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
		createMediaFile(t, sourceDir, "photo.jpg", testDate)

		et := createTestExiftool(t)
		spy := &stagingSpyOrganiser{inner: NewFileOrganiser(et)}
		p := NewMediaParser("", spy, NewExifWriter(et))

		opts := testParseOptions
		opts.TempDir = customStaging
		if err := p.Parse(sourceDir, targetDir, opts); err != nil {
			t.Fatalf("Expected Parse with custom TempDir to succeed, got: %v", err)
		}
		wantParent := resolveDirPath(customStaging)
		if gotParent := filepath.Dir(spy.seenStagingDir); gotParent != wantParent {
			t.Errorf("Expected staging directory parent %q, got %q", wantParent, gotParent)
		}
		if _, err := os.Stat(spy.seenStagingDir); !os.IsNotExist(err) {
			t.Errorf("Expected custom staging directory %s to be cleaned up, stat err: %v", spy.seenStagingDir, err)
		}

		// Also verify setting TempDir to targetDir itself works cleanly (hidden dir skipped)
		sourceDir2, targetDir2 := createSourceAndTarget(t, t.TempDir())
		createMediaFile(t, sourceDir2, "photo2.jpg", testDate)
		opts2 := testParseOptions
		opts2.TempDir = targetDir2
		if err := p.Parse(sourceDir2, targetDir2, opts2); err != nil {
			t.Fatalf("Expected Parse with TempDir == targetDir to succeed, got: %v", err)
		}
		assertMediaFileExists(t, filepath.Join(targetDir2, "2023 06 June 15", "2023_06_June_15_00001.jpg"))
	})

	t.Run("rejects invalid or overlapping custom TempDir", func(t *testing.T) {
		tmpDir := t.TempDir()
		sourceDir, targetDir := createSourceAndTarget(t, tmpDir)
		nestedInSource := createSubdir(t, sourceDir, "nested")
		regularFile := filepath.Join(tmpDir, "not_a_dir")
		if err := os.WriteFile(regularFile, []byte("x"), 0644); err != nil {
			t.Fatalf("Failed to create regular file: %v", err)
		}

		p := createTestParser(t)
		for _, badTemp := range []string{
			"   ",
			filepath.Join(tmpDir, "missing"),
			regularFile,
			sourceDir,
			nestedInSource,
		} {
			opts := testParseOptions
			opts.TempDir = badTemp
			if err := p.Parse(sourceDir, targetDir, opts); err == nil {
				t.Errorf("Expected error for invalid/overlapping TempDir %q, got nil", badTemp)
			}
		}
	})

	t.Run("returns helpful error when staging parent is read-only", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("Skipping chmod 0555 test on Windows or root")
		}
		tmpDir := t.TempDir()
		sourceDir := createSubdir(t, tmpDir, "source")
		lockedParent := createSubdir(t, tmpDir, "locked_parent")
		targetDir := createSubdir(t, lockedParent, "target")
		if err := os.Chmod(lockedParent, 0555); err != nil {
			t.Fatalf("Failed to chmod locked_parent: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockedParent, 0755) })

		p := createTestParser(t)
		err := p.Parse(sourceDir, targetDir, testParseOptions)
		if err == nil || !strings.Contains(err.Error(), "--temp-dir") {
			t.Fatalf("Expected error suggesting --temp-dir when staging parent is read-only, got: %v", err)
		}
	})
}
