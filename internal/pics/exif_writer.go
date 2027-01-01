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
	defaultExiftoolPath  = "exiftool"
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
	et           *exiftool.Exiftool
	exiftoolPath string
	extensions   Extensions
}

// NewExifWriter creates a new ExifWriter instance using the default exiftool binary on PATH
func NewExifWriter(et *exiftool.Exiftool) ExifWriter {
	return NewExifWriterWithPath(et, "")
}

// NewExifWriterWithPath creates a new ExifWriter instance using the specified exiftool binary path.
// An empty path defaults to "exiftool".
func NewExifWriterWithPath(et *exiftool.Exiftool, exiftoolPath string) ExifWriter {
	binPath := strings.TrimSpace(exiftoolPath)
	if binPath == "" {
		binPath = defaultExiftoolPath
	}
	return &exifWriter{
		et:           et,
		exiftoolPath: binPath,
		extensions:   NewExtensions(),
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

	// Check if the field already exists; fail closed on read errors so an existing
	// OriginalFileName is never overwritten when metadata inspection fails.
	existing, err := readOriginalFileName(w.et.ExtractMetadata(filePath), filePath)
	if err != nil {
		return false, err
	}
	if existing != "" {
		logger.Info("OriginalFileName already exists, skipping", "file", filepath.Base(filePath))
		return false, nil
	}

	// Use exiftool command-line to write the tag
	// -overwrite_original prevents creating backup files
	// -P preserves the file modification date/time
	// -m ignores minor errors (e.g., truncated IFD directories in older files)
	// -- terminates option parsing so paths starting with '-' are never treated as flags
	cmd := exec.Command(w.exiftoolPath,
		"-m",
		"-"+ExifOriginalFileName+"="+value,
		"-overwrite_original",
		"-P",
		"--",
		filePath)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("failed to write %s: %w (output: %s)", ExifOriginalFileName, err, string(output))
	}

	logger.Debug("Wrote OriginalFileName to metadata", "value", value)
	return true, nil
}

// readOriginalFileName inspects extracted metadata and returns the trimmed OriginalFileName
// if present, empty string if absent/blank, or an error if metadata extraction failed.
func readOriginalFileName(fileInfos []exiftool.FileMetadata, filePath string) (string, error) {
	if len(fileInfos) == 0 {
		return "", fmt.Errorf("failed to inspect metadata for %s: no metadata returned", filepath.Base(filePath))
	}
	if fileInfos[0].Err != nil {
		return "", fmt.Errorf("failed to inspect metadata for %s: %w", filepath.Base(filePath), fileInfos[0].Err)
	}
	raw, found := fileInfos[0].Fields[ExifOriginalFileName]
	if !found || raw == nil {
		return "", nil
	}
	existing, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("failed to read %s for %s: unexpected type %T", ExifOriginalFileName, filepath.Base(filePath), raw)
	}
	return strings.TrimSpace(existing), nil
}
