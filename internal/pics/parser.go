package pics

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acm19/pics/internal/logger"
)

// MediaParser defines the interface for parsing and organising media files
type MediaParser interface {
	// Parse processes media files from source to target directory
	Parse(sourceDir, targetDir string, opts ParseOptions) error
}

// mediaParser implements the MediaParser interface
type mediaParser struct {
	compressor ImageCompressor
	organiser  FileOrganiser
	extensions Extensions
	stats      FileStats
	exifWriter ExifWriter
}

// NewMediaParser creates a new MediaParser with custom binary paths and shared exiftool instance
func NewMediaParser(jpegoptimPath string, organiser FileOrganiser, exifWriter ExifWriter) MediaParser {
	return &mediaParser{
		compressor: NewImageCompressorWithPath(jpegoptimPath),
		organiser:  organiser,
		extensions: NewExtensions(),
		stats:      NewFileStats(),
		exifWriter: exifWriter,
	}
}

// Parse processes media files from source to target directory
func (p *mediaParser) Parse(sourceDir, targetDir string, opts ParseOptions) error {
	if err := p.stats.ValidateDirectories(sourceDir, targetDir); err != nil {
		return err
	}

	sourceDir = strings.TrimSuffix(sourceDir, "/")
	targetDir = strings.TrimSuffix(targetDir, "/")

	// Stage files next to TARGET_DIR by default so that moving them into place
	// stays on one filesystem and can use an atomic rename instead of a copy.
	tmpTarget, err := createStagingDir(sourceDir, targetDir, opts.TempDir)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpTarget)
	logger.Info("Created staging directory", "path", tmpTarget)

	logger.Info("Processing media files (copy and compress)", "source", sourceDir, "target", tmpTarget)
	processStart := time.Now()
	if err := p.copyAndCompressFiles(sourceDir, tmpTarget, opts); err != nil {
		return fmt.Errorf("failed to process media files: %w", err)
	}
	processDuration := time.Since(processStart)
	logger.Info("Processing completed", "duration_seconds", processDuration.Seconds())

	logger.Info("Organising files by date")
	if err := p.organiser.OrganiseByDate(tmpTarget, targetDir, opts.ProgressChan); err != nil {
		return fmt.Errorf("failed to organise by date: %w", err)
	}

	logger.Info("Organising videos and renaming images")
	if err := p.organiser.OrganiseVideosAndRenameImages(targetDir, opts.ProgressChan); err != nil {
		return fmt.Errorf("failed to organise videos and rename images: %w", err)
	}

	logger.Info("Processing complete")
	return nil
}

// stagingDirPattern is the name pattern of the hidden staging directory Parse creates.
const stagingDirPattern = ".pics-tmp-*"

// createStagingDir creates the temporary directory that Parse stages copied media in.
// Unless tempDir is set, the staging directory is a hidden sibling of targetDir so that
// staged files stay on the same filesystem as targetDir and can be moved into it with an
// atomic rename rather than a cross-device copy. A custom tempDir must be an existing
// directory that does not overlap sourceDir.
func createStagingDir(sourceDir, targetDir, tempDir string) (string, error) {
	parent := filepath.Dir(filepath.Clean(targetDir))
	if tempDir != "" {
		if err := validateStagingParent(sourceDir, tempDir); err != nil {
			return "", err
		}
		parent = tempDir
	}

	stagingDir, err := os.MkdirTemp(parent, stagingDirPattern)
	if err != nil {
		if tempDir == "" {
			return "", fmt.Errorf("failed to create staging directory next to TARGET_DIR: %w (use --temp-dir to stage elsewhere)", err)
		}
		return "", fmt.Errorf("failed to create staging directory in TEMP_DIR: %w", err)
	}
	return stagingDir, nil
}

// validateStagingParent rejects a TempDir that is not a directory or that is SOURCE_DIR
// or inside it, because staging there would make Parse discover its own staged files.
func validateStagingParent(sourceDir, tempDir string) error {
	tempInfo, err := os.Stat(tempDir)
	if err != nil || !tempInfo.IsDir() {
		return fmt.Errorf("TEMP_DIR is not a valid directory: %s", tempDir)
	}

	sourceInfo, err := os.Stat(sourceDir)
	if err != nil || !sourceInfo.IsDir() {
		return fmt.Errorf("SOURCE_DIR is not a valid directory: %s", sourceDir)
	}

	absSource := resolveDirPath(sourceDir)
	absTemp := resolveDirPath(tempDir)
	if absSource == absTemp || isSubpath(absSource, absTemp) || hasAncestorSameFile(absTemp, sourceInfo) {
		return fmt.Errorf("TEMP_DIR (%s) must not be SOURCE_DIR or inside SOURCE_DIR (%s)", absTemp, absSource)
	}
	return nil
}

type fileToProcess struct {
	srcPath     string
	destPath    string
	isJPEG      bool
	isLiveVideo bool
}

// copyAndCompressFiles copies and optionally compresses files in parallel using a worker pool
func (p *mediaParser) copyAndCompressFiles(sourceDir, tmpTarget string, opts ParseOptions) error {
	// Count total files upfront for accurate progress reporting
	logger.Info("Counting files", "source", sourceDir)
	totalFiles, err := p.stats.GetFileCount(sourceDir)
	if err != nil {
		return fmt.Errorf("failed to count files: %w", err)
	}
	logger.Info("File count complete", "total", totalFiles)

	// List unsupported files that will be ignored
	unsupportedFiles, err := p.stats.GetUnsupportedFiles(sourceDir)
	if err != nil {
		return fmt.Errorf("failed to get unsupported files: %w", err)
	}
	if len(unsupportedFiles) > 0 {
		logger.Info("The following files will be ignored (unsupported formats)", "count", len(unsupportedFiles))
		for _, file := range unsupportedFiles {
			logger.Info("  - " + file)
		}
	}

	// Determine number of workers
	numWorkers := opts.MaxConcurrency
	if numWorkers <= 0 {
		numWorkers = 100 // Default if unlimited
	}

	jobs := make(chan fileToProcess, numWorkers)
	var (
		wg     sync.WaitGroup
		errsMu sync.Mutex
		errs   []error
	)
	recordErr := func(err error) {
		errsMu.Lock()
		errs = append(errs, err)
		errsMu.Unlock()
	}

	// Track progress
	var processedCount atomic.Int64
	var totalCount atomic.Int64
	totalCount.Store(int64(totalFiles)) // Set total upfront

	// Start worker pool first
	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go p.processFileWorker(jobs, recordErr, opts, &wg, &processedCount, &totalCount)
	}

	// Discover files in background (feeds workers as it discovers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		p.discoverFiles(sourceDir, tmpTarget, jobs)
	}()

	wg.Wait()

	// Return all errors if any occurred
	if len(errs) > 0 {
		if len(errs) > 1 {
			logger.Error("Multiple errors occurred during processing", "error_count", len(errs))
			for i, err := range errs {
				logger.Error("Processing error", "index", i+1, "error", err)
			}
		}
		return errors.Join(errs...)
	}

	return nil
}

// processFileWorker processes files from the jobs channel
func (p *mediaParser) processFileWorker(jobs <-chan fileToProcess, recordErr func(error), opts ParseOptions, wg *sync.WaitGroup, processedCount *atomic.Int64, totalCount *atomic.Int64) {
	defer wg.Done()
	for file := range jobs {
		logger.Debug("Copying file", "from", file.srcPath, "to", file.destPath)

		// Increment processed count
		processedCount.Add(1)

		// Emit copying progress event
		if opts.ProgressChan != nil {
			current := processedCount.Load()
			total := totalCount.Load()

			select {
			case opts.ProgressChan <- ProgressEvent{
				Stage:   "copying",
				Current: int(current),
				Total:   int(total),
				Message: fmt.Sprintf("Copying file %d of %d", current, total),
				File:    file.srcPath,
			}:
			default:
				logger.Debug("Progress event dropped (channel full)", "stage", "copying")
			}
		}

		if err := copyFilePreserveTime(file.srcPath, file.destPath); err != nil {
			recordErr(fmt.Errorf("failed to copy %s: %w", file.srcPath, err))
			continue
		}

		// Store the original filename in metadata (before prefix was added)
		originalName := filepath.Base(file.srcPath)
		if file.isLiveVideo {
			if _, err := p.exifWriter.WriteVideoOriginalFileNameIfMissing(file.destPath, originalName); err != nil {
				logger.Warn("Failed to write original filename to live video", "file", file.srcPath, "error", err)
				// Continue processing even if metadata write fails
			} else {
				logger.Debug("Stored original filename in live video metadata", "original", originalName, "dest", file.destPath)
			}
		} else if _, err := p.exifWriter.WriteOriginalFileNameIfMissing(file.destPath, originalName); err != nil {
			logger.Warn("Failed to write original filename to EXIF", "file", file.srcPath, "error", err)
			// Continue processing even if EXIF write fails
		} else {
			logger.Debug("Stored original filename in EXIF", "original", originalName, "dest", file.destPath)
		}

		if file.isJPEG && opts.CompressJPEGs {
			logger.Debug("Compressing file", "path", file.destPath)

			// Emit compression progress event
			if opts.ProgressChan != nil {
				current := processedCount.Load()
				total := totalCount.Load()

				select {
				case opts.ProgressChan <- ProgressEvent{
					Stage:   "compressing",
					Current: int(current),
					Total:   int(total),
					Message: fmt.Sprintf("Compressing file %d of %d", current, total),
					File:    file.destPath,
				}:
				default:
					logger.Debug("Progress event dropped (channel full)", "stage", "compressing")
				}
			}

			if err := p.compressor.CompressFile(file.destPath, opts.JPEGQuality); err != nil {
				// Log warning and continue with uncompressed file
				// This handles files with minor corruption (e.g., extraneous data after JPEG end marker)
				logger.Warn("Failed to compress file, continuing with uncompressed version", "file", file.destPath, "error", err)
			}
		}

		logger.Debug("Finished processing file", "path", file.destPath)
	}
}

// discoverFiles walks directories recursively and sends files to the jobs channel
func (p *mediaParser) discoverFiles(sourceDir, tmpTarget string, jobs chan<- fileToProcess) {
	defer close(jobs)
	logger.Info("Discovering files to process", "source", sourceDir)

	cleanSourceDir := resolveWalkRoot(sourceDir)
	heicStemsByDir := make(map[string]map[string]struct{})
	dirIDs := make(map[string]int)
	nextDirID := 0

	filepath.Walk(cleanSourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			logger.Debug("Error accessing path", "path", path, "error", err)
			return err
		}

		// Skip dot files and dot directories, but never skip the root directory itself
		if filepath.Clean(path) != cleanSourceDir && strings.HasPrefix(info.Name(), ".") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if info.IsDir() {
			return nil
		}

		if !info.Mode().IsRegular() {
			logger.Warn("Skipping non-regular file", "file", path)
			return nil
		}

		// Skip invalid/corrupted files
		if err := isValidFile(path); err != nil {
			logger.Warn("Skipping file", "file", path, "reason", err)
			return nil
		}

		if p.extensions.IsSupported(path) {
			// Calculate relative path from source directory for prefixing
			relPath, err := filepath.Rel(cleanSourceDir, path)
			if err != nil {
				logger.Debug("Failed to calculate relative path", "path", path, "error", err)
				return err
			}

			// Assign a unique monotonic directory ID per directory so distinct paths never collide
			// while sibling files (e.g. HEIC/MOV pairs) in the same directory share the same prefix
			relDir := filepath.Dir(relPath)
			dirID, ok := dirIDs[relDir]
			if !ok {
				dirID = nextDirID
				dirIDs[relDir] = dirID
				nextDirID++
			}

			destPath := filepath.Join(tmpTarget, fmt.Sprintf("d%06d-%s", dirID, filepath.Base(path)))
			logger.Debug("Discovered file", "path", path, "dest", destPath)

			jobs <- fileToProcess{
				srcPath:     path,
				destPath:    destPath,
				isJPEG:      p.extensions.IsJPEG(path),
				isLiveVideo: p.hasSiblingHEIC(path, heicStemsByDir),
			}
		}
		return nil
	})
}

// hasSiblingHEIC returns true if filePath is a MOV file with a valid HEIC file of the same stem
// (case-insensitive) in the same directory.
func (p *mediaParser) hasSiblingHEIC(filePath string, cache map[string]map[string]struct{}) bool {
	if !p.extensions.IsMOV(filePath) {
		return false
	}

	dir := filepath.Dir(filePath)
	stems, cached := cache[dir]
	if !cached {
		stems = make(map[string]struct{})
		entries, err := os.ReadDir(dir)
		if err != nil {
			logger.Warn("Failed to read directory while checking for sibling HEIC files", "dir", dir, "error", err)
		} else {
			for _, entry := range entries {
				if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !entry.Type().IsRegular() {
					continue
				}
				candidate := filepath.Join(dir, entry.Name())
				if p.extensions.IsHEIC(candidate) && isValidFile(candidate) == nil {
					stems[strings.ToLower(fileStem(candidate))] = struct{}{}
				}
			}
		}
		cache[dir] = stems
	}

	_, ok := stems[strings.ToLower(fileStem(filePath))]
	return ok
}

// copyAndClose copies all bytes from src to dst and explicitly closes dst,
// returning any copy error first or else any close error.
func copyAndClose(dst io.WriteCloser, src io.Reader) (int64, error) {
	bytesWritten, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return bytesWritten, copyErr
	}
	if closeErr != nil {
		return bytesWritten, closeErr
	}
	return bytesWritten, nil
}

// copyFilePreserveTime copies a file and preserves its modification time
func copyFilePreserveTime(src, dst string) error {
	logger.Debug("Starting file copy", "from", src, "to", dst)

	srcInfo, err := os.Stat(src)
	if err != nil {
		logger.Debug("Failed to stat source file", "file", src, "error", err)
		return err
	}

	srcFile, err := os.Open(src)
	if err != nil {
		logger.Debug("Failed to open source file", "file", src, "error", err)
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.Create(dst)
	if err != nil {
		logger.Debug("Failed to create destination file", "file", dst, "error", err)
		return err
	}

	bytesWritten, err := copyAndClose(dstFile, srcFile)
	if err != nil {
		_ = os.Remove(dst)
		logger.Debug("Failed to copy file contents", "from", src, "to", dst, "error", err)
		return err
	}

	logger.Debug("File copied successfully", "from", src, "to", dst, "bytes", bytesWritten)

	if err := os.Chtimes(dst, time.Now(), srcInfo.ModTime()); err != nil {
		logger.Debug("Failed to preserve modification time", "file", dst, "error", err)
		return err
	}

	logger.Debug("Modification time preserved", "file", dst, "modTime", srcInfo.ModTime())
	return nil
}
