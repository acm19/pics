package pics

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Helper functions

func createTestFileWithTime(t *testing.T, dir, filename string, modTime time.Time) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)
	if err := os.WriteFile(filePath, []byte("test content"), 0644); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}
	if err := os.Chtimes(filePath, modTime, modTime); err != nil {
		t.Fatalf("Failed to set file times: %v", err)
	}
	return filePath
}

func assertTimeEqual(t *testing.T, expected, actual time.Time) {
	t.Helper()
	// Compare with truncation to second precision (file systems may not preserve nanoseconds)
	if !actual.Truncate(time.Second).Equal(expected.Truncate(time.Second)) {
		t.Errorf("Expected time %v, got %v", expected, actual)
	}
}

func TestModTimeExtractor_GetFileDate(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a file with specific modification time
	testTime := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	testFile := createTestFileWithTime(t, tmpDir, "test.txt", testTime)

	// Test the extractor
	extractor := newModTimeExtractor()
	result, err := extractor.getFileDate(testFile)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Verify the modification time is correct
	assertTimeEqual(t, testTime, result)
}

func TestModTimeExtractor_GetFileDate_NonexistentFile(t *testing.T) {
	extractor := newModTimeExtractor()
	_, err := extractor.getFileDate("/nonexistent/file.txt")

	if err == nil {
		t.Error("Expected error for nonexistent file, got nil")
	}
}

func TestModTimeExtractor_Name(t *testing.T) {
	extractor := newModTimeExtractor()
	if extractor.name() != "ModTime" {
		t.Errorf("Expected name 'ModTime', got '%s'", extractor.name())
	}
}

func TestExifDateExtractor_Name(t *testing.T) {
	extractor := newExifDateExtractor(createTestExiftool(t))
	if extractor.name() != "EXIF" {
		t.Errorf("Expected name 'EXIF', got '%s'", extractor.name())
	}
}

func TestAggregatedFileDateExtractor_FallbackToModTime(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a file without EXIF data
	testTime := time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC)
	testFile := createTestFileWithTime(t, tmpDir, "test.txt", testTime)

	// Test the aggregated extractor
	extractor := NewFileDateExtractor(createTestExiftool(t))
	result, err := extractor.GetFileDate(testFile)

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	// Should fall back to ModTime since there's no EXIF data
	assertTimeEqual(t, testTime, result)
}

func TestAggregatedFileDateExtractor_NonexistentFile(t *testing.T) {
	extractor := NewFileDateExtractor(createTestExiftool(t))
	_, err := extractor.GetFileDate("/nonexistent/file.txt")

	if err == nil {
		t.Error("Expected error for nonexistent file, got nil")
	}
}

func TestAggregatedFileDateExtractor_ExtractorOrder(t *testing.T) {
	// Create a mock extractor that always succeeds
	successExtractor := &mockExtractor{
		returnDate: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
		returnErr:  nil,
		nameStr:    "Success",
	}

	// Create a mock extractor that always fails
	failExtractor := &mockExtractor{
		returnErr: os.ErrNotExist,
		nameStr:   "Fail",
	}

	// Test with fail extractor first, success extractor second
	extractor := &AggregatedFileDateExtractor{
		extractors: []fileDateExtractor{
			failExtractor,
			successExtractor,
		},
	}

	result, err := extractor.GetFileDate("dummy.txt")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	expectedDate := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	if !result.Equal(expectedDate) {
		t.Errorf("Expected date %v, got %v", expectedDate, result)
	}
}

func TestAggregatedFileDateExtractor_AllExtractorsFail(t *testing.T) {
	// Create mock extractors that all fail
	failExtractor1 := &mockExtractor{
		returnErr: os.ErrNotExist,
		nameStr:   "Fail1",
	}

	failExtractor2 := &mockExtractor{
		returnErr: os.ErrPermission,
		nameStr:   "Fail2",
	}

	extractor := &AggregatedFileDateExtractor{
		extractors: []fileDateExtractor{
			failExtractor1,
			failExtractor2,
		},
	}

	_, err := extractor.GetFileDate("dummy.txt")

	if err == nil {
		t.Error("Expected error when all extractors fail, got nil")
	}
}

// mockExtractor is a mock implementation for testing
type mockExtractor struct {
	returnDate time.Time
	returnErr  error
	nameStr    string
}

func (m *mockExtractor) getFileDate(filePath string) (time.Time, error) {
	if m.returnErr != nil {
		return time.Time{}, m.returnErr
	}
	return m.returnDate, nil
}

func (m *mockExtractor) name() string {
	return m.nameStr
}

func TestParseExifDate(t *testing.T) {
	plusTwo := time.FixedZone("", 2*3600)
	minusFive := time.FixedZone("", -5*3600)
	minusSeven := time.FixedZone("", -7*3600)
	plusFiveThirty := time.FixedZone("", 5*3600+30*60)

	tests := []struct {
		name     string
		input    string
		want     time.Time
		wantLoc  *time.Location
		wantErr  bool
	}{
		{
			name:    "timezone Z",
			input:   "2023:06:15 10:30:00Z",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 0, time.UTC),
			wantLoc: time.UTC,
		},
		{
			name:    "timezone colon offset",
			input:   "2023:06:15 10:30:00+02:00",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 0, plusTwo),
			wantLoc: plusTwo,
		},
		{
			name:    "fractional seconds with colon offset",
			input:   "2023:06:15 10:30:00.123456-05:00",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 123456000, minusFive),
			wantLoc: minusFive,
		},
		{
			name:    "timezone compact offset",
			input:   "2023:06:15 10:30:00-0700",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 0, minusSeven),
			wantLoc: minusSeven,
		},
		{
			name:    "fractional seconds with compact offset",
			input:   "2023:06:15 10:30:00.25+0530",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 250000000, plusFiveThirty),
			wantLoc: plusFiveThirty,
		},
		{
			name:    "naive timestamp uses local timezone",
			input:   "2023:06:15 10:30:00",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 0, time.Local),
			wantLoc: time.Local,
		},
		{
			name:    "naive timestamp with fractional seconds uses local timezone",
			input:   "  2023:06:15 10:30:00.789  ",
			want:    time.Date(2023, 6, 15, 10, 30, 0, 789000000, time.Local),
			wantLoc: time.Local,
		},
		{
			name:    "empty string rejected",
			input:   "   ",
			wantErr: true,
		},
		{
			name:    "zero EXIF date rejected",
			input:   "0000:00:00 00:00:00",
			wantErr: true,
		},
		{
			name:    "zero EXIF date with timezone rejected",
			input:   "0000:00:00 00:00:00+00:00",
			wantErr: true,
		},
		{
			name:    "invalid format rejected",
			input:   "not-a-valid-date",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseExifDate(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Errorf("Expected error for %q, got %v", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Unexpected error for %q: %v", tc.input, err)
			}
			if !got.Equal(tc.want) {
				t.Errorf("Expected %v, got %v", tc.want, got)
			}
			_, wantOffset := tc.want.Zone()
			_, gotOffset := got.Zone()
			if gotOffset != wantOffset {
				t.Errorf("Expected timezone offset %d, got %d", wantOffset, gotOffset)
			}
			if tc.wantLoc == time.Local && got.Location() != time.Local {
				t.Errorf("Expected time.Local location, got %v", got.Location())
			}
		})
	}
}

func TestExifDateExtractor_FieldOrderAndFallbackOnInvalidField(t *testing.T) {
	tmpDir := t.TempDir()
	et := createTestExiftool(t)
	extractor := newExifDateExtractor(et)

	// 1. DateTimeOriginal is used when CreationDate is absent
	jpgDTO := createValidJPEGWithDate(t, tmpDir, "dto.jpg", time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local))
	cmd := exec.Command("exiftool", "-m", "-DateTimeOriginal=2023:08:20 14:15:16", "-CreateDate=2023:08:21 00:00:00", "-overwrite_original", jpgDTO)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to set EXIF dates on dto.jpg: %v (%s)", err, string(out))
	}
	got, err := extractor.getFileDate(jpgDTO)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	wantDTO := time.Date(2023, 8, 20, 14, 15, 16, 0, time.Local)
	if !got.Equal(wantDTO) || got.Location() != time.Local {
		t.Errorf("Expected DateTimeOriginal %v (Local), got %v (%v)", wantDTO, got, got.Location())
	}

	// 2. Zero DateTimeOriginal (raw value via '#') falls through (continue) to valid CreateDate
	jpgFallback := createValidJPEGWithDate(t, tmpDir, "fallback.jpg", time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local))
	cmd = exec.Command("exiftool", "-m", "-ExifIFD:DateTimeOriginal#=0000:00:00 00:00:00", "-CreateDate=2024:03:10 09:08:07", "-overwrite_original", jpgFallback)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to set EXIF dates on fallback.jpg: %v (%s)", err, string(out))
	}
	gotFallback, err := extractor.getFileDate(jpgFallback)
	if err != nil {
		t.Fatalf("Expected fallback to CreateDate, got error: %v", err)
	}
	wantCreate := time.Date(2024, 3, 10, 9, 8, 7, 0, time.Local)
	if !gotFallback.Equal(wantCreate) {
		t.Errorf("Expected CreateDate %v, got %v", wantCreate, gotFallback)
	}

	// 3. Timezone-qualified QuickTime CreationDate takes precedence over CreateDate
	movPath := createValidMOV(t, tmpDir, "tz.mov")
	cmd = exec.Command("exiftool", "-m", "-Keys:CreationDate=2024:07:04 22:30:00+02:00", "-CreateDate=2024:07:05 00:00:00", "-overwrite_original", movPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to set QuickTime CreationDate: %v (%s)", err, string(out))
	}
	gotMOV, err := extractor.getFileDate(movPath)
	if err != nil {
		t.Fatalf("Expected no error for MOV CreationDate, got: %v", err)
	}
	wantMOV := time.Date(2024, 7, 4, 22, 30, 0, 0, time.FixedZone("", 2*3600))
	if !gotMOV.Equal(wantMOV) {
		t.Errorf("Expected MOV CreationDate %v, got %v", wantMOV, gotMOV)
	}

	// 4. All zero EXIF dates causes AggregatedFileDateExtractor to fall back to ModTime
	modTime := time.Date(2022, 5, 6, 7, 8, 9, 0, time.Local)
	jpgZero := createValidJPEGWithDate(t, tmpDir, "zero.jpg", modTime)
	cmd = exec.Command("exiftool", "-m", "-ExifIFD:DateTimeOriginal#=0000:00:00 00:00:00", "-ExifIFD:CreateDate#=0000:00:00 00:00:00", "-overwrite_original", jpgZero)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to set zero EXIF dates: %v (%s)", err, string(out))
	}
	if err := os.Chtimes(jpgZero, modTime, modTime); err != nil {
		t.Fatalf("Failed to restore ModTime: %v", err)
	}
	agg := NewFileDateExtractor(et)
	gotZero, err := agg.GetFileDate(jpgZero)
	if err != nil {
		t.Fatalf("Expected fallback to ModTime, got error: %v", err)
	}
	assertTimeEqual(t, modTime, gotZero)

	// 5. Nil exiftool returns an initialisation error
	if _, err := newExifDateExtractor(nil).getFileDate(jpgDTO); err == nil {
		t.Error("Expected error when exiftool is nil")
	}
}
