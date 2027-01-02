package pics

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/acm19/pics/internal/logger"
	"github.com/barasher/go-exiftool"
)

// renameFile and removeFile allow tests to simulate cross-device rename and
// post-copy remove failures deterministically across all platforms.
var (
	renameFile = os.Rename
	removeFile  = os.Remove
	chtimesFile = os.Chtimes
)

// moveFile moves src to dst, falling back to an atomic, permission- and
// modification-time-preserving copy followed by removing src when src and dst
// reside on different filesystems.
func moveFile(src, dst string) error {
	err := renameFile(src, dst)
	if err == nil {
		return nil
	}
	if !isCrossDeviceErr(err) {
		return err
	}
	if err := copyFileAtomicPreserveMeta(src, dst); err != nil {
		return err
	}
	return removeFile(src)
}

func copyFileAtomicPreserveMeta(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	tmpFile, err := os.CreateTemp(filepath.Dir(dst), ".pics-move-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	_, copyErr := io.Copy(tmpFile, srcFile)
	chmodErr := tmpFile.Chmod(srcInfo.Mode().Perm())
	syncErr := tmpFile.Sync()
	closeErr := tmpFile.Close()
	if err := errors.Join(copyErr, chmodErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := chtimesFile(tmpPath, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// FileOrganiser defines the interface for organising files
type FileOrganiser interface {
	// OrganiseByDate moves files to date-based directories.
	OrganiseByDate(sourceDir, targetDir string, progressChan chan<- ProgressEvent) error
	// OrganiseVideosAndRenameImages organises videos and live videos into subdirectories and renames images sequentially.
	// Uses FileRenamer which also stores original filenames in metadata before renaming.
	OrganiseVideosAndRenameImages(targetDir string, progressChan chan<- ProgressEvent) error
}

// fileOrganiser implements the FileOrganiser interface
type fileOrganiser struct {
	et            *exiftool.Exiftool
	dateExtractor *AggregatedFileDateExtractor
	extensions    Extensions
	fileRenamer   FileRenamer
	exifWriter    ExifWriter
}

// NewFileOrganiser creates a new FileOrganiser instance
func NewFileOrganiser(et *exiftool.Exiftool) FileOrganiser {
	return &fileOrganiser{
		et:            et,
		dateExtractor: NewFileDateExtractor(et),
		extensions:    NewExtensions(),
		fileRenamer:   NewFileRenamer(et),
		exifWriter:    NewExifWriter(et),
	}
}

// OrganiseByDate moves files to date-based directories
func (o *fileOrganiser) OrganiseByDate(sourceDir, targetDir string, progressChan chan<- ProgressEvent) error {
	logger.Info("OrganiseByDate started", "sourceDir", sourceDir, "targetDir", targetDir)

	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return err
	}
	logger.Info("Directory read complete", "entries", len(entries))

	// Count total files and collect valid HEIC/MOV candidates for live photo pairing
	totalFiles := 0
	var heicPaths, movPaths []string
	for _, entry := range entries {
		if entry.IsDir() || isHiddenFile(entry.Name()) {
			continue
		}
		totalFiles++
		filePath := filepath.Join(sourceDir, entry.Name())
		if isValidFile(filePath) != nil {
			continue
		}
		if o.extensions.IsHEIC(filePath) {
			heicPaths = append(heicPaths, filePath)
		} else if o.extensions.IsMOV(filePath) {
			movPaths = append(movPaths, filePath)
		}
	}
	logger.Debug("Counted files", "totalFiles", totalFiles)

	// Pair live MOV clips with their HEIC photos before moving files so both land in the same date directory
	heicToMov := pairLiveVideos(heicPaths, movPaths, o.et, true)
	movToHEIC := make(map[string]string, len(heicToMov))
	pairedDateCache := make(map[string]time.Time, len(heicToMov))
	for heicPath, movPath := range heicToMov {
		movToHEIC[movPath] = heicPath
		fileDate, err := o.dateExtractor.GetFileDate(heicPath)
		if err != nil {
			logger.Error("Failed to get file date for paired HEIC", "file", filepath.Base(heicPath), "error", err)
			return err
		}
		pairedDateCache[heicPath] = fileDate
	}

	pairedDestPaths := make(map[string]string, len(heicToMov)*2)
	reservedPaths := make(map[string]bool, len(heicToMov)*2)

	current := 0
	for _, entry := range entries {
		if entry.IsDir() || isHiddenFile(entry.Name()) {
			continue
		}
		filePath := filepath.Join(sourceDir, entry.Name())

		// Skip invalid/corrupted files
		if err := isValidFile(filePath); err != nil {
			logger.Warn("Skipping file", "file", entry.Name(), "reason", err)
			continue
		}

		current++

		// Emit progress event
		if progressChan != nil {
			select {
			case progressChan <- ProgressEvent{
				Stage:   "organising",
				Current: current,
				Total:   totalFiles,
				Message: fmt.Sprintf("Organising file %d of %d", current, totalFiles),
				File:    filePath,
			}:
			default:
				logger.Debug("Progress event dropped (channel full)", "stage", "organising")
			}
		}

		// Use the paired HEIC date for live videos (and cached date for the HEIC itself)
		var fileDate time.Time
		if cached, ok := pairedDateCache[filePath]; ok {
			fileDate = cached
		} else if pairedHEIC, ok := movToHEIC[filePath]; ok {
			fileDate = pairedDateCache[pairedHEIC]
			logger.Debug("Using paired HEIC date for live video", "video", entry.Name(), "heic", filepath.Base(pairedHEIC), "date", fileDate)
		} else {
			logger.Debug("Extracting date", "file", entry.Name(), "current", current, "total", totalFiles)
			fileDate, err = o.dateExtractor.GetFileDate(filePath)
			if err != nil {
				logger.Error("Failed to get file date", "file", entry.Name(), "error", err)
				return err
			}
			logger.Debug("Date extracted", "file", entry.Name(), "date", fileDate)
		}

		dirName := fileDate.Format("2006 01 January 02")
		destDir := filepath.Join(targetDir, dirName)
		if err := os.MkdirAll(destDir, 0755); err != nil {
			return err
		}
		dstPath, err := resolveOrganiseDestPath(filePath, entry.Name(), destDir, heicToMov, movToHEIC, pairedDestPaths, reservedPaths)
		if err != nil {
			return err
		}
		if err := moveFile(filePath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

// OrganiseVideosAndRenameImages organises videos and live videos into subdirectories and renames images sequentially
func (o *fileOrganiser) OrganiseVideosAndRenameImages(targetDir string, progressChan chan<- ProgressEvent) error {
	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return err
	}

	// Count total directories (skipping hidden dot directories)
	totalDirs := 0
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			totalDirs++
		}
	}

	current := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dirPath := filepath.Join(targetDir, entry.Name())
		current++

		// Emit progress event
		if progressChan != nil {
			select {
			case progressChan <- ProgressEvent{
				Stage:   "organising",
				Current: current,
				Total:   totalDirs,
				Message: fmt.Sprintf("Organising directory %d of %d", current, totalDirs),
				File:    dirPath,
			}:
			default:
				logger.Debug("Progress event dropped (channel full)", "stage", "organising")
			}
		}

		parts := strings.Fields(entry.Name())
		if len(parts) < 4 {
			return fmt.Errorf("unexpected directory name format: %s", entry.Name())
		}
		datePrefix := strings.Join(parts[:4], " ")
		parsedDate, err := time.Parse("2006 01 January 02", datePrefix)
		if err != nil || parsedDate.Format("2006 01 January 02") != datePrefix {
			return fmt.Errorf("unexpected directory name format: %s", entry.Name())
		}
		baseName := strings.Join(parts, "_")

		logger.Debug("Organising directory", "path", dirPath, "name", entry.Name())

		pairing, err := discoverDirectoryLiveVideos(dirPath, o.et, o.extensions)
		if err != nil {
			return err
		}

		if err := o.organiseVideos(dirPath, baseName, pairing.pairedRootMovs, progressChan); err != nil {
			return err
		}
		if err := renameImagesAndLiveVideos(dirPath, baseName, o.fileRenamer, o.exifWriter, o.et, o.extensions, pairing, progressChan); err != nil {
			return err
		}
	}
	return nil
}

// organiseVideos moves non-live video files to a videos subdirectory and renames them sequentially
func (o *fileOrganiser) organiseVideos(dir string, baseName string, pairedRootMovs map[string]bool, progressChan chan<- ProgressEvent) error {
	isNormalVideo := func(filePath string) bool {
		return o.extensions.IsVideo(filePath) && !pairedRootMovs[filePath]
	}

	videosDir := filepath.Join(dir, videosDirName)
	info, err := os.Stat(videosDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to stat %s directory: %w", videosDirName, err)
	}
	if err == nil && info.IsDir() {
		// Incremental parse into a directory that already has videos/: move new normal videos in
		// keeping their original names (disambiguating only on collision), then re-sort and rename all.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("failed to read directory: %w", err)
		}
		moved := 0
		for _, entry := range entries {
			if entry.IsDir() || isHiddenFile(entry.Name()) {
				continue
			}
			srcPath := filepath.Join(dir, entry.Name())
			if isValidFile(srcPath) != nil || !isNormalVideo(srcPath) {
				continue
			}
			dstPath, err := uniquePathInDir(videosDir, entry.Name())
			if err != nil {
				return fmt.Errorf("failed to resolve destination path in %s: %w", videosDirName, err)
			}
			if err := moveFile(srcPath, dstPath); err != nil {
				return fmt.Errorf("failed to move video %s to %s: %w", srcPath, dstPath, err)
			}
			moved++
		}
		if moved > 0 {
			_, err = o.fileRenamer.RenameFilesWithPattern(videosDir, baseName, o.extensions.IsVideo, progressChan)
			return err
		}
		return nil
	}

	_, err = o.fileRenamer.MoveAndRenameFilesWithPattern(dir, videosDir, baseName, isNormalVideo, progressChan)
	return err
}

// resolveOrganiseDestPath resolves a collision-free destination path in destDir,
// keeping paired HEIC/MOV names synchronised so live photo pairing is preserved.
func resolveOrganiseDestPath(
	filePath string,
	name string,
	destDir string,
	heicToMov map[string]string,
	movToHEIC map[string]string,
	pairedDestPaths map[string]string,
	reservedPaths map[string]bool,
) (string, error) {
	if dst, ok := pairedDestPaths[filePath]; ok {
		return dst, nil
	}

	if movPath, ok := heicToMov[filePath]; ok {
		hDst, mDst, err := uniquePairPathsInDir(destDir, name, filepath.Base(movPath), reservedPaths)
		if err != nil {
			return "", err
		}
		pairedDestPaths[filePath] = hDst
		pairedDestPaths[movPath] = mDst
		reservedPaths[strings.ToLower(hDst)] = true
		reservedPaths[strings.ToLower(mDst)] = true
		return hDst, nil
	}

	if heicPath, ok := movToHEIC[filePath]; ok {
		hDst, mDst, err := uniquePairPathsInDir(destDir, filepath.Base(heicPath), name, reservedPaths)
		if err != nil {
			return "", err
		}
		pairedDestPaths[heicPath] = hDst
		pairedDestPaths[filePath] = mDst
		reservedPaths[strings.ToLower(hDst)] = true
		reservedPaths[strings.ToLower(mDst)] = true
		return mDst, nil
	}

	dst, err := uniquePathInDirExcluding(destDir, name, reservedPaths)
	if err != nil {
		return "", err
	}
	reservedPaths[strings.ToLower(dst)] = true
	return dst, nil
}

// pathAvailable reports whether candidate is neither reserved (case-insensitively)
// nor already present on disk (including dangling symlinks).
func pathAvailable(candidate string, reserved map[string]bool) (bool, error) {
	if reserved[strings.ToLower(candidate)] {
		return false, nil
	}
	_, err := os.Lstat(candidate)
	if err == nil {
		return false, nil
	}
	if os.IsNotExist(err) {
		return true, nil
	}
	return false, err
}

// uniquePairPathsInDir returns unused destination paths in dir for a paired HEIC/MOV pair.
// When both files share a stem (case-insensitively), any collision suffix is applied to both
// using the HEIC stem so the pair stays stem-matched.
func uniquePairPathsInDir(dir, heicName, movName string, reserved map[string]bool) (string, string, error) {
	heicExt := filepath.Ext(heicName)
	heicStem := strings.TrimSuffix(heicName, heicExt)
	movExt := filepath.Ext(movName)
	movStem := strings.TrimSuffix(movName, movExt)
	if strings.EqualFold(heicStem, movStem) {
		movStem = heicStem
	}

	for i := 0; ; i++ {
		var hCand, mCand string
		if i == 0 {
			hCand = filepath.Join(dir, heicName)
			mCand = filepath.Join(dir, movName)
		} else {
			hCand = filepath.Join(dir, fmt.Sprintf("%s_%d%s", heicStem, i, heicExt))
			mCand = filepath.Join(dir, fmt.Sprintf("%s_%d%s", movStem, i, movExt))
		}

		hFree, err := pathAvailable(hCand, reserved)
		if err != nil {
			return "", "", err
		}
		mFree, err := pathAvailable(mCand, reserved)
		if err != nil {
			return "", "", err
		}
		if hFree && mFree {
			return hCand, mCand, nil
		}
	}
}

// uniquePathInDir returns filepath.Join(dir, name) if unused, otherwise appends a numeric suffix before the extension.
func uniquePathInDir(dir, name string) (string, error) {
	return uniquePathInDirExcluding(dir, name, nil)
}

func uniquePathInDirExcluding(dir, name string, reserved map[string]bool) (string, error) {
	candidate := filepath.Join(dir, name)
	free, err := pathAvailable(candidate, reserved)
	if err != nil {
		return "", err
	}
	if free {
		return candidate, nil
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		free, err := pathAvailable(candidate, reserved)
		if err != nil {
			return "", err
		}
		if free {
			return candidate, nil
		}
	}
}
