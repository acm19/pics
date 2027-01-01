package pics

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/barasher/go-exiftool"
)

// createValidJPEG creates a minimal valid JPEG file for testing
func createValidJPEG(t *testing.T, dir, filename string) string {
	t.Helper()
	// Use the shared helper with current time as modification time
	return createValidJPEGWithDate(t, dir, filename, time.Now())
}

func TestExifWriter_WriteOriginalFileNameIfMissing_FirstTime(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "test_image.jpg")

	writer := NewExifWriter(createTestExiftool(t))
	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "test_image.jpg")

	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}

	if !written {
		t.Error("Expected field to be written on first call")
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_AlreadyExists(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "test_image.jpg")

	writer := NewExifWriter(createTestExiftool(t))

	// First write
	written1, err := writer.WriteOriginalFileNameIfMissing(testFile, "test_image.jpg")
	if err != nil {
		t.Fatalf("First write failed: %v", err)
	}
	if !written1 {
		t.Error("Expected field to be written on first call")
	}

	// Second write (should skip)
	written2, err := writer.WriteOriginalFileNameIfMissing(testFile, "test_image.jpg")
	if err != nil {
		t.Errorf("Second write failed: %v", err)
	}
	if written2 {
		t.Error("Expected field to not be written on second call (already exists)")
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_PreservesOriginal(t *testing.T) {
	tmpDir := t.TempDir()
	originalName := "original_photo.jpg"
	testFile := createValidJPEG(t, tmpDir, originalName)

	writer := NewExifWriter(createTestExiftool(t))

	// Write the original filename
	_, err := writer.WriteOriginalFileNameIfMissing(testFile, originalName)
	if err != nil {
		t.Fatalf("Failed to write EXIF: %v", err)
	}

	// Rename the file
	newName := "renamed_photo.jpg"
	newPath := filepath.Join(tmpDir, newName)
	if err := os.Rename(testFile, newPath); err != nil {
		t.Fatalf("Failed to rename file: %v", err)
	}

	// Try to write again with new filename (should not overwrite)
	written, err := writer.WriteOriginalFileNameIfMissing(newPath, newName)
	if err != nil {
		t.Errorf("Expected no error, got: %v", err)
	}
	if written {
		t.Error("Expected field to not be overwritten after rename")
	}

	// Verify the EXIF still contains the original filename
	et := createTestExiftool(t)
	fileInfos := et.ExtractMetadata(newPath)
	if len(fileInfos) == 0 {
		t.Fatal("No metadata found")
	}

	originalFileName, err := fileInfos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Errorf("Failed to read %s: %v", ExifOriginalFileName, err)
	}

	if originalFileName != originalName {
		t.Errorf("Expected %s to be %s, got %s", ExifOriginalFileName, originalName, originalFileName)
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_MultipleCalls(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "photo.jpg")

	writer := NewExifWriter(createTestExiftool(t))

	// Multiple writes should all succeed but only first should write
	for i := 0; i < 3; i++ {
		written, err := writer.WriteOriginalFileNameIfMissing(testFile, "photo.jpg")
		if err != nil {
			t.Errorf("Call %d failed: %v", i+1, err)
		}
		if i == 0 && !written {
			t.Errorf("Call %d: expected field to be written", i+1)
		}
		if i > 0 && written {
			t.Errorf("Call %d: expected field to not be written (already exists)", i+1)
		}
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_DifferentExtensions(t *testing.T) {
	tmpDir := t.TempDir()

	testCases := []struct {
		name     string
		filename string
	}{
		{"JPEG", "test.jpg"},
		{"JPEG uppercase", "test.JPG"},
		{"JPEG alternate", "test.jpeg"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			testFile := createValidJPEG(t, tmpDir, tc.filename)
			writer := NewExifWriter(createTestExiftool(t))

			written, err := writer.WriteOriginalFileNameIfMissing(testFile, tc.filename)
			if err != nil {
				t.Errorf("Failed for %s: %v", tc.filename, err)
			}
			if !written {
				t.Errorf("Expected field to be written for %s", tc.filename)
			}
		})
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_NonexistentFile(t *testing.T) {
	tmpDir := t.TempDir()
	nonexistentFile := filepath.Join(tmpDir, "nonexistent.jpg")

	writer := NewExifWriter(createTestExiftool(t))
	_, err := writer.WriteOriginalFileNameIfMissing(nonexistentFile, "nonexistent.jpg")

	if err == nil {
		t.Error("Expected error for nonexistent file")
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_SkipsVideoFiles(t *testing.T) {
	tmpDir := t.TempDir()

	videoExtensions := []string{".mov", ".MOV", ".mp4", ".MP4", ".avi"}
	for _, ext := range videoExtensions {
		t.Run(ext, func(t *testing.T) {
			// Create a dummy file (doesn't need to be valid since we skip it)
			testFile := createFile(t, tmpDir, "video"+ext)
			writer := NewExifWriter(createTestExiftool(t))

			written, err := writer.WriteOriginalFileNameIfMissing(testFile, "video"+ext)

			if err != nil {
				t.Errorf("Expected no error for video file, got: %v", err)
			}
			if written {
				t.Error("Expected video files to be skipped (not written)")
			}
		})
	}
}

func TestExifWriter_WriteOriginalFileNameIfMissing_InvalidJPEG(t *testing.T) {
	tmpDir := t.TempDir()
	// Create a file with .jpg extension but invalid content
	testFile := createFile(t, tmpDir, "invalid.jpg")

	writer := NewExifWriter(createTestExiftool(t))
	_, err := writer.WriteOriginalFileNameIfMissing(testFile, "invalid.jpg")

	// Should return an error because the file is not a valid JPEG
	if err == nil {
		t.Error("Expected error for invalid JPEG file")
	}
}

// createValidMOV creates a minimal valid QuickTime MOV file for metadata tests.
func createValidMOV(t *testing.T, dir, filename string) string {
	t.Helper()
	filePath := filepath.Join(dir, filename)

	// Minimal QuickTime container: ftyp (20 bytes) + moov (8 bytes) + mvhd (108 bytes)
	minimalMOV := []byte{
		// ftyp atom (20 bytes)
		0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p',
		'q', 't', ' ', ' ',
		0x00, 0x00, 0x02, 0x00,
		'q', 't', ' ', ' ',
		// moov atom (116 bytes: 8 header + 108 mvhd)
		0x00, 0x00, 0x00, 0x74, 'm', 'o', 'o', 'v',
		// mvhd atom (108 bytes)
		0x00, 0x00, 0x00, 0x6C, 'm', 'v', 'h', 'd',
		0x00, 0x00, 0x00, 0x00, // version + flags
		0x00, 0x00, 0x00, 0x00, // creation time
		0x00, 0x00, 0x00, 0x00, // modification time
		0x00, 0x00, 0x02, 0x58, // time scale (600)
		0x00, 0x00, 0x00, 0x00, // duration
		0x00, 0x01, 0x00, 0x00, // preferred rate (1.0)
		0x01, 0x00, 0x00, 0x00, // preferred volume (1.0) + reserved
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // reserved
		// matrix (36 bytes: unity matrix)
		0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x40, 0x00, 0x00, 0x00,
		// preview time, preview duration, poster time, selection time, selection duration, current time (24 bytes)
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		// next track ID (4 bytes)
		0x00, 0x00, 0x00, 0x01,
	}

	if err := os.WriteFile(filePath, minimalMOV, 0644); err != nil {
		t.Fatalf("Failed to create valid MOV %s: %v", filename, err)
	}
	return filePath
}

func TestExifWriter_WriteVideoOriginalFileNameIfMissing_FirstAndSecondCall(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidMOV(t, tmpDir, "IMG_0001.MOV")

	writer := NewExifWriter(createTestExiftool(t))

	// First write
	written1, err := writer.WriteVideoOriginalFileNameIfMissing(testFile, "IMG_0001.MOV")
	if err != nil {
		t.Fatalf("Expected no error on first write, got: %v", err)
	}
	if !written1 {
		t.Error("Expected OriginalFileName to be written on first call")
	}

	// Second write (should skip)
	written2, err := writer.WriteVideoOriginalFileNameIfMissing(testFile, "IMG_0001.MOV")
	if err != nil {
		t.Fatalf("Expected no error on second write, got: %v", err)
	}
	if written2 {
		t.Error("Expected OriginalFileName to be skipped when already present")
	}
}

func TestExifWriter_WriteVideoOriginalFileNameIfMissing_PreservesAcrossRenames(t *testing.T) {
	tmpDir := t.TempDir()
	originalName := "IMG_0042.MOV"
	testFile := createValidMOV(t, tmpDir, originalName)

	writer := NewExifWriter(createTestExiftool(t))
	if _, err := writer.WriteVideoOriginalFileNameIfMissing(testFile, originalName); err != nil {
		t.Fatalf("Failed to write OriginalFileName: %v", err)
	}

	// Rename file
	newName := "2025_12_December_15_00001.mov"
	newPath := filepath.Join(tmpDir, newName)
	if err := os.Rename(testFile, newPath); err != nil {
		t.Fatalf("Failed to rename file: %v", err)
	}

	// Attempting to write new name should not overwrite original
	written, err := writer.WriteVideoOriginalFileNameIfMissing(newPath, newName)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}
	if written {
		t.Error("Expected OriginalFileName not to be overwritten after rename")
	}

	et := createTestExiftool(t)
	fileInfos := et.ExtractMetadata(newPath)
	if len(fileInfos) == 0 || fileInfos[0].Err != nil {
		t.Fatalf("Failed to extract metadata from %s", newPath)
	}
	preserved, err := fileInfos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", ExifOriginalFileName, err)
	}
	if preserved != originalName {
		t.Errorf("Expected %s to be %s, got %s", ExifOriginalFileName, originalName, preserved)
	}
}

func TestExifWriter_WriteVideoOriginalFileNameIfMissing_SkipsUnsupportedFiles(t *testing.T) {
	tmpDir := t.TempDir()

	for _, ext := range []string{".jpg", ".heic", ".avi", ".mkv"} {
		t.Run(ext, func(t *testing.T) {
			testFile := createFile(t, tmpDir, "file"+ext)
			writer := NewExifWriter(createTestExiftool(t))

			written, err := writer.WriteVideoOriginalFileNameIfMissing(testFile, "file"+ext)
			if err != nil {
				t.Errorf("Expected no error for %s, got: %v", ext, err)
			}
			if written {
				t.Errorf("Expected %s to be skipped", ext)
			}
		})
	}
}

func TestExifWriter_SkipsTemporaryRenameFilenames(t *testing.T) {
	tmpDir := t.TempDir()
	jpgFile := createValidJPEG(t, tmpDir, ".tmp_rename_00000.jpg")
	movFile := createValidMOV(t, tmpDir, ".tmp_rename_00000.mov")

	writer := NewExifWriter(createTestExiftool(t))

	written, err := writer.WriteOriginalFileNameIfMissing(jpgFile, ".tmp_rename_00000.jpg")
	if err != nil {
		t.Fatalf("Expected no error for temp JPEG, got: %v", err)
	}
	if written {
		t.Error("Expected temporary rename JPEG filename not to be written")
	}

	written, err = writer.WriteVideoOriginalFileNameIfMissing(movFile, ".tmp_rename_00000.mov")
	if err != nil {
		t.Fatalf("Expected no error for temp MOV, got: %v", err)
	}
	if written {
		t.Error("Expected temporary rename MOV filename not to be written")
	}
}

func TestExifWriter_NilExiftoolReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	jpgFile := createValidJPEG(t, tmpDir, "photo.jpg")
	movFile := createValidMOV(t, tmpDir, "live.mov")

	writer := NewExifWriter(nil)
	if _, err := writer.WriteOriginalFileNameIfMissing(jpgFile, "photo.jpg"); err == nil {
		t.Error("Expected error when exiftool is nil for image")
	}
	if _, err := writer.WriteVideoOriginalFileNameIfMissing(movFile, "live.mov"); err == nil {
		t.Error("Expected error when exiftool is nil for video")
	}
}

func TestExifWriter_WhitespaceOnlyOriginalFileNameIsWritten(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "blank_tag.jpg")

	cmd := exec.Command("exiftool", "-m", "-"+ExifOriginalFileName+"=   ", "-overwrite_original", "--", testFile)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to seed whitespace OriginalFileName: %v (%s)", err, string(output))
	}

	writer := NewExifWriter(createTestExiftool(t))
	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "blank_tag.jpg")
	if err != nil {
		t.Fatalf("Expected no error when existing OriginalFileName is whitespace, got: %v", err)
	}
	if !written {
		t.Error("Expected OriginalFileName to be written when existing tag is whitespace-only")
	}

	et := createTestExiftool(t)
	infos := et.ExtractMetadata(testFile)
	if len(infos) == 0 || infos[0].Err != nil {
		t.Fatalf("Failed to inspect metadata for %s", testFile)
	}
	got, err := infos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", ExifOriginalFileName, err)
	}
	if got != "blank_tag.jpg" {
		t.Errorf("Expected %s to be %q, got %q", ExifOriginalFileName, "blank_tag.jpg", got)
	}
}

func TestExifWriter_ReadErrorDoesNotOverwriteExisting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell wrapper")
	}
	tmpDir := t.TempDir()
	originalName := "original_keep.jpg"
	testFile := createValidJPEG(t, tmpDir, originalName)

	healthyWriter := NewExifWriter(createTestExiftool(t))
	if _, err := healthyWriter.WriteOriginalFileNameIfMissing(testFile, originalName); err != nil {
		t.Fatalf("Initial write failed: %v", err)
	}

	// Put a sentinel exiftool on PATH that must NOT be called when metadata inspection fails
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("Failed to create binDir: %v", err)
	}
	sentinelFile := filepath.Join(tmpDir, "writer-was-called")
	wrapperPath := filepath.Join(binDir, "exiftool")
	script := "#!/bin/sh\ntouch '" + sentinelFile + "'\nexit 0\n"
	if err := os.WriteFile(wrapperPath, []byte(script), 0755); err != nil {
		t.Fatalf("Failed to write sentinel script: %v", err)
	}

	closedET, err := exiftool.NewExiftool()
	if err != nil {
		t.Fatalf("Failed to create exiftool: %v", err)
	}
	if err := closedET.Close(); err != nil {
		t.Fatalf("Failed to close exiftool: %v", err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writer := NewExifWriter(closedET)
	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "should_not_overwrite.jpg")
	if err == nil {
		t.Fatal("Expected error when metadata inspection fails on closed exiftool")
	}
	if written {
		t.Error("Expected written to be false when metadata inspection fails")
	}
	if _, statErr := os.Stat(sentinelFile); statErr == nil {
		t.Error("Expected exiftool write command not to be invoked after metadata read failure")
	}

	// Confirm the original filename metadata is still intact using real exiftool
	realPath := strings.TrimPrefix(os.Getenv("PATH"), binDir+string(os.PathListSeparator))
	t.Setenv("PATH", realPath)
	et := createTestExiftool(t)
	infos := et.ExtractMetadata(testFile)
	if len(infos) == 0 || infos[0].Err != nil {
		t.Fatalf("Failed to extract metadata from %s", testFile)
	}
	got, err := infos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", ExifOriginalFileName, err)
	}
	if got != originalName {
		t.Errorf("Expected preserved %s to be %q, got %q", ExifOriginalFileName, originalName, got)
	}
}

func TestExifWriter_WriteVideoOriginalFileNameIfMissing_ReadErrorReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	missingVideo := filepath.Join(tmpDir, "missing.mov")

	writer := NewExifWriter(createTestExiftool(t))
	written, err := writer.WriteVideoOriginalFileNameIfMissing(missingVideo, "missing.mov")
	if err == nil {
		t.Fatal("Expected error for nonexistent video file")
	}
	if written {
		t.Error("Expected written to be false on read error")
	}
}

func TestExifWriter_ReadOriginalFileName_EmptyMetadataSliceReturnsError(t *testing.T) {
	if _, err := readOriginalFileName(nil, "photo.jpg"); err == nil {
		t.Fatal("Expected error when ExtractMetadata returns empty slice")
	}
	if _, err := readOriginalFileName([]exiftool.FileMetadata{}, "photo.jpg"); err == nil {
		t.Fatal("Expected error when ExtractMetadata returns zero-length slice")
	}
}

func TestExifWriter_ReadOriginalFileName_NonStringFieldFailsClosed(t *testing.T) {
	fileInfos := []exiftool.FileMetadata{
		{
			Fields: map[string]interface{}{
				ExifOriginalFileName: []interface{}{"IMG_0001.JPG"},
			},
		},
	}
	if _, err := readOriginalFileName(fileInfos, "photo.jpg"); err == nil {
		t.Fatal("Expected error when OriginalFileName exists as a non-string field")
	}

	whitespaceInfos := []exiftool.FileMetadata{
		{
			Fields: map[string]interface{}{
				ExifOriginalFileName: "   ",
			},
		},
	}
	got, err := readOriginalFileName(whitespaceInfos, "photo.jpg")
	if err != nil {
		t.Fatalf("Expected no error for whitespace OriginalFileName, got: %v", err)
	}
	if got != "" {
		t.Errorf("Expected empty string after trimming whitespace, got %q", got)
	}
}

func TestExifWriter_EndOfOptionsWithLeadingDashFilename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell wrapper")
	}
	realExiftool, err := exec.LookPath("exiftool")
	if err != nil {
		t.Fatalf("Failed to locate exiftool on PATH: %v", err)
	}

	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("Failed to create binDir: %v", err)
	}
	argsLog := filepath.Join(tmpDir, "args.log")
	wrapperPath := filepath.Join(binDir, "exiftool")

	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > '" + argsLog + "'\n" +
		"exec '" + realExiftool + "' \"$@\"\n"
	if err := os.WriteFile(wrapperPath, []byte(script), 0755); err != nil {
		t.Fatalf("Failed to write wrapper script: %v", err)
	}

	et := createTestExiftool(t)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	testFile := createValidJPEG(t, tmpDir, "-leading-dash.jpg")
	writer := NewExifWriter(et)

	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "-leading-dash.jpg")
	if err != nil {
		t.Fatalf("Expected no error for leading-dash filename, got: %v", err)
	}
	if !written {
		t.Error("Expected OriginalFileName to be written")
	}

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("Expected exiftool wrapper to be invoked, failed to read log: %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(args) < 2 {
		t.Fatalf("Expected at least 2 arguments, got: %v", args)
	}
	if args[len(args)-2] != "--" || args[len(args)-1] != testFile {
		t.Errorf("Expected final arguments [-- %s], got: %v", testFile, args[len(args)-2:])
	}

	infos := et.ExtractMetadata(testFile)
	if len(infos) == 0 || infos[0].Err != nil {
		t.Fatalf("Failed to extract metadata from %s", testFile)
	}
	got, err := infos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", ExifOriginalFileName, err)
	}
	if got != "-leading-dash.jpg" {
		t.Errorf("Expected %s to be %q, got %q", ExifOriginalFileName, "-leading-dash.jpg", got)
	}
}

func TestExifWriter_NewExifWriterWithPath_EmptyDefaultsToExiftool(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "default_path.jpg")

	writer := NewExifWriterWithPath(createTestExiftool(t), "   ")
	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "default_path.jpg")
	if err != nil {
		t.Fatalf("Expected no error with default exiftool path, got: %v", err)
	}
	if !written {
		t.Error("Expected OriginalFileName to be written")
	}
}

func TestExifWriter_NewExifWriterWithPath_CustomBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell wrapper")
	}
	realExiftool, err := exec.LookPath("exiftool")
	if err != nil {
		t.Fatalf("Failed to locate exiftool on PATH: %v", err)
	}

	tmpDir := t.TempDir()
	calledFile := filepath.Join(tmpDir, "called.log")
	wrapperPath := filepath.Join(tmpDir, "custom-exiftool.sh")

	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > '" + calledFile + "'\n" +
		"exec '" + realExiftool + "' \"$@\"\n"
	if err := os.WriteFile(wrapperPath, []byte(script), 0755); err != nil {
		t.Fatalf("Failed to write wrapper script: %v", err)
	}

	testFile := createValidJPEG(t, tmpDir, "custom_path.jpg")
	writer := NewExifWriterWithPath(createTestExiftool(t), wrapperPath)

	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "custom_path.jpg")
	if err != nil {
		t.Fatalf("Expected no error with custom exiftool path, got: %v", err)
	}
	if !written {
		t.Error("Expected OriginalFileName to be written")
	}

	rawArgs, err := os.ReadFile(calledFile)
	if err != nil {
		t.Fatalf("Expected custom exiftool wrapper to be invoked, failed to read log: %v", err)
	}
	if !strings.Contains(string(rawArgs), testFile) {
		t.Errorf("Expected wrapper arguments to include %s, got: %s", testFile, string(rawArgs))
	}

	et := createTestExiftool(t)
	infos := et.ExtractMetadata(testFile)
	if len(infos) == 0 || infos[0].Err != nil {
		t.Fatalf("Failed to extract metadata from %s", testFile)
	}
	got, err := infos[0].GetString(ExifOriginalFileName)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", ExifOriginalFileName, err)
	}
	if got != "custom_path.jpg" {
		t.Errorf("Expected %s to be %q, got %q", ExifOriginalFileName, "custom_path.jpg", got)
	}
}

func TestExifWriter_NewExifWriterWithPath_InvalidBinaryPathReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := createValidJPEG(t, tmpDir, "photo.jpg")

	writer := NewExifWriterWithPath(createTestExiftool(t), filepath.Join(tmpDir, "missing-exiftool"))
	written, err := writer.WriteOriginalFileNameIfMissing(testFile, "photo.jpg")
	if err == nil {
		t.Fatal("Expected error for nonexistent exiftool binary path")
	}
	if written {
		t.Error("Expected written to be false on error")
	}
}

func TestWithExiftoolPathConstructors_PropagateCustomBinary(t *testing.T) {
	et := createTestExiftool(t)
	customPath := "/custom/path/to/exiftool"

	renamer, ok := NewFileRenamerWithExiftoolPath(et, customPath).(*fileRenamer)
	if !ok {
		t.Fatal("Expected *fileRenamer")
	}
	if w, ok := renamer.exifWriter.(*exifWriter); !ok || w.exiftoolPath != customPath {
		t.Fatalf("Expected FileRenamer exifWriter path %q, got %#v", customPath, renamer.exifWriter)
	}

	organiser, ok := NewFileOrganiserWithExiftoolPath(et, customPath).(*fileOrganiser)
	if !ok {
		t.Fatal("Expected *fileOrganiser")
	}
	if w, ok := organiser.exifWriter.(*exifWriter); !ok || w.exiftoolPath != customPath {
		t.Fatalf("Expected FileOrganiser exifWriter path %q, got %#v", customPath, organiser.exifWriter)
	}
	if r, ok := organiser.fileRenamer.(*fileRenamer); !ok {
		t.Fatal("Expected *fileRenamer inside FileOrganiser")
	} else if w, ok := r.exifWriter.(*exifWriter); !ok || w.exiftoolPath != customPath {
		t.Fatalf("Expected nested FileRenamer exifWriter path %q, got %#v", customPath, r.exifWriter)
	}

	dirRenamer, ok := NewDirectoryRenamerWithExiftoolPath(et, customPath).(*directoryRenamer)
	if !ok {
		t.Fatal("Expected *directoryRenamer")
	}
	if w, ok := dirRenamer.exifWriter.(*exifWriter); !ok || w.exiftoolPath != customPath {
		t.Fatalf("Expected DirectoryRenamer exifWriter path %q, got %#v", customPath, dirRenamer.exifWriter)
	}
	if r, ok := dirRenamer.fileRenamer.(*fileRenamer); !ok {
		t.Fatal("Expected *fileRenamer inside DirectoryRenamer")
	} else if w, ok := r.exifWriter.(*exifWriter); !ok || w.exiftoolPath != customPath {
		t.Fatalf("Expected nested DirectoryRenamer FileRenamer path %q, got %#v", customPath, r.exifWriter)
	}
}
