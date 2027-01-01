package pics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/acm19/pics/internal/logger"
	"github.com/barasher/go-exiftool"
)

const (
	// tmpRenamePrefix is the filename prefix used during two-phase renames.
	tmpRenamePrefix = ".tmp_rename_"
)

// fileFilter is a function that determines if a file should be renamed
type fileFilter func(filePath string) bool

// RenamedFile records the pre-rename and post-rename paths of a renamed file.
type RenamedFile struct {
	OldPath string
	NewPath string
}

// FileRenamer defines the interface for renaming files with patterns
type FileRenamer interface {
	// RenameFilesWithPattern renames files in a directory based on a filter and naming pattern.
	//
	// Files are renamed in place with sequential numbering: {baseName}_00001.ext, {baseName}_00002.ext, etc.
	// Only files matching the filter are renamed. Files are sorted by date (EXIF or modification time) first,
	// then by filename if dates are equal, to ensure consistent chronological ordering. File extensions are
	// normalised to lowercase.
	//
	// Before renaming, the original filename is stored in the EXIF OriginalFileName field if it doesn't already
	// exist. This allows tracking of the original filename through subsequent renames.
	//
	// Parameters:
	//   - dir: The directory containing files to rename
	//   - baseName: The base name to use for renamed files (e.g., "vacation" produces "vacation_00001.jpg")
	//   - filter: A function that determines which files should be renamed
	//   - progressChan: Optional channel for progress events
	//
	// Returns:
	//   - int: The number of files that were renamed
	//   - error: An error if the directory cannot be read or files cannot be renamed
	RenameFilesWithPattern(dir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) (int, error)

	// RenameFilesWithPatternMapping renames files in a directory like RenameFilesWithPattern
	// and returns the old-to-new path mapping for each renamed file.
	RenameFilesWithPatternMapping(dir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) ([]RenamedFile, error)

	// MoveAndRenameFilesWithPattern moves files to a target directory and renames them with sequential numbering.
	//
	// Files matching the filter are moved from sourceDir to targetDir and renamed with the pattern
	// {baseName}_00001.ext, {baseName}_00002.ext, etc. Files are sorted by date (EXIF or modification time)
	// first, then by filename if dates are equal, to ensure consistent chronological ordering. File extensions
	// are normalised to lowercase.
	//
	// Before renaming, the original filename is stored in the EXIF OriginalFileName field if it doesn't already
	// exist. This allows tracking of the original filename through subsequent renames.
	//
	// The target directory is created only if there are files to move. If no files match the filter,
	// the target directory is not created and the method returns successfully.
	//
	// Parameters:
	//   - sourceDir: The directory containing files to move
	//   - targetDir: The directory where files will be moved (created if needed and files exist)
	//   - baseName: The base name to use for renamed files
	//   - filter: A function that determines which files should be moved and renamed
	//   - progressChan: Optional channel for progress events
	//
	// Returns:
	//   - int: The number of files that were moved and renamed
	//   - error: An error if directories cannot be accessed or files cannot be moved
	MoveAndRenameFilesWithPattern(sourceDir, targetDir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) (int, error)
}

// fileRenamer implements the FileRenamer interface
type fileRenamer struct {
	et            *exiftool.Exiftool
	dateExtractor *AggregatedFileDateExtractor
	exifWriter    ExifWriter
}

// NewFileRenamer creates a new FileRenamer instance
func NewFileRenamer(et *exiftool.Exiftool) FileRenamer {
	return &fileRenamer{
		et:            et,
		dateExtractor: NewFileDateExtractor(et),
		exifWriter:    NewExifWriter(et),
	}
}

// RenameFilesWithPattern renames files in a directory based on a filter and naming pattern
func (r *fileRenamer) RenameFilesWithPattern(dir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) (int, error) {
	renamed, err := r.renameFilesWithPatternInDir(dir, dir, baseName, filter, progressChan)
	return len(renamed), err
}

// RenameFilesWithPatternMapping renames files in a directory and returns the old-to-new path mapping
func (r *fileRenamer) RenameFilesWithPatternMapping(dir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) ([]RenamedFile, error) {
	return r.renameFilesWithPatternInDir(dir, dir, baseName, filter, progressChan)
}

// MoveAndRenameFilesWithPattern moves files to a target directory and renames them
func (r *fileRenamer) MoveAndRenameFilesWithPattern(sourceDir, targetDir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) (int, error) {
	renamed, err := r.renameFilesWithPatternInDir(sourceDir, targetDir, baseName, filter, progressChan)
	return len(renamed), err
}

// fileWithDate holds a file path, its extracted date, and a stable tie-breaker sort key
type fileWithDate struct {
	path    string
	date    time.Time
	sortKey string
}

// readOriginalSortKey extracts OriginalFileName from metadata for stable tie-breaking,
// falling back to the current basename when metadata is unavailable.
func (r *fileRenamer) readOriginalSortKey(filePath string) string {
	if r.et != nil {
		fileInfos := r.et.ExtractMetadata(filePath)
		if len(fileInfos) > 0 && fileInfos[0].Err == nil {
			if name, err := fileInfos[0].GetString(ExifOriginalFileName); err == nil && name != "" {
				return name
			}
		}
	}
	return filepath.Base(filePath)
}

// verifyNoTargetCollisions ensures no planned target path would overwrite an existing entry
// (including dangling or redirected symlinks) that is not itself being moved in this plan.
func verifyNoTargetCollisions(plan []RenamedFile) error {
	var allSourceInfos []os.FileInfo
	var sourcesByBase map[string][]os.FileInfo
	for _, p := range plan {
		targetInfo, err := os.Lstat(p.NewPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("failed to check target path %s: %w", p.NewPath, err)
		}
		if allSourceInfos == nil {
			allSourceInfos = make([]os.FileInfo, 0, len(plan))
			sourcesByBase = make(map[string][]os.FileInfo, len(plan))
			for _, src := range plan {
				if info, statErr := os.Lstat(src.OldPath); statErr == nil {
					allSourceInfos = append(allSourceInfos, info)
					key := strings.ToLower(filepath.Base(src.OldPath))
					sourcesByBase[key] = append(sourcesByBase[key], info)
				}
			}
		}
		isSource := false
		// Check matching lowercased basename bucket first for O(1) common-case lookup
		for _, srcInfo := range sourcesByBase[strings.ToLower(filepath.Base(p.NewPath))] {
			if os.SameFile(srcInfo, targetInfo) {
				isSource = true
				break
			}
		}
		if !isSource {
			for _, srcInfo := range allSourceInfos {
				if os.SameFile(srcInfo, targetInfo) {
					isSource = true
					break
				}
			}
		}
		if !isSource {
			return fmt.Errorf("target file already exists: %s", p.NewPath)
		}
	}
	return nil
}

// renameFilesWithPatternInDir is the internal implementation
func (r *fileRenamer) renameFilesWithPatternInDir(sourceDir, targetDir, baseName string, filter fileFilter, progressChan chan<- ProgressEvent) ([]RenamedFile, error) {
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	// Collect files matching the filter with their dates
	var filesWithDates []fileWithDate
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filePath := filepath.Join(sourceDir, entry.Name())

		// Skip invalid/corrupted files
		if err := isValidFile(filePath); err != nil {
			logger.Warn("Skipping file", "file", filePath, "reason", err)
			continue
		}

		if filter(filePath) {
			// Extract date for this file
			date, err := r.dateExtractor.GetFileDate(filePath)
			if err != nil {
				logger.Warn("Failed to extract date, using zero time", "file", filePath, "error", err)
				date = time.Time{} // Use zero time as fallback
			}
			filesWithDates = append(filesWithDates, fileWithDate{
				path:    filePath,
				date:    date,
				sortKey: r.readOriginalSortKey(filePath),
			})
		}
	}

	// Nothing to rename
	if len(filesWithDates) == 0 {
		return nil, nil
	}

	// Create target directory only if there are files to move
	if sourceDir != targetDir {
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create target directory: %w", err)
		}
	}

	// Sort files by date (oldest first), then by original filename metadata (or current filename) if dates are equal
	sort.Slice(filesWithDates, func(i, j int) bool {
		if filesWithDates[i].date.Equal(filesWithDates[j].date) {
			if filesWithDates[i].sortKey != filesWithDates[j].sortKey {
				return filesWithDates[i].sortKey < filesWithDates[j].sortKey
			}
			return filesWithDates[i].path < filesWithDates[j].path
		}
		return filesWithDates[i].date.Before(filesWithDates[j].date)
	})

	plan := make([]RenamedFile, len(filesWithDates))
	for i, fileData := range filesWithDates {
		ext := strings.ToLower(filepath.Ext(fileData.path))
		newFileName := fmt.Sprintf("%s_%05d%s", baseName, i+1, ext)
		plan[i] = RenamedFile{
			OldPath: fileData.path,
			NewPath: filepath.Join(targetDir, newFileName),
		}
	}
	if err := verifyNoTargetCollisions(plan); err != nil {
		return nil, err
	}

	// Two-phase rename to avoid overwrites when reordering files (or recovering from leftover temp files)
	totalFiles := len(filesWithDates)
	tempPaths := make([]string, totalFiles)
	runID := time.Now().UnixNano()

	// Phase 1: Write EXIF and rename to temporary names
	for i, fileData := range filesWithDates {
		if progressChan != nil {
			select {
			case progressChan <- ProgressEvent{
				Stage:   "renaming",
				Current: i + 1,
				Total:   totalFiles,
				Message: fmt.Sprintf("Preparing file %d of %d", i+1, totalFiles),
				File:    fileData.path,
			}:
			default:
				logger.Debug("Progress event dropped (channel full)", "stage", "renaming")
			}
		}

		originalName := filepath.Base(fileData.path)
		if _, err := r.exifWriter.WriteOriginalFileNameIfMissing(fileData.path, originalName); err != nil {
			logger.Warn("Failed to write OriginalFileName to EXIF", "file", fileData.path, "error", err)
		}

		tempName := fmt.Sprintf("%s%d_%05d%s", tmpRenamePrefix, runID, i, filepath.Ext(fileData.path))
		tempPath := filepath.Join(targetDir, tempName)

		if err := os.Rename(fileData.path, tempPath); err != nil {
			return nil, fmt.Errorf("failed to rename %s to temp: %w", fileData.path, err)
		}
		tempPaths[i] = tempPath
	}

	// Phase 2: Rename from temporary to final names
	renamed := make([]RenamedFile, totalFiles)
	for i, tempPath := range tempPaths {
		ext := strings.ToLower(filepath.Ext(tempPath))
		newFileName := fmt.Sprintf("%s_%05d%s", baseName, i+1, ext)
		newFilePath := filepath.Join(targetDir, newFileName)

		if err := os.Rename(tempPath, newFilePath); err != nil {
			return nil, fmt.Errorf("failed to rename temp to %s: %w", newFilePath, err)
		}
		renamed[i] = RenamedFile{
			OldPath: filesWithDates[i].path,
			NewPath: newFilePath,
		}
	}

	return renamed, nil
}
