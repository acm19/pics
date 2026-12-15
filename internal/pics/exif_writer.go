package pics

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/acm19/pics/internal/logger"
	"github.com/barasher/go-exiftool"
)

const (
	// ExifOriginalFileName is the metadata field name for storing the original filename
	ExifOriginalFileName = "OriginalFileName"
)

// ExifWriter defines the interface for writing metadata
type ExifWriter interface {
	// WriteOriginalFileNameIfMissing writes the original filename to metadata
	// if it doesn't already exist. Only processes image files (JPG, JPEG, HEIC, PNG).
	// Returns true if the field was written, false if it already exists or file is not an image.
	WriteOriginalFileNameIfMissing(filePath string, originalFileName string) (bool, error)
	// WriteVideoOriginalFileNameIfMissing writes the original filename to OriginalFileName metadata
	// if it doesn't already exist. Only processes MOV and MP4 video files (used for live videos).
	// Returns true if the field was written, false if it already exists or file is unsupported.
	WriteVideoOriginalFileNameIfMissing(filePath string, originalFileName string) (bool, error)
}

// exifWriter implements the ExifWriter interface
type exifWriter struct {
	et         *exiftool.Exiftool
	extensions Extensions
}

// NewExifWriter creates a new ExifWriter instance
func NewExifWriter(et *exiftool.Exiftool) ExifWriter {
	return &exifWriter{
		et:         et,
		extensions: NewExtensions(),
	}
}

// WriteOriginalFileNameIfMissing writes the original filename to metadata if it doesn't already exist
func (w *exifWriter) WriteOriginalFileNameIfMissing(filePath string, originalFileName string) (bool, error) {
	// Only process image files - live videos use WriteVideoOriginalFileNameIfMissing
	if !w.extensions.IsImage(filePath) {
		logger.Debug("Skipping metadata write for non-image file", "file", filepath.Base(filePath))
		return false, nil
	}

	return w.writeOriginalFileName(filePath, originalFileName)
}

// WriteVideoOriginalFileNameIfMissing writes the original filename to MOV/MP4 metadata if it doesn't already exist
func (w *exifWriter) WriteVideoOriginalFileNameIfMissing(filePath string, originalFileName string) (bool, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext != ".mov" && ext != ".mp4" {
		logger.Debug("Skipping OriginalFileName write for unsupported video file", "file", filepath.Base(filePath))
		return false, nil
	}

	return w.writeOriginalFileName(filePath, originalFileName)
}

func (w *exifWriter) writeOriginalFileName(filePath, value string) (bool, error) {
	if w.et == nil {
		return false, fmt.Errorf("exiftool not initialised")
	}

	// Never persist internal temporary rename filenames as original filenames
	if strings.HasPrefix(value, tmpRenamePrefix) {
		logger.Debug("Skipping metadata write for temporary rename filename", "tag", ExifOriginalFileName, "value", value)
		return false, nil
	}

	// Check if the field already exists
	fileInfos := w.et.ExtractMetadata(filePath)
	if len(fileInfos) > 0 && fileInfos[0].Err == nil {
		if _, err := fileInfos[0].GetString(ExifOriginalFileName); err == nil {
			logger.Debug("OriginalFileName already exists, skipping", "file", filepath.Base(filePath))
			return false, nil
		}
	}

	// Use exiftool command-line to write the tag
	// -overwrite_original prevents creating backup files
	// -P preserves the file modification date/time
	// -m ignores minor errors (e.g., truncated IFD directories in older files)
	cmd := exec.Command("exiftool",
		"-m",
		"-"+ExifOriginalFileName+"="+value,
		"-overwrite_original",
		"-P",
		filePath)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("failed to write %s: %w (output: %s)", ExifOriginalFileName, err, string(output))
	}

	logger.Debug("Wrote OriginalFileName to metadata", "value", value)
	return true, nil
}
