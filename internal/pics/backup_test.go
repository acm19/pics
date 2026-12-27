package pics

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// Helper functions

func createTempTestFile(t *testing.T, dir, filename string) {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test"), 0644); err != nil {
		t.Fatalf("Failed to create file: %v", err)
	}
}

func TestCreateTempDir(t *testing.T) {
	tmpDir, cleanup, err := createTempDir(tempDirPrefix)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if tmpDir == "" {
		t.Error("Expected non-empty temp directory path")
	}

	// Check directory exists
	if _, err := os.Stat(tmpDir); os.IsNotExist(err) {
		t.Errorf("Expected directory to exist at %s", tmpDir)
	}

	// Test cleanup
	cleanup()

	// Check directory was removed
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Errorf("Expected directory to be removed at %s", tmpDir)
	}
}

func TestRunWorkerPool(t *testing.T) {
	jobs := []int{1, 2, 3, 4, 5}
	results := make([]int, 0)
	var mu sync.Mutex

	err := runWorkerPool(jobs, 2, func(job int) error {
		mu.Lock()
		results = append(results, job*2)
		mu.Unlock()
		return nil
	})

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if len(results) != len(jobs) {
		t.Errorf("Expected %d results, got %d", len(jobs), len(results))
	}

	// Check all expected values are present (order doesn't matter with concurrent workers)
	expected := map[int]bool{2: true, 4: true, 6: true, 8: true, 10: true}
	for _, result := range results {
		if !expected[result] {
			t.Errorf("Unexpected result: %d", result)
		}
		delete(expected, result)
	}
	if len(expected) > 0 {
		t.Errorf("Missing expected results: %v", expected)
	}
}

func TestRunWorkerPool_WithErrors(t *testing.T) {
	jobs := []int{1, 2, 3, 4, 5}

	err := runWorkerPool(jobs, 2, func(job int) error {
		if job == 2 || job == 4 {
			return fmt.Errorf("job %d failed", job)
		}
		return nil
	})

	if err == nil {
		t.Error("Expected error when jobs fail")
	}

	// Should report that some jobs failed
	if !strings.Contains(err.Error(), "failures") {
		t.Errorf("Expected error message to mention failures, got: %v", err)
	}
}

func TestRunWorkerPool_EmptyJobs(t *testing.T) {
	jobs := []int{}

	err := runWorkerPool(jobs, 2, func(job int) error {
		return nil
	})

	if err != nil {
		t.Errorf("Expected no error for empty jobs, got: %v", err)
	}
}

func TestProgressReporter_MonotonicUnderConcurrency(t *testing.T) {
	const total = 50
	ch := make(chan ProgressEvent, total)
	reporter := newProgressReporter(ch, "backing up", total)

	var wg sync.WaitGroup
	for i := range total {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reporter.advance(fmt.Sprintf("dir-%02d", idx), "Backing up directory %d of %d")
		}(i)
	}
	wg.Wait()
	close(ch)

	expected := 1
	for ev := range ch {
		if ev.Current != expected {
			t.Fatalf("Expected Current=%d, got %d", expected, ev.Current)
		}
		if ev.Total != total || ev.Stage != "backing up" {
			t.Fatalf("Unexpected event metadata: %+v", ev)
		}
		expected++
	}
	if expected != total+1 {
		t.Fatalf("Expected %d events, got %d", total, expected-1)
	}
}

func TestS3Backup_ExtractETag(t *testing.T) {
	backup := &s3Backup{}

	tests := []struct {
		name     string
		etag     *string
		expected string
	}{
		{
			name:     "nil etag",
			etag:     nil,
			expected: "",
		},
		{
			name:     "empty etag",
			etag:     stringPtr(""),
			expected: "",
		},
		{
			name:     "etag with quotes",
			etag:     stringPtr(`"abc123"`),
			expected: "abc123",
		},
		{
			name:     "etag without quotes",
			etag:     stringPtr("abc123"),
			expected: "abc123",
		},
		{
			name:     "etag with single character",
			etag:     stringPtr(`"a"`),
			expected: "a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := backup.extractETag(tt.etag)
			if result != tt.expected {
				t.Errorf("extractETag() = %q, expected %q", result, tt.expected)
			}
		})
	}
}

func TestS3Backup_CountMediaFiles(t *testing.T) {
	tests := []struct {
		name               string
		files              []string
		videoFiles         []string
		liveVideoFiles     []string
		expectedImages     int
		expectedVideos     int
		expectedLiveVideos int
	}{
		{
			name: "with images, videos, and live videos",
			files: []string{
				"image1.jpg",
				"image2.jpeg",
				"photo.heic",
				"document.txt", // Should be ignored
			},
			videoFiles: []string{
				"video1.mov",
				"video2.mp4",
			},
			liveVideoFiles: []string{
				"photo.mov",
			},
			expectedImages:     3,
			expectedVideos:     2,
			expectedLiveVideos: 1,
		},
		{
			name: "only images no videos directory",
			files: []string{
				"image1.jpg",
				"image2.jpg",
			},
			videoFiles:         []string{},
			liveVideoFiles:     []string{},
			expectedImages:     2,
			expectedVideos:     0,
			expectedLiveVideos: 0,
		},
		{
			name:               "empty directory",
			files:              []string{},
			videoFiles:         []string{},
			liveVideoFiles:     []string{},
			expectedImages:     0,
			expectedVideos:     0,
			expectedLiveVideos: 0,
		},
		{
			name: "videos directory with no videos",
			files: []string{
				"image1.jpg",
			},
			videoFiles:         []string{},
			liveVideoFiles:     []string{},
			expectedImages:     1,
			expectedVideos:     0,
			expectedLiveVideos: 0,
		},
		{
			name: "mixed supported and unsupported files",
			files: []string{
				"photo.jpg",
				"doc.pdf",
				"text.txt",
				"image.heic",
			},
			videoFiles: []string{
				"clip.mov",
				"video.avi",
			},
			liveVideoFiles: []string{
				"live1.mov",
				"notes.txt", // Should be ignored
			},
			expectedImages:     2,
			expectedVideos:     2,
			expectedLiveVideos: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()

			// Create files in root directory
			for _, filename := range tt.files {
				createTempTestFile(t, tmpDir, filename)
			}

			// Create videos subdirectory if there are video files
			if len(tt.videoFiles) > 0 {
				videosDir := filepath.Join(tmpDir, "videos")
				if err := os.MkdirAll(videosDir, 0755); err != nil {
					t.Fatalf("Failed to create videos directory: %v", err)
				}
				for _, filename := range tt.videoFiles {
					createTempTestFile(t, videosDir, filename)
				}
			}

			// Create live_videos subdirectory if there are live video files
			if len(tt.liveVideoFiles) > 0 {
				liveVideosDir := filepath.Join(tmpDir, "live_videos")
				if err := os.MkdirAll(filepath.Join(liveVideosDir, "nested"), 0755); err != nil {
					t.Fatalf("Failed to create live_videos directory: %v", err)
				}
				for _, filename := range tt.liveVideoFiles {
					createTempTestFile(t, liveVideosDir, filename)
				}
			}

			backup := &s3Backup{
				extensions: NewExtensions(),
			}

			images, videos, liveVideos, err := backup.countMediaFiles(tmpDir)

			if err != nil {
				t.Errorf("Expected no error, got: %v", err)
			}

			if images != tt.expectedImages {
				t.Errorf("Expected %d images, got %d", tt.expectedImages, images)
			}

			if videos != tt.expectedVideos {
				t.Errorf("Expected %d videos, got %d", tt.expectedVideos, videos)
			}

			if liveVideos != tt.expectedLiveVideos {
				t.Errorf("Expected %d live videos, got %d", tt.expectedLiveVideos, liveVideos)
			}
		})
	}
}

func TestS3Backup_CountVideosInDir_NonDirAndStatError(t *testing.T) {
	tmpDir := t.TempDir()
	regularFile := filepath.Join(tmpDir, "not_a_dir")
	createTempTestFile(t, tmpDir, "not_a_dir")

	backup := &s3Backup{extensions: NewExtensions()}

	// Existing regular file at videos path returns 0 without error
	count, err := backup.countVideosInDir(regularFile)
	if err != nil || count != 0 {
		t.Errorf("Expected (0, nil) for regular file path, got (%d, %v)", count, err)
	}

	// Non-IsNotExist stat error (ENOTDIR) is propagated
	if _, err := backup.countVideosInDir(filepath.Join(regularFile, "videos")); err == nil {
		t.Error("Expected error when stat fails with non-IsNotExist error")
	}
}

func TestS3Backup_MatchesFilter(t *testing.T) {
	backup := &s3Backup{}

	tests := []struct {
		name     string
		key      string
		filter   RestoreFilter
		expected bool
	}{
		{
			name:     "no filter",
			key:      "2023 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{},
			expected: true,
		},
		{
			name:     "matches from year",
			key:      "2023 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{FromYear: 2023},
			expected: true,
		},
		{
			name:     "before from year",
			key:      "2022 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{FromYear: 2023},
			expected: false,
		},
		{
			name:     "matches to year",
			key:      "2023 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{ToYear: 2023},
			expected: true,
		},
		{
			name:     "after to year",
			key:      "2024 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{ToYear: 2023},
			expected: false,
		},
		{
			name:     "matches year and month range",
			key:      "2023 06 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{FromYear: 2023, FromMonth: 1, ToYear: 2023, ToMonth: 12},
			expected: true,
		},
		{
			name:     "before from month",
			key:      "2023 05 May 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{FromYear: 2023, FromMonth: 6},
			expected: false,
		},
		{
			name:     "after to month",
			key:      "2023 07 July 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{ToYear: 2023, ToMonth: 6},
			expected: false,
		},
		{
			name:     "invalid key format",
			key:      "invalid",
			filter:   RestoreFilter{},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := backup.matchesFilter(tt.key, tt.filter)
			if result != tt.expected {
				t.Errorf("matchesFilter() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestS3Backup_ExtractDirNameFromKey(t *testing.T) {
	backup := &s3Backup{}

	tests := []struct {
		name     string
		key      string
		expected string
	}{
		{
			name:     "with counts suffix",
			key:      "2023 06 June 15 vacation (10 images, 5 videos).tar.gz",
			expected: "2023 06 June 15 vacation",
		},
		{
			name:     "with live videos counts suffix",
			key:      "2023 06 June 15 vacation (10 images, 5 videos, 3 live videos).tar.gz",
			expected: "2023 06 June 15 vacation",
		},
		{
			name:     "without counts suffix",
			key:      "2023 06 June 15 vacation.tar.gz",
			expected: "2023 06 June 15 vacation",
		},
		{
			name:     "simple name",
			key:      "vacation.tar.gz",
			expected: "vacation",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := backup.extractDirNameFromKey(tt.key)
			if result != tt.expected {
				t.Errorf("extractDirNameFromKey() = %q, expected %q", result, tt.expected)
			}
		})
	}
}

func TestIsNotFoundError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "NotFound type",
			err:      &types.NotFound{Message: stringPtr("not found")},
			expected: true,
		},
		{
			name:     "generic error",
			err:      os.ErrNotExist,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isNotFoundError(tt.err)
			if result != tt.expected {
				t.Errorf("isNotFoundError() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestS3Backup_CalculateMD5(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test file with known content
	filePath := filepath.Join(tmpDir, "test.txt")
	content := []byte("test content")
	if err := os.WriteFile(filePath, content, 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	backup := &s3Backup{}
	hash, err := backup.calculateMD5(filePath)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if hash == "" {
		t.Error("Expected non-empty hash")
	}

	// Hash should be consistent
	hash2, err := backup.calculateMD5(filePath)
	if err != nil {
		t.Errorf("Expected no error on second call, got: %v", err)
	}

	if hash != hash2 {
		t.Errorf("Expected consistent hash, got %s and %s", hash, hash2)
	}
}

func TestS3Backup_CalculateMD5_NonexistentFile(t *testing.T) {
	backup := &s3Backup{}
	_, err := backup.calculateMD5("/nonexistent/file.txt")

	if err == nil {
		t.Error("Expected error for nonexistent file")
	}
}

// Helper function to create string pointer
func stringPtr(s string) *string {
	return &s
}

// Mock API error for testing
type mockAPIError struct {
	code string
}

func (m *mockAPIError) Error() string {
	return m.code
}

func (m *mockAPIError) ErrorCode() string {
	return m.code
}

func (m *mockAPIError) ErrorMessage() string {
	return m.code
}

func (m *mockAPIError) ErrorFault() smithy.ErrorFault {
	return smithy.FaultUnknown
}

func TestIsNotFoundError_APIError(t *testing.T) {
	err := &mockAPIError{code: "NotFound"}
	if !isNotFoundError(err) {
		t.Error("Expected isNotFoundError to return true for NotFound API error")
	}

	err2 := &mockAPIError{code: "OtherError"}
	if isNotFoundError(err2) {
		t.Error("Expected isNotFoundError to return false for other API error")
	}
}

func TestParseRestoreHeader(t *testing.T) {
	tests := []struct {
		name     string
		header   *string
		expected archiveState
	}{
		{"nil header", nil, archiveStateArchived},
		{"empty header", stringPtr(""), archiveStateArchived},
		{"thawing", stringPtr(`ongoing-request="true"`), archiveStateThawing},
		{"ready", stringPtr(`ongoing-request="false", expiry-date="Fri, 01 Jan 2027 00:00:00 GMT"`), archiveStateReady},
		{"unrecognised", stringPtr("unexpected"), archiveStateArchived},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseRestoreHeader(tt.header); got != tt.expected {
				t.Errorf("parseRestoreHeader() = %v, expected %v", got, tt.expected)
			}
		})
	}
}

func TestDefaultThawOptions(t *testing.T) {
	opts := DefaultThawOptions()
	if opts.Tier != ThawTierBulk {
		t.Errorf("Expected default Tier %q, got %q", ThawTierBulk, opts.Tier)
	}
	if opts.RestoreDays != 7 {
		t.Errorf("Expected default RestoreDays 7, got %d", opts.RestoreDays)
	}
	if opts.MaxConcurrency != 5 {
		t.Errorf("Expected default MaxConcurrency 5, got %d", opts.MaxConcurrency)
	}
}

func TestParseThawTier(t *testing.T) {
	tests := []struct {
		input     ThawTier
		expected  types.Tier
		expectErr bool
	}{
		{"", types.TierBulk, false},
		{"bulk", types.TierBulk, false},
		{ThawTierBulk, types.TierBulk, false},
		{"STANDARD", types.TierStandard, false},
		{ThawTierExpedited, types.TierExpedited, false},
		{"instant", "", true},
	}

	for _, tt := range tests {
		got, err := parseThawTier(tt.input)
		if tt.expectErr {
			if err == nil {
				t.Errorf("Expected error for tier %q, got nil", tt.input)
			}
			continue
		}
		if err != nil {
			t.Errorf("Unexpected error for tier %q: %v", tt.input, err)
		}
		if got != tt.expected {
			t.Errorf("parseThawTier(%q) = %q, expected %q", tt.input, got, tt.expected)
		}
	}
}

func TestIsRestoreAlreadyInProgressError(t *testing.T) {
	if isRestoreAlreadyInProgressError(nil) {
		t.Error("Expected false for nil error")
	}
	if !isRestoreAlreadyInProgressError(&mockAPIError{code: "RestoreAlreadyInProgress"}) {
		t.Error("Expected true for RestoreAlreadyInProgress API error")
	}
	if isRestoreAlreadyInProgressError(&mockAPIError{code: "OtherError"}) {
		t.Error("Expected false for unrelated API error")
	}
	if !isRestoreAlreadyInProgressError(fmt.Errorf("wrapped: RestoreAlreadyInProgress")) {
		t.Error("Expected true for error message containing RestoreAlreadyInProgress")
	}
}

func TestS3Backup_BackupWithProgressChannel(t *testing.T) {
	client := NewInMemoryS3Client()

	backup := &s3Backup{
		client:     client,
		extensions: NewExtensions(),
	}

	// Create test directory structure
	tmpDir := t.TempDir()
	sourceDir := filepath.Join(tmpDir, "photos")
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("Failed to create source dir: %v", err)
	}

	// Create multiple subdirectories with files
	for i := 1; i <= 3; i++ {
		subdir := filepath.Join(sourceDir, fmt.Sprintf("2024-0%d", i))
		if err := os.MkdirAll(subdir, 0755); err != nil {
			t.Fatalf("Failed to create subdir: %v", err)
		}
		// Add test files
		for j := 1; j <= 2; j++ {
			filePath := filepath.Join(subdir, fmt.Sprintf("photo%d.jpg", j))
			if err := os.WriteFile(filePath, []byte("test content"), 0644); err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
		}
	}

	// Create progress channel with buffer
	progressChan := make(chan ProgressEvent, 100)

	// Run backup in goroutine
	done := make(chan error)
	go func() {
		done <- backup.BackupDirectories(context.Background(), sourceDir, "test-bucket", 2, progressChan)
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
			// Backup finished, drain any remaining events
			close(progressChan)
			for event := range progressChan {
				events = append(events, event)
			}
			if err != nil {
				t.Fatalf("Backup failed: %v", err)
			}
			isDone = true
		case <-timeout:
			t.Fatal("Test timed out waiting for backup to complete")
		}
	}

	// Verify we received progress events
	if len(events) == 0 {
		t.Fatal("Expected to receive progress events, got none")
	}

	t.Logf("Received %d progress events", len(events))

	// Verify event structure and state progression
	var lastCurrent int
	var total int

	for i, event := range events {
		// Verify required fields
		if event.Stage != "backing up" {
			t.Errorf("Event %d: expected stage 'backing up', got '%s'", i, event.Stage)
		}
		if event.Message == "" {
			t.Errorf("Event %d: missing Message", i)
		}
		if event.File == "" {
			t.Errorf("Event %d: missing File", i)
		}

		// Verify Total is consistent
		if total == 0 {
			total = event.Total
			if total != 3 {
				t.Errorf("Expected Total=3 (3 subdirectories), got %d", total)
			}
		} else if event.Total != total {
			t.Errorf("Event %d: Total changed from %d to %d", i, total, event.Total)
		}

		// Verify Current is monotonically increasing
		if event.Current < lastCurrent {
			t.Errorf("Event %d: Current decreased from %d to %d", i, lastCurrent, event.Current)
		}
		if event.Current > event.Total {
			t.Errorf("Event %d: Current (%d) exceeds Total (%d)", i, event.Current, event.Total)
		}
		lastCurrent = event.Current
	}

	// Verify we reached the total
	if lastCurrent != total {
		t.Errorf("Did not reach total: max Current=%d, Total=%d", lastCurrent, total)
	}

	// Print sample event for debugging
	if len(events) > 0 {
		t.Logf("Sample event: Stage=%s, Current=%d, Total=%d, Message=%s, File=%s",
			events[0].Stage, events[0].Current, events[0].Total, events[0].Message, events[0].File)
	}
}

func TestCreateTarGzRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "shortcut")
	if err := os.Symlink("missing.jpg", link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	err := (&s3Backup{}).createTarGz(dir, filepath.Join(t.TempDir(), "backup.tar.gz"))
	if err == nil || !strings.Contains(err.Error(), "shortcut") {
		t.Fatalf("expected an error identifying the symlink, got %v", err)
	}
}

// Allow the gzip header through but fail when the buffered archive is flushed.
type headerOnlyWriter struct {
	wroteHeader bool
}

func (w *headerOnlyWriter) Write(p []byte) (int, error) {
	if w.wroteHeader {
		return 0, io.ErrShortWrite
	}
	w.wroteHeader = true
	return len(p), nil
}

func TestWriteTarGzReportsFlushError(t *testing.T) {
	if err := writeTarGz(t.TempDir(), &headerOnlyWriter{}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("expected flush error, got %v", err)
	}
}

func TestWriteTarGzNestedFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "album")
	nested := filepath.Join(dir, "day")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	createTempTestFile(t, nested, "pic.jpg")
	var archive bytes.Buffer
	if err := writeTarGz(dir, &archive); err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(&archive)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for _, want := range []string{"album", "album/day", "album/day/pic.jpg"} {
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		if h.Name != want {
			t.Fatalf("got archive path %q, want %q", h.Name, want)
		}
	}
	if data, err := io.ReadAll(tr); err != nil || string(data) != "test" {
		t.Fatalf("unexpected file contents %q, error %v", data, err)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("expected end of tar archive, got %v", err)
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		t.Fatal(err)
	}
}
