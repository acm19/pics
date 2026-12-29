package pics

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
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

	err := runWorkerPool(context.Background(), jobs, 2, func(job int) error {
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
	errJob2 := errors.New("job 2 failed")
	errJob4 := errors.New("job 4 failed")

	err := runWorkerPool(context.Background(), jobs, 2, func(job int) error {
		if job == 2 {
			return errJob2
		}
		if job == 4 {
			return errJob4
		}
		return nil
	})

	if err == nil {
		t.Fatal("Expected error when jobs fail")
	}

	// Should report summary and wrap underlying errors via errors.Join
	if !strings.Contains(err.Error(), "completed with 3 successes and 2 failures") {
		t.Errorf("Expected error summary, got: %v", err)
	}
	if !errors.Is(err, errJob2) {
		t.Errorf("Expected wrapped error to match errJob2, got: %v", err)
	}
	if !errors.Is(err, errJob4) {
		t.Errorf("Expected wrapped error to match errJob4, got: %v", err)
	}
}

func TestRunWorkerPool_EmptyJobs(t *testing.T) {
	jobs := []int{}

	err := runWorkerPool(context.Background(), jobs, 2, func(job int) error {
		return nil
	})

	if err != nil {
		t.Errorf("Expected no error for empty jobs, got: %v", err)
	}
}

func TestRunWorkerPool_InvalidConcurrency(t *testing.T) {
	for _, concurrency := range []int{0, -1, -10} {
		called := false
		err := runWorkerPool(context.Background(), []int{1, 2}, concurrency, func(job int) error {
			called = true
			return nil
		})
		if err == nil {
			t.Errorf("Expected error for maxConcurrent=%d, got nil", concurrency)
		}
		if called {
			t.Errorf("Expected workerFunc not to be called for maxConcurrent=%d", concurrency)
		}
	}
}

func TestRunWorkerPool_ClampsWorkerCount(t *testing.T) {
	t.Run("enforces maxConcurrent when jobs exceed limit", func(t *testing.T) {
		jobs := []int{1, 2, 3, 4, 5, 6}
		var active atomic.Int32
		var maxObserved atomic.Int32

		err := runWorkerPool(context.Background(), jobs, 2, func(job int) error {
			cur := active.Add(1)
			for {
				prev := maxObserved.Load()
				if cur <= prev || maxObserved.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			active.Add(-1)
			return nil
		})
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if maxObserved.Load() > 2 {
			t.Errorf("Expected at most 2 concurrent workers, observed %d", maxObserved.Load())
		}
	})

	t.Run("clamps spawned goroutines to job count", func(t *testing.T) {
		jobs := []int{1, 2}
		started := make(chan struct{}, len(jobs))
		release := make(chan struct{})
		beforeGoroutines := runtime.NumGoroutine()

		done := make(chan error, 1)
		go func() {
			done <- runWorkerPool(context.Background(), jobs, 200, func(job int) error {
				started <- struct{}{}
				<-release
				return nil
			})
		}()

		for range len(jobs) {
			<-started
		}
		duringGoroutines := runtime.NumGoroutine()
		close(release)

		if err := <-done; err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if delta := duringGoroutines - beforeGoroutines; delta > 20 {
			t.Errorf("Expected worker pool to clamp goroutines to %d jobs, but goroutines grew by %d", len(jobs), delta)
		}
	})
}

func TestBackupAndRestore_RejectsNonPositiveConcurrencyUpfront(t *testing.T) {
	// Nil S3 client proves validation rejects before any S3 network calls.
	backup := &s3Backup{}
	emptyDir := t.TempDir()

	for _, concurrency := range []int{0, -1} {
		if err := backup.BackupDirectories(context.Background(), emptyDir, "bucket", concurrency, nil); err == nil {
			t.Errorf("BackupDirectories(maxConcurrent=%d) on empty dir: expected error, got nil", concurrency)
		}
		if err := backup.RestoreDirectories(context.Background(), "bucket", emptyDir, RestoreFilter{}, concurrency, nil); err == nil {
			t.Errorf("RestoreDirectories(maxConcurrent=%d): expected error before S3 call, got nil", concurrency)
		}
	}
}

func TestRunWorkerPool_ContextCancelled(t *testing.T) {
	t.Run("pre-cancelled context skips all jobs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		var ran atomic.Int32
		err := runWorkerPool(ctx, []int{1, 2, 3, 4, 5}, 2, func(job int) error {
			ran.Add(1)
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Expected context.Canceled error, got: %v", err)
		}
		if ran.Load() != 0 {
			t.Errorf("Expected 0 jobs executed, got %d", ran.Load())
		}
		if count := strings.Count(err.Error(), context.Canceled.Error()); count != 1 {
			t.Errorf("Expected concise single context.Canceled error, got %d occurrences: %v", count, err)
		}
	})

	t.Run("cancellation mid-run skips remaining jobs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var ran atomic.Int32
		err := runWorkerPool(ctx, []int{1, 2, 3, 4}, 1, func(job int) error {
			ran.Add(1)
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Expected context.Canceled error, got: %v", err)
		}
		if ran.Load() != 1 {
			t.Errorf("Expected only 1 job executed before cancellation, got %d", ran.Load())
		}
		if count := strings.Count(err.Error(), context.Canceled.Error()); count != 1 {
			t.Errorf("Expected concise single context.Canceled error, got %d occurrences: %v", count, err)
		}
	})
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
			name:     "single-digit month",
			key:      "2023 6 June 15 vacation (10 images, 5 videos).tar.gz",
			filter:   RestoreFilter{FromYear: 2023, FromMonth: 6, ToYear: 2023, ToMonth: 6},
			expected: true,
		},
		{
			name:     "invalid key format",
			key:      "invalid",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "missing tar.gz suffix",
			key:      "2023 06 June 15 vacation.zip",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "unsafe directory name with slash",
			key:      "sub/2023 06 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "too few fields",
			key:      "2023 (5 images).tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "three-digit year rejected",
			key:      "202 06 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "five-digit year rejected",
			key:      "20234 06 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "non-numeric year rejected",
			key:      "202a 06 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "zero year rejected",
			key:      "0000 06 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "month zero rejected",
			key:      "2023 00 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "month thirteen rejected",
			key:      "2023 13 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "three-digit month rejected",
			key:      "2023 006 June 15 vacation.tar.gz",
			filter:   RestoreFilter{},
			expected: false,
		},
		{
			name:     "non-numeric month rejected",
			key:      "2023 06a June 15 vacation.tar.gz",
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
		{
			name:     "missing tar.gz suffix",
			key:      "vacation",
			expected: "",
		},
		{
			name:     "wrong extension",
			key:      "vacation.zip",
			expected: "",
		},
		{
			name:     "empty before suffix",
			key:      ".tar.gz",
			expected: "",
		},
		{
			name:     "empty before counts suffix",
			key:      " (1 images).tar.gz",
			expected: "",
		},
		{
			name:     "single dot",
			key:      "..tar.gz",
			expected: "",
		},
		{
			name:     "double dot",
			key:      "...tar.gz",
			expected: "",
		},
		{
			name:     "forward slash",
			key:      "nested/vacation.tar.gz",
			expected: "",
		},
		{
			name:     "path traversal",
			key:      "../vacation.tar.gz",
			expected: "",
		},
		{
			name:     "backslash",
			key:      `nested\vacation.tar.gz`,
			expected: "",
		},
		{
			name:     "colon or drive letter",
			key:      "C:vacation.tar.gz",
			expected: "",
		},
		{
			name:     "NUL byte",
			key:      "vac\x00ation.tar.gz",
			expected: "",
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
	gmt := time.FixedZone("GMT", 0)
	future := time.Now().In(gmt).Add(24 * time.Hour).Format(time.RFC1123)
	past := time.Now().In(gmt).Add(-24 * time.Hour).Format(time.RFC1123)

	tests := []struct {
		name     string
		header   *string
		expected archiveState
	}{
		{"nil header", nil, archiveStateArchived},
		{"empty header", stringPtr(""), archiveStateArchived},
		{"thawing", stringPtr(`ongoing-request="true"`), archiveStateThawing},
		{"ready with future expiry", stringPtr(fmt.Sprintf(`ongoing-request="false", expiry-date="%s"`, future)), archiveStateReady},
		{"expired date treated as archived", stringPtr(fmt.Sprintf(`ongoing-request="false", expiry-date="%s"`, past)), archiveStateArchived},
		{"missing expiry-date", stringPtr(`ongoing-request="false"`), archiveStateArchived},
		{"unterminated expiry-date quote", stringPtr(`ongoing-request="false", expiry-date="Fri, 01 Jan 2099 00:00:00 GMT`), archiveStateArchived},
		{"malformed expiry-date", stringPtr(`ongoing-request="false", expiry-date="not-a-valid-date"`), archiveStateArchived},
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

type tarTestEntry struct {
	header *tar.Header
	body   []byte
}

func buildTarGzBytes(t *testing.T, entries []tarTestEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzWriter := gzip.NewWriter(&buf)
	tarWriter := tar.NewWriter(gzWriter)
	for _, e := range entries {
		hdr := *e.header
		if hdr.Typeflag == tar.TypeReg && hdr.Size == 0 {
			hdr.Size = int64(len(e.body))
		}
		if err := tarWriter.WriteHeader(&hdr); err != nil {
			t.Fatalf("Failed to write tar header %q: %v", hdr.Name, err)
		}
		if len(e.body) > 0 {
			if _, err := tarWriter.Write(e.body); err != nil {
				t.Fatalf("Failed to write tar body %q: %v", hdr.Name, err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("Failed to close tar writer: %v", err)
	}
	if err := gzWriter.Close(); err != nil {
		t.Fatalf("Failed to close gzip writer: %v", err)
	}
	return buf.Bytes()
}

func writeTarGzFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatalf("Failed to write archive file: %v", err)
	}
	return p
}

func TestExtract_ValidateTarEntryName(t *testing.T) {
	validTests := []struct {
		name     string
		input    string
		expected string
	}{
		{"simple directory", "vacation", "vacation"},
		{"directory with trailing slash", "vacation/", "vacation"},
		{"nested file", "vacation/photos/img.jpg", filepath.Join("vacation", "photos", "img.jpg")},
		{"dot-slash prefix", "./vacation/img.jpg", filepath.Join("vacation", "img.jpg")},
		{"duplicate slash", "vacation//img.jpg", filepath.Join("vacation", "img.jpg")},
	}
	for _, tt := range validTests {
		t.Run("valid_"+tt.name, func(t *testing.T) {
			got, err := validateTarEntryName(tt.input)
			if err != nil {
				t.Fatalf("Expected no error for %q, got: %v", tt.input, err)
			}
			if got != tt.expected {
				t.Errorf("validateTarEntryName(%q) = %q, expected %q", tt.input, got, tt.expected)
			}
		})
	}

	invalidInputs := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"NUL byte", "dir/file\x00.jpg"},
		{"backslash", `dir\file.jpg`},
		{"absolute path", "/etc/passwd"},
		{"parent traversal", "../escape.txt"},
		{"nested parent traversal", "dir/../../escape.txt"},
		{"internal parent segment", "dir/../other.txt"},
		{"single dot", "."},
		{"dot slash", "./"},
	}
	for _, tt := range invalidInputs {
		t.Run("invalid_"+tt.name, func(t *testing.T) {
			if got, err := validateTarEntryName(tt.input); err == nil {
				t.Errorf("Expected error for %q, got clean path %q", tt.input, got)
			}
		})
	}
}

func TestExtract_MkdirAllInRoot(t *testing.T) {
	tmpDir := t.TempDir()
	outsideDir := t.TempDir()
	root, err := os.OpenRoot(tmpDir)
	if err != nil {
		t.Fatalf("Failed to open root: %v", err)
	}
	defer root.Close()

	// Empty and "." are no-ops
	if err := mkdirAllInRoot(root, "", 0o755); err != nil {
		t.Errorf("Expected nil for empty dir, got: %v", err)
	}
	if err := mkdirAllInRoot(root, ".", 0o755); err != nil {
		t.Errorf("Expected nil for dot dir, got: %v", err)
	}

	// Nested directory creation and idempotent re-creation
	if err := mkdirAllInRoot(root, "a/b/c", 0o755); err != nil {
		t.Fatalf("Expected nested mkdir to succeed, got: %v", err)
	}
	if err := mkdirAllInRoot(root, "a/b/c", 0o755); err != nil {
		t.Fatalf("Expected idempotent mkdir to succeed, got: %v", err)
	}

	// Existing regular file in path fails
	if err := os.WriteFile(filepath.Join(tmpDir, "file_blocker"), []byte("x"), 0o644); err != nil {
		t.Fatalf("Failed to create blocker file: %v", err)
	}
	if err := mkdirAllInRoot(root, "file_blocker/sub", 0o755); err == nil {
		t.Error("Expected error when path component is a regular file")
	}

	// Pre-existing symlink pointing outside root fails
	t.Run("pre-existing symlink", func(t *testing.T) {
		if err := os.Symlink(outsideDir, filepath.Join(tmpDir, "sym_escape")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("skipping symlink test on Windows: %v", err)
			}
			t.Fatalf("Failed to create symlink: %v", err)
		}
		if err := mkdirAllInRoot(root, "sym_escape/sub", 0o755); err == nil {
			t.Error("Expected error when path component is a symlink")
		}
	})

	// Non-ErrExist error (e.g. parent traversal rejected by os.Root)
	if err := mkdirAllInRoot(root, "../outside", 0o755); err == nil {
		t.Error("Expected error for invalid path outside root")
	}
}

func TestExtractTarGz_ValidAndMetadata(t *testing.T) {
	backup := &s3Backup{}
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("Failed to create targetDir: %v", err)
	}

	wantModTime := time.Date(2023, 6, 15, 12, 30, 0, 0, time.UTC)
	archiveData := buildTarGzBytes(t, []tarTestEntry{
		{
			header: &tar.Header{
				Name:     "album/",
				Typeflag: tar.TypeDir,
				Mode:     0o755,
			},
		},
		{
			header: &tar.Header{
				Name:     "album/photo.jpg",
				Typeflag: tar.TypeReg,
				Mode:     0o4750, // setuid bit must be stripped -> 0o750
				ModTime:  wantModTime,
			},
			body: []byte("image-bytes"),
		},
		{
			header: &tar.Header{
				Name:     "album/sub/default_mode.txt",
				Typeflag: tar.TypeReg,
				Mode:     0, // zero mode must default to 0o644
			},
			body: []byte("hello"),
		},
		{
			header: &tar.Header{
				Name:     "top_level.txt",
				Typeflag: tar.TypeReg,
				Mode:     0o600,
			},
			body: []byte("top"),
		},
	})
	archivePath := writeTarGzFile(t, tmpDir, "valid.tar.gz", archiveData)

	if err := backup.extractTarGz(archivePath, targetDir); err != nil {
		t.Fatalf("extractTarGz failed: %v", err)
	}

	// Verify content, masked mode, and restored ModTime
	photoPath := filepath.Join(targetDir, "album", "photo.jpg")
	gotBytes, err := os.ReadFile(photoPath)
	if err != nil || string(gotBytes) != "image-bytes" {
		t.Fatalf("Unexpected photo content: %q, err=%v", string(gotBytes), err)
	}
	info, err := os.Stat(photoPath)
	if err != nil {
		t.Fatalf("Failed to stat photo.jpg: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o750 {
			t.Errorf("Expected mode 0750, got %o", info.Mode().Perm())
		}
		if info.Mode()&os.ModeSetuid != 0 {
			t.Errorf("Expected setuid bit to be stripped, got mode %v", info.Mode())
		}
	}
	if !info.ModTime().UTC().Equal(wantModTime) {
		t.Errorf("Expected ModTime %v, got %v", wantModTime, info.ModTime().UTC())
	}

	// Verify zero mode defaulted to 0o644
	defaultPath := filepath.Join(targetDir, "album", "sub", "default_mode.txt")
	defInfo, err := os.Stat(defaultPath)
	if err != nil {
		t.Fatalf("Failed to stat default_mode.txt: %v", err)
	}
	if runtime.GOOS != "windows" && defInfo.Mode().Perm() != 0o644 {
		t.Errorf("Expected default mode 0644, got %o", defInfo.Mode().Perm())
	}

	// Verify top-level file with 0o600
	topInfo, err := os.Stat(filepath.Join(targetDir, "top_level.txt"))
	if err != nil {
		t.Fatalf("Failed to stat top_level.txt: %v", err)
	}
	if runtime.GOOS != "windows" && topInfo.Mode().Perm() != 0o600 {
		t.Errorf("Expected mode 0600, got %o", topInfo.Mode().Perm())
	}
}

func TestExtractTarGz_RejectsUnsafeEntries(t *testing.T) {
	backup := &s3Backup{}

	tests := []struct {
		name    string
		entries []tarTestEntry
	}{
		{
			name: "tar-slip parent traversal",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: "../escaped.txt", Typeflag: tar.TypeReg, Mode: 0o644},
					body:   []byte("pwned"),
				},
			},
		},
		{
			name: "absolute path",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: "/tmp/escaped.txt", Typeflag: tar.TypeReg, Mode: 0o644},
					body:   []byte("pwned"),
				},
			},
		},
		{
			name: "backslash path",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: `dir\escaped.txt`, Typeflag: tar.TypeReg, Mode: 0o644},
					body:   []byte("pwned"),
				},
			},
		},
		{
			name: "symlink entry",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: "album/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
				},
			},
		},
		{
			name: "hard link entry",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: "album/hardlink", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"},
				},
			},
		},
		{
			name: "unsupported FIFO entry",
			entries: []tarTestEntry{
				{
					header: &tar.Header{Name: "album/pipe", Typeflag: tar.TypeFifo, Mode: 0o644},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			targetDir := filepath.Join(tmpDir, "out")
			if err := os.MkdirAll(targetDir, 0o755); err != nil {
				t.Fatalf("Failed to create targetDir: %v", err)
			}

			archiveData := buildTarGzBytes(t, tt.entries)
			archivePath := writeTarGzFile(t, tmpDir, "evil.tar.gz", archiveData)

			if err := backup.extractTarGz(archivePath, targetDir); err == nil {
				t.Errorf("Expected error for %s, got nil", tt.name)
			}
			if _, err := os.Stat(filepath.Join(tmpDir, "escaped.txt")); !os.IsNotExist(err) {
				t.Error("Escape file must not be created outside targetDir")
			}
		})
	}

	t.Run("pre-existing symlink escape inside targetDir", func(t *testing.T) {
		tmpDir := t.TempDir()
		outsideDir := t.TempDir()
		targetDir := filepath.Join(tmpDir, "out")
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			t.Fatalf("Failed to create targetDir: %v", err)
		}

		// Symlink directory pointing outside targetDir
		if err := os.Symlink(outsideDir, filepath.Join(targetDir, "album")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("Skipping symlink test on Windows without privileges: %v", err)
			}
			t.Fatalf("Failed to create symlink: %v", err)
		}

		archiveData := buildTarGzBytes(t, []tarTestEntry{
			{
				header: &tar.Header{Name: "album/escaped.txt", Typeflag: tar.TypeReg, Mode: 0o644},
				body:   []byte("pwned"),
			},
		})
		archivePath := writeTarGzFile(t, tmpDir, "sym.tar.gz", archiveData)

		if err := backup.extractTarGz(archivePath, targetDir); err == nil {
			t.Fatal("Expected error when extracting through pre-existing symlink")
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "escaped.txt")); !os.IsNotExist(err) {
			t.Error("File must not be written through symlink outside targetDir")
		}
	})

	t.Run("pre-existing file symlink inside targetDir", func(t *testing.T) {
		tmpDir := t.TempDir()
		outsideFile := filepath.Join(t.TempDir(), "victim.txt")
		if err := os.WriteFile(outsideFile, []byte("original"), 0o644); err != nil {
			t.Fatalf("Failed to create outsideFile: %v", err)
		}
		targetDir := filepath.Join(tmpDir, "out")
		if err := os.MkdirAll(filepath.Join(targetDir, "album"), 0o755); err != nil {
			t.Fatalf("Failed to create targetDir: %v", err)
		}
		if err := os.Symlink(outsideFile, filepath.Join(targetDir, "album", "target.txt")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("Skipping symlink test on Windows without privileges: %v", err)
			}
			t.Fatalf("Failed to create symlink: %v", err)
		}

		archiveData := buildTarGzBytes(t, []tarTestEntry{
			{
				header: &tar.Header{Name: "album/target.txt", Typeflag: tar.TypeReg, Mode: 0o644},
				body:   []byte("overwritten"),
			},
		})
		archivePath := writeTarGzFile(t, tmpDir, "symfile.tar.gz", archiveData)

		if err := backup.extractTarGz(archivePath, targetDir); err == nil {
			t.Fatal("Expected error when overwriting pre-existing symlink")
		}
		got, err := os.ReadFile(outsideFile)
		if err != nil || string(got) != "original" {
			t.Errorf("Outside file was modified: %q, err=%v", string(got), err)
		}
	})
}

func TestExtractTarGz_TrailingGzipCorruption(t *testing.T) {
	backup := &s3Backup{}
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("Failed to create targetDir: %v", err)
	}

	archiveData := buildTarGzBytes(t, []tarTestEntry{
		{
			header: &tar.Header{Name: "album/", Typeflag: tar.TypeDir, Mode: 0o755},
		},
		{
			header: &tar.Header{Name: "album/photo.jpg", Typeflag: tar.TypeReg, Mode: 0o644},
			body:   []byte("valid payload bytes"),
		},
	})

	// Flip a byte in the trailing 8-byte gzip CRC32/ISIZE footer
	corrupted := append([]byte(nil), archiveData...)
	corrupted[len(corrupted)-5] ^= 0xff

	archivePath := writeTarGzFile(t, tmpDir, "corrupt_crc.tar.gz", corrupted)
	err := backup.extractTarGz(archivePath, targetDir)
	if err == nil {
		t.Fatal("Expected error for corrupted trailing gzip CRC32/ISIZE, got nil")
	}
	if !errors.Is(err, gzip.ErrChecksum) {
		t.Errorf("Expected gzip.ErrChecksum, got: %v", err)
	}
}

func TestExtractTarGz_ErrorPaths(t *testing.T) {
	backup := &s3Backup{}
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("Failed to create targetDir: %v", err)
	}

	// Missing archive file
	if err := backup.extractTarGz(filepath.Join(tmpDir, "missing.tar.gz"), targetDir); err == nil {
		t.Error("Expected error for missing archive file")
	}

	// Not a gzip file
	notGzip := writeTarGzFile(t, tmpDir, "plain.tar.gz", []byte("not gzip data"))
	if err := backup.extractTarGz(notGzip, targetDir); err == nil {
		t.Error("Expected error for non-gzip file")
	}

	// Non-existent targetDir fails os.OpenRoot
	validData := buildTarGzBytes(t, []tarTestEntry{
		{header: &tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755}},
	})
	validArchive := writeTarGzFile(t, tmpDir, "valid.tar.gz", validData)
	if err := backup.extractTarGz(validArchive, filepath.Join(tmpDir, "does-not-exist")); err == nil {
		t.Error("Expected error for non-existent targetDir")
	}

	// Corrupt tar header inside valid gzip stream
	var corruptTarBuf bytes.Buffer
	gzw := gzip.NewWriter(&corruptTarBuf)
	_, _ = gzw.Write(bytes.Repeat([]byte("X"), 512))
	_ = gzw.Close()
	corruptTarPath := writeTarGzFile(t, tmpDir, "corrupt_tar.tar.gz", corruptTarBuf.Bytes())
	if err := backup.extractTarGz(corruptTarPath, targetDir); err == nil {
		t.Error("Expected error for corrupt tar header")
	}

	// Truncated file payload inside valid gzip stream (io.Copy error)
	var truncBuf bytes.Buffer
	gzw2 := gzip.NewWriter(&truncBuf)
	tw2 := tar.NewWriter(gzw2)
	_ = tw2.WriteHeader(&tar.Header{Name: "trunc/file.bin", Typeflag: tar.TypeReg, Mode: 0o644, Size: 100})
	_, _ = tw2.Write([]byte("short"))
	// Close gzip directly without finishing the remaining 95 bytes of the tar entry
	_ = gzw2.Close()
	truncPath := writeTarGzFile(t, tmpDir, "trunc.tar.gz", truncBuf.Bytes())
	outTrunc := filepath.Join(tmpDir, "out_trunc")
	_ = os.MkdirAll(outTrunc, 0o755)
	if err := backup.extractTarGz(truncPath, outTrunc); err == nil {
		t.Error("Expected error for truncated tar entry payload")
	}

	// Directory entry colliding with existing regular file (mkdirAllInRoot error on TypeDir)
	dirCollideData := buildTarGzBytes(t, []tarTestEntry{
		{header: &tar.Header{Name: "item", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("f")},
		{header: &tar.Header{Name: "item/", Typeflag: tar.TypeDir, Mode: 0o755}},
	})
	dirCollidePath := writeTarGzFile(t, tmpDir, "dir_collide.tar.gz", dirCollideData)
	outDirCollide := filepath.Join(tmpDir, "out_dir_collide")
	_ = os.MkdirAll(outDirCollide, 0o755)
	if err := backup.extractTarGz(dirCollidePath, outDirCollide); err == nil {
		t.Error("Expected error when tar directory entry collides with regular file")
	}

	// Regular file entry whose parent is a regular file (mkdirAllInRoot error on TypeReg)
	fileParentCollideData := buildTarGzBytes(t, []tarTestEntry{
		{header: &tar.Header{Name: "item", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("f")},
		{header: &tar.Header{Name: "item/child.txt", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("c")},
	})
	fileParentCollidePath := writeTarGzFile(t, tmpDir, "file_parent_collide.tar.gz", fileParentCollideData)
	outFileParent := filepath.Join(tmpDir, "out_file_parent")
	_ = os.MkdirAll(outFileParent, 0o755)
	if err := backup.extractTarGz(fileParentCollidePath, outFileParent); err == nil {
		t.Error("Expected error when regular file parent is a regular file")
	}

	// Valid PAX global extended header must be skipped cleanly
	paxArchiveData := buildTarGzBytes(t, []tarTestEntry{
		{
			header: &tar.Header{
				Name:       "pax_global_header",
				Typeflag:   tar.TypeXGlobalHeader,
				PAXRecords: map[string]string{"comment": "git-archive"},
			},
		},
		{
			header: &tar.Header{Name: "pax_dir/", Typeflag: tar.TypeDir, Mode: 0o755},
		},
		{
			header: &tar.Header{Name: "pax_dir/ok.txt", Typeflag: tar.TypeReg, Mode: 0o644},
			body:   []byte("pax-ok"),
		},
	})
	paxPath := writeTarGzFile(t, tmpDir, "pax.tar.gz", paxArchiveData)
	outPax := filepath.Join(tmpDir, "out_pax")
	_ = os.MkdirAll(outPax, 0o755)
	if err := backup.extractTarGz(paxPath, outPax); err != nil {
		t.Fatalf("Expected PAX global header archive to extract cleanly, got: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(outPax, "pax_dir", "ok.txt")); err != nil || string(got) != "pax-ok" {
		t.Errorf("Unexpected PAX extracted content: %q, err=%v", string(got), err)
	}

	// Duplicate regular file entries must fail with os.ErrExist via os.O_EXCL
	dupData := buildTarGzBytes(t, []tarTestEntry{
		{header: &tar.Header{Name: "dup/file.txt", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("first")},
		{header: &tar.Header{Name: "dup/file.txt", Typeflag: tar.TypeReg, Mode: 0o644}, body: []byte("second")},
	})
	dupPath := writeTarGzFile(t, tmpDir, "dup.tar.gz", dupData)
	outDup := filepath.Join(tmpDir, "out_dup")
	_ = os.MkdirAll(outDup, 0o755)
	if err := backup.extractTarGz(dupPath, outDup); !errors.Is(err, os.ErrExist) {
		t.Errorf("Expected os.ErrExist for duplicate tar entries, got: %v", err)
	}

	// Concatenated second gzip stream after archive EOF must be rejected
	concatData := append(append([]byte(nil), validData...), validData...)
	concatPath := writeTarGzFile(t, tmpDir, "concat.tar.gz", concatData)
	outConcat := filepath.Join(tmpDir, "out_concat")
	_ = os.MkdirAll(outConcat, 0o755)
	if err := backup.extractTarGz(concatPath, outConcat); err == nil {
		t.Error("Expected error for concatenated trailing gzip member")
	}
}

func TestExtractDirNameFromKey_ParenthesesAndFullKeyValidation(t *testing.T) {
	backup := &s3Backup{}

	// Renamed directory containing parentheses must keep its full name when counts suffix is stripped
	got := backup.extractDirNameFromKey("2023 06 June 15 Rome (Day 1) (10 images, 0 videos, 0 live videos).tar.gz")
	if want := "2023 06 June 15 Rome (Day 1)"; got != want {
		t.Errorf("Expected %q, got %q", want, got)
	}
	gotNoLive := backup.extractDirNameFromKey("2023 06 June 15 Rome (Day 1) (10 images, 2 videos).tar.gz")
	if want := "2023 06 June 15 Rome (Day 1)"; gotNoLive != want {
		t.Errorf("Expected %q, got %q", want, gotNoLive)
	}
	gotPlain := backup.extractDirNameFromKey("2023 06 June 15 Rome (Day 1).tar.gz")
	if want := "2023 06 June 15 Rome (Day 1)"; gotPlain != want {
		t.Errorf("Expected %q, got %q", want, gotPlain)
	}

	// Keys containing " (" before a path separator or traversal must be rejected on the full key
	unsafeKeys := []string{
		"2023 06 June 15 (archive)/sub/file.tar.gz",
		"2023 06 June 15 (../evil)/x.tar.gz",
		"2023 06 June 15 (a)\\b.tar.gz",
		"2023 06 June 15 (a):b.tar.gz",
	}
	for _, k := range unsafeKeys {
		if name := backup.extractDirNameFromKey(k); name != "" {
			t.Errorf("extractDirNameFromKey(%q) = %q, expected empty string", k, name)
		}
		if backup.matchesFilter(k, RestoreFilter{}) {
			t.Errorf("matchesFilter(%q) = true, expected false", k)
		}
	}

	// Sub-1000 years must be rejected by matchesFilter
	if backup.matchesFilter("0999 06 June 15 (1 images, 0 videos).tar.gz", RestoreFilter{}) {
		t.Error("Expected year < 1000 to be rejected by matchesFilter")
	}
}

func TestRestore_UpfrontTargetDirAndDanglingSymlinkChecks(t *testing.T) {
	// Nil client proves upfront checks fail before making any S3 network call.
	backup := &s3Backup{}
	tmpDir := t.TempDir()

	// Non-existent targetDir fails upfront in RestoreDirectories and restoreObject
	missingDir := filepath.Join(tmpDir, "missing")
	if err := backup.RestoreDirectories(context.Background(), "bucket", missingDir, RestoreFilter{}, 2, nil); err == nil {
		t.Error("Expected RestoreDirectories to reject non-existent targetDir")
	}
	if err := backup.restoreObject(context.Background(), "bucket", missingDir, "2024 01 January 01.tar.gz"); err == nil {
		t.Error("Expected restoreObject to reject non-existent targetDir")
	}

	// File as targetDir fails upfront
	fileTarget := filepath.Join(tmpDir, "not-a-dir")
	if err := os.WriteFile(fileTarget, []byte("x"), 0o644); err != nil {
		t.Fatalf("Failed to write fileTarget: %v", err)
	}
	if err := backup.RestoreDirectories(context.Background(), "bucket", fileTarget, RestoreFilter{}, 2, nil); err == nil {
		t.Error("Expected RestoreDirectories to reject file targetDir")
	}
	if err := backup.restoreObject(context.Background(), "bucket", fileTarget, "2024 01 January 01.tar.gz"); err == nil {
		t.Error("Expected restoreObject to reject file targetDir")
	}

	// Pre-existing dangling symlink at targetPath is caught by os.Lstat before GetObject
	targetDir := filepath.Join(tmpDir, "restore_out")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("Failed to create targetDir: %v", err)
	}
	dangling := filepath.Join(targetDir, "2024 01 January 01")
	if err := os.Symlink(filepath.Join(tmpDir, "nowhere"), dangling); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("Skipping symlink test on Windows without privileges: %v", err)
		}
		t.Fatalf("Failed to create dangling symlink: %v", err)
	}
	if err := backup.restoreObject(context.Background(), "bucket", targetDir, "2024 01 January 01 (1 images, 0 videos).tar.gz"); err == nil || !strings.Contains(err.Error(), "directory already exists") {
		t.Errorf("Expected directory already exists error for dangling symlink, got: %v", err)
	}
}

func TestS3Backup_CalculateArchiveChecksums(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "archive.tar.gz")
	content := []byte("deterministic archive payload")
	if err := os.WriteFile(filePath, content, 0o644); err != nil {
		t.Fatalf("Failed to write archive file: %v", err)
	}

	backup := &s3Backup{}
	cs, err := backup.calculateArchiveChecksums(filePath)
	if err != nil {
		t.Fatalf("calculateArchiveChecksums failed: %v", err)
	}
	if cs.size != int64(len(content)) {
		t.Errorf("Expected size %d, got %d", len(content), cs.size)
	}
	if len(cs.md5Hex) != 32 {
		t.Errorf("Expected 32-char MD5 hex, got %q", cs.md5Hex)
	}
	if len(cs.sha256Hex) != 64 {
		t.Errorf("Expected 64-char SHA-256 hex, got %q", cs.sha256Hex)
	}
	if cs.sha256Base64 == "" {
		t.Error("Expected non-empty base64 SHA-256 checksum")
	}

	if _, err := backup.calculateArchiveChecksums(filepath.Join(tmpDir, "missing.tar.gz")); err == nil {
		t.Error("Expected error for missing file")
	}
}

func TestS3Backup_VerifyRemoteObjectHash(t *testing.T) {
	backup := &s3Backup{}
	local := archiveChecksums{
		md5Hex:    "0123456789abcdef0123456789abcdef",
		sha256Hex: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}

	t.Run("matches pics-sha256 metadata case-insensitively", func(t *testing.T) {
		head := &s3.HeadObjectOutput{
			Metadata: map[string]string{"Pics-SHA256": "  " + strings.ToUpper(local.sha256Hex) + "  "},
			ETag:     stringPtr(`"not-even-md5-99"`),
		}
		if err := backup.verifyRemoteObjectHash("a.tar.gz", local, head); err != nil {
			t.Errorf("Expected match via metadata, got: %v", err)
		}
	})

	t.Run("rejects mismatched pics-sha256 metadata", func(t *testing.T) {
		head := &s3.HeadObjectOutput{
			Metadata: map[string]string{metadataSHA256Key: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		}
		err := backup.verifyRemoteObjectHash("a.tar.gz", local, head)
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Errorf("Expected hash mismatch, got: %v", err)
		}
	})

	t.Run("rejects missing ETag when metadata is absent", func(t *testing.T) {
		head := &s3.HeadObjectOutput{}
		err := backup.verifyRemoteObjectHash("a.tar.gz", local, head)
		if err == nil || !strings.Contains(err.Error(), "ETag is missing") {
			t.Errorf("Expected missing ETag error, got: %v", err)
		}
	})

	t.Run("rejects non-hex ETag when metadata is absent", func(t *testing.T) {
		head := &s3.HeadObjectOutput{ETag: stringPtr(`"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"`)}
		err := backup.verifyRemoteObjectHash("a.tar.gz", local, head)
		if err == nil || !strings.Contains(err.Error(), "cannot verify existing S3 object") {
			t.Errorf("Expected unverifiable ETag error, got: %v", err)
		}
	})

	t.Run("accepts legacy plain MD5 ETag match", func(t *testing.T) {
		head := &s3.HeadObjectOutput{ETag: stringPtr(`"` + strings.ToUpper(local.md5Hex) + `"`)}
		if err := backup.verifyRemoteObjectHash("a.tar.gz", local, head); err != nil {
			t.Errorf("Expected legacy MD5 match, got: %v", err)
		}
	})
}

func TestComputeMultipartPartSize(t *testing.T) {
	t.Run("uses default part size when preferred is zero", func(t *testing.T) {
		got, err := computeMultipartPartSize(200*1024*1024, 0)
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if got != defaultMultipartPartSize {
			t.Errorf("Expected %d, got %d", defaultMultipartPartSize, got)
		}
	})

	t.Run("scales part size up for archives exceeding 10000 default parts", func(t *testing.T) {
		// 1 TiB archive exceeds 10,000 * 64 MiB (~640 GiB) and must scale part size up.
		oneTiB := int64(1024) * 1024 * 1024 * 1024
		got, err := computeMultipartPartSize(oneTiB, defaultMultipartPartSize)
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if got <= defaultMultipartPartSize {
			t.Errorf("Expected part size > %d, got %d", defaultMultipartPartSize, got)
		}
		if (oneTiB+got-1)/got > maxMultipartParts {
			t.Errorf("Part count exceeds %d for part size %d", maxMultipartParts, got)
		}
	})

	t.Run("accepts exact 5 TiB S3 maximum object size", func(t *testing.T) {
		got, err := computeMultipartPartSize(maxS3ObjectSize, defaultMultipartPartSize)
		if err != nil {
			t.Fatalf("Expected 5 TiB to succeed, got: %v", err)
		}
		if (maxS3ObjectSize+got-1)/got > maxMultipartParts {
			t.Errorf("Part count exceeds %d", maxMultipartParts)
		}
	})

	t.Run("rejects archive larger than 5 TiB", func(t *testing.T) {
		if _, err := computeMultipartPartSize(maxS3ObjectSize+1, defaultMultipartPartSize); err == nil {
			t.Error("Expected error for archive > 5 TiB")
		}
	})

	t.Run("rejects preferred part size above 5 GiB", func(t *testing.T) {
		if _, err := computeMultipartPartSize(1024, maxMultipartPartSize+1); err == nil {
			t.Error("Expected error for preferred part size > 5 GiB")
		}
	})

	t.Run("effective defaults on zero-value s3Backup", func(t *testing.T) {
		b := &s3Backup{}
		if b.effectiveMultipartThreshold() != defaultMultipartThreshold {
			t.Errorf("Unexpected default threshold: %d", b.effectiveMultipartThreshold())
		}
		if b.effectiveMultipartPartSize() != defaultMultipartPartSize {
			t.Errorf("Unexpected default part size: %d", b.effectiveMultipartPartSize())
		}
	})
}
