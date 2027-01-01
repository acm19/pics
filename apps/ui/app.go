package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/acm19/pics/internal/logger"
	"github.com/acm19/pics/internal/pics"
	"github.com/barasher/go-exiftool"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	minJPEGQuality            = 1
	maxJPEGQuality            = 100
	minMaxConcurrency         = 1
	maxMaxConcurrency         = 500
	minRestoreDays            = 1
	maxRestoreDays            = 365
	defaultBackupConcurrency  = 10
	defaultRestoreConcurrency = 10

	eventParseProgress   = "parse:progress"
	eventBackupProgress  = "backup:progress"
	eventThawProgress    = "thaw:progress"
	eventRestoreProgress = "restore:progress"
)

var (
	_ application.ServiceStartup  = (*App)(nil)
	_ application.ServiceShutdown = (*App)(nil)
)

// App struct manages desktop application state and Wails v3 service operations.
type App struct {
	ctx              context.Context
	app              *application.App
	exiftoolPath     string
	jpegoptimPath    string
	toolsDir         string
	toolsCleanupOnce sync.Once
	exiftool         *exiftool.Exiftool
	exiftoolErr      error
	renamer          pics.DirectoryRenamer

	opMu         sync.Mutex
	shuttingDown bool
	opRunning    bool
	opCancel     context.CancelFunc
	opWg         sync.WaitGroup
	shutdownOnce sync.Once

	// Overridable hooks for unit testing.
	emitEvent             func(eventName string, data any)
	newBackup             func(ctx context.Context) (pics.Backup, error)
	currentWindow         func() application.Window
	openDirectoryDialogue func(dialogue *application.OpenFileDialogStruct) (string, error)
}

// ExiftoolStatus describes whether the bundled exiftool process initialised cleanly.
type ExiftoolStatus struct {
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

// NewApp creates a new App service instance.
func NewApp(exiftoolPath, jpegoptimPath, toolsDir string) *App {
	app := &App{
		exiftoolPath:  exiftoolPath,
		jpegoptimPath: jpegoptimPath,
		toolsDir:      toolsDir,
	}

	var etOpts []func(*exiftool.Exiftool) error
	if strings.TrimSpace(exiftoolPath) != "" {
		etOpts = append(etOpts, exiftool.SetExiftoolBinaryPath(exiftoolPath))
	}

	// Initialise single exiftool instance for reuse
	et, err := exiftool.NewExiftool(etOpts...)
	if err != nil {
		logger.Error("Failed to initialise exiftool", "error", err)
		app.exiftoolErr = err
		return app
	}

	app.exiftool = et
	app.renamer = pics.NewDirectoryRenamerWithExiftoolPath(et, exiftoolPath)
	return app
}

func (a *App) setApplication(app *application.App) {
	a.opMu.Lock()
	a.app = app
	a.opMu.Unlock()
}

// ServiceStartup is called by Wails when the application starts.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.opMu.Lock()
	a.ctx = ctx
	a.opMu.Unlock()
	logger.Info("Application started", "version", version)
	return nil
}

// ServiceShutdown is called by Wails when the application terminates.
func (a *App) ServiceShutdown() error {
	var closeErr error
	a.shutdownOnce.Do(func() {
		logger.Info("Application shutting down")

		a.opMu.Lock()
		a.shuttingDown = true
		cancel := a.opCancel
		a.opMu.Unlock()

		if cancel != nil {
			cancel()
		}

		// Wait for any active operation to finish before closing exiftool.
		a.opWg.Wait()

		a.opMu.Lock()
		et := a.exiftool
		a.exiftool = nil
		a.renamer = nil
		a.opMu.Unlock()

		if et != nil {
			if err := et.Close(); err != nil {
				logger.Error("Failed to close exiftool", "error", err)
				closeErr = err
			}
		}
		a.cleanupToolsDir()
	})
	return closeErr
}

// cleanupToolsDir removes the private temporary directory holding extracted binaries.
func (a *App) cleanupToolsDir() {
	a.toolsCleanupOnce.Do(func() {
		if a.toolsDir == "" {
			return
		}
		if err := os.RemoveAll(a.toolsDir); err != nil {
			logger.Error("Failed to clean up tools directory", "path", a.toolsDir, "error", err)
		}
	})
}

// beginOperation serialises active operations and ties them to a cancellable context
// that is cancelled on application shutdown.
func (a *App) beginOperation() (context.Context, func(), error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()

	if a.shuttingDown {
		return nil, nil, fmt.Errorf("application is shutting down")
	}
	if a.opRunning {
		return nil, nil, fmt.Errorf("another operation is already in progress")
	}

	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	opCtx, cancel := context.WithCancel(baseCtx)
	a.opRunning = true
	a.opCancel = cancel
	a.opWg.Add(1)

	finish := func() {
		cancel()
		a.opMu.Lock()
		a.opRunning = false
		a.opCancel = nil
		a.opMu.Unlock()
		a.opWg.Done()
	}

	return opCtx, finish, nil
}

// startProgressForwarder creates a per-operation progress channel and forwards events
// to the frontend until stop is called. Calling stop closes the channel and waits until
// all buffered events have been emitted so trailing events cannot overwrite completion state.
func (a *App) startProgressForwarder(eventName, operation string) (chan pics.ProgressEvent, func()) {
	ch := make(chan pics.ProgressEvent, 100)
	done := make(chan struct{})

	go func() {
		defer close(done)
		for event := range ch {
			a.emitProgress(eventName, operation, event)
		}
	}()

	stop := func() {
		close(ch)
		<-done
	}
	return ch, stop
}

func (a *App) emitProgress(eventName, operation string, event pics.ProgressEvent) {
	payload := map[string]any{
		"operation": operation,
		"stage":     event.Stage,
		"current":   event.Current,
		"total":     event.Total,
		"message":   event.Message,
		"file":      event.File,
	}

	a.opMu.Lock()
	emitFn := a.emitEvent
	app := a.app
	shuttingDown := a.shuttingDown
	a.opMu.Unlock()

	if shuttingDown {
		return
	}
	if emitFn != nil {
		emitFn(eventName, payload)
		return
	}
	if app != nil {
		app.Event.Emit(eventName, payload)
	}
}

func (a *App) createBackup(ctx context.Context) (pics.Backup, error) {
	if a.newBackup != nil {
		return a.newBackup(ctx)
	}
	return pics.NewS3Backup(ctx)
}

// GetExiftoolStatus reports whether exiftool initialised successfully at startup.
func (a *App) GetExiftoolStatus() ExiftoolStatus {
	a.opMu.Lock()
	et := a.exiftool
	etErr := a.exiftoolErr
	a.opMu.Unlock()

	if et != nil {
		return ExiftoolStatus{Available: true}
	}
	if etErr != nil {
		return ExiftoolStatus{Available: false, Error: etErr.Error()}
	}
	return ExiftoolStatus{Available: false, Error: "exiftool is not available"}
}

func (a *App) snapshotExiftool() (*exiftool.Exiftool, error) {
	a.opMu.Lock()
	et := a.exiftool
	etErr := a.exiftoolErr
	a.opMu.Unlock()

	if et == nil {
		if etErr != nil {
			return nil, fmt.Errorf("exiftool is not available: %w", etErr)
		}
		return nil, fmt.Errorf("exiftool is not available")
	}
	return et, nil
}

// ParseOptions holds options for the Parse operation.
type ParseOptions struct {
	SourceDir      string `json:"sourceDir"`
	TargetDir      string `json:"targetDir"`
	CompressJPEGs  bool   `json:"compressJPEGs"`
	JPEGQuality    int    `json:"jpegQuality"`
	MaxConcurrency int    `json:"maxConcurrency"`
}

// Parse processes media files from source to target directory.
func (a *App) Parse(opts ParseOptions) error {
	sourceDir, err := validateExistingDir(opts.SourceDir, "source")
	if err != nil {
		return err
	}
	targetDir, err := validateExistingDir(opts.TargetDir, "target")
	if err != nil {
		return err
	}

	if opts.CompressJPEGs {
		if opts.JPEGQuality < minJPEGQuality || opts.JPEGQuality > maxJPEGQuality {
			return fmt.Errorf("JPEG quality must be between %d and %d, got %d", minJPEGQuality, maxJPEGQuality, opts.JPEGQuality)
		}
	} else if opts.JPEGQuality != 0 && (opts.JPEGQuality < minJPEGQuality || opts.JPEGQuality > maxJPEGQuality) {
		return fmt.Errorf("JPEG quality must be between %d and %d, got %d", minJPEGQuality, maxJPEGQuality, opts.JPEGQuality)
	}

	if opts.MaxConcurrency < minMaxConcurrency || opts.MaxConcurrency > maxMaxConcurrency {
		return fmt.Errorf("max concurrency must be between %d and %d, got %d", minMaxConcurrency, maxMaxConcurrency, opts.MaxConcurrency)
	}

	_, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	et, err := a.snapshotExiftool()
	if err != nil {
		return err
	}

	logger.Info("Starting parse operation", "source", sourceDir, "target", targetDir)

	// Create file organiser with shared exiftool instance and custom bundled binary path
	organiser := pics.NewFileOrganiserWithExiftoolPath(et, a.exiftoolPath)

	// Create EXIF writer with shared exiftool instance and custom bundled binary path
	exifWriter := pics.NewExifWriterWithPath(et, a.exiftoolPath)

	// Create media parser with custom binary paths, organiser, and EXIF writer
	parser := pics.NewMediaParser(a.jpegoptimPath, organiser, exifWriter)

	progressChan, stopProgress := a.startProgressForwarder(eventParseProgress, "parse")
	defer stopProgress()

	// Create parse options with per-operation progress channel
	parseOpts := pics.ParseOptions{
		CompressJPEGs:  opts.CompressJPEGs,
		JPEGQuality:    opts.JPEGQuality,
		MaxConcurrency: opts.MaxConcurrency,
		TempDirName:    ".pics-temp",
		ProgressChan:   progressChan,
	}

	// Execute parse; deferred stopProgress flushes all progress events before finishOp runs
	if err := parser.Parse(sourceDir, targetDir, parseOpts); err != nil {
		logger.Error("Parse operation failed", "error", err)
		return err
	}

	logger.Info("Parse operation completed successfully")
	return nil
}

// BackupOptions holds options for the Backup operation.
type BackupOptions struct {
	SourceDir string `json:"sourceDir"`
	Bucket    string `json:"bucket"`
}

// Backup creates tar.gz archives and uploads them to S3.
func (a *App) Backup(opts BackupOptions) error {
	sourceDir, err := validateExistingDir(opts.SourceDir, "source")
	if err != nil {
		return err
	}

	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		return fmt.Errorf("S3 bucket name is required")
	}

	opCtx, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	logger.Info("Starting backup operation", "source", sourceDir, "bucket", bucket)

	backup, err := a.createBackup(opCtx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	progressChan, stopProgress := a.startProgressForwarder(eventBackupProgress, "backup")
	defer stopProgress()

	if err := backup.BackupDirectories(opCtx, sourceDir, bucket, defaultBackupConcurrency, progressChan); err != nil {
		logger.Error("Backup operation failed", "error", err)
		return err
	}

	logger.Info("Backup operation completed successfully")
	return nil
}

// ThawOptions holds options for the Glacier Thaw operation.
type ThawOptions struct {
	Bucket         string `json:"bucket"`
	FromFilter     string `json:"fromFilter"`
	ToFilter       string `json:"toFilter"`
	Tier           string `json:"tier"`
	RestoreDays    int    `json:"restoreDays"`
	MaxConcurrency int    `json:"maxConcurrency"`
}

// Thaw initiates Glacier / Deep Archive restore requests for archived objects in S3.
func (a *App) Thaw(opts ThawOptions) error {
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		return fmt.Errorf("S3 bucket name is required")
	}

	filter, err := parseRestoreFilter(opts.FromFilter, opts.ToFilter)
	if err != nil {
		return err
	}

	tier, err := normaliseThawTier(opts.Tier)
	if err != nil {
		return err
	}

	defaults := pics.DefaultThawOptions()
	restoreDays := opts.RestoreDays
	if restoreDays == 0 {
		restoreDays = defaults.RestoreDays
	}
	if restoreDays < minRestoreDays || restoreDays > maxRestoreDays {
		return fmt.Errorf("restore days must be between %d and %d, got %d", minRestoreDays, maxRestoreDays, restoreDays)
	}

	maxConcurrency := opts.MaxConcurrency
	if maxConcurrency == 0 {
		maxConcurrency = defaults.MaxConcurrency
	}
	if maxConcurrency < minMaxConcurrency || maxConcurrency > maxMaxConcurrency {
		return fmt.Errorf("max concurrency must be between %d and %d, got %d", minMaxConcurrency, maxMaxConcurrency, maxConcurrency)
	}

	opCtx, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	logger.Info("Starting thaw operation",
		"bucket", bucket,
		"from", strings.TrimSpace(opts.FromFilter),
		"to", strings.TrimSpace(opts.ToFilter),
		"tier", tier,
		"restore_days", restoreDays,
		"concurrency", maxConcurrency)

	backup, err := a.createBackup(opCtx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	thawOpts := pics.ThawOptions{
		Filter:         filter,
		Tier:           tier,
		RestoreDays:    restoreDays,
		MaxConcurrency: maxConcurrency,
	}

	progressChan, stopProgress := a.startProgressForwarder(eventThawProgress, "thaw")
	defer stopProgress()

	if err := backup.ThawDirectories(opCtx, bucket, thawOpts, progressChan); err != nil {
		logger.Error("Thaw operation failed", "error", err)
		return err
	}

	logger.Info("Thaw operation completed successfully")
	return nil
}

// RestoreOptions holds options for the Restore operation.
type RestoreOptions struct {
	Bucket     string `json:"bucket"`
	TargetDir  string `json:"targetDir"`
	FromFilter string `json:"fromFilter"`
	ToFilter   string `json:"toFilter"`
}

// Restore downloads and extracts archives from S3.
func (a *App) Restore(opts RestoreOptions) error {
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		return fmt.Errorf("S3 bucket name is required")
	}

	targetDir, err := validateExistingDir(opts.TargetDir, "target")
	if err != nil {
		return err
	}

	filter, err := parseRestoreFilter(opts.FromFilter, opts.ToFilter)
	if err != nil {
		return err
	}

	opCtx, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	logger.Info("Starting restore operation",
		"bucket", bucket,
		"target", targetDir,
		"from", strings.TrimSpace(opts.FromFilter),
		"to", strings.TrimSpace(opts.ToFilter))

	backup, err := a.createBackup(opCtx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	progressChan, stopProgress := a.startProgressForwarder(eventRestoreProgress, "restore")
	defer stopProgress()

	if err := backup.RestoreDirectories(opCtx, bucket, targetDir, filter, defaultRestoreConcurrency, progressChan); err != nil {
		logger.Error("Restore operation failed", "error", err)
		return err
	}

	logger.Info("Restore operation completed successfully")
	return nil
}

// RenameOptions holds options for the Rename operation.
type RenameOptions struct {
	Directory string `json:"directory"`
	NewName   string `json:"newName"`
}

// Rename renames a date-based directory and its media files, returning the updated directory path.
func (a *App) Rename(opts RenameOptions) (string, error) {
	dir, err := validateExistingDir(opts.Directory, "directory")
	if err != nil {
		return "", err
	}

	if strings.ContainsAny(opts.NewName, "/\\\x00") {
		return "", fmt.Errorf("new name must not contain path separators or NUL bytes")
	}
	newName := strings.Join(strings.Fields(opts.NewName), " ")
	if newName == "." || newName == ".." {
		return "", fmt.Errorf("invalid directory name %q", opts.NewName)
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("failed to resolve directory path: %w", err)
	}

	_, finishOp, err := a.beginOperation()
	if err != nil {
		return "", err
	}
	defer finishOp()

	a.opMu.Lock()
	et := a.exiftool
	etErr := a.exiftoolErr
	renamer := a.renamer
	a.opMu.Unlock()
	if et == nil {
		if etErr != nil {
			return "", fmt.Errorf("exiftool is not available: %w", etErr)
		}
		return "", fmt.Errorf("exiftool is not available")
	}
	if renamer == nil {
		return "", fmt.Errorf("directory renamer is not available")
	}

	logger.Info("Starting rename operation", "directory", absDir, "newName", newName)

	if err := renamer.RenameDirectory(absDir, newName); err != nil {
		logger.Error("Rename operation failed", "error", err)
		return "", err
	}

	newDirPath := computeRenamedDirPath(absDir, newName)
	logger.Info("Rename operation completed successfully", "newPath", newDirPath)
	return newDirPath, nil
}

// SelectDirectory opens a native directory selection dialogue.
func (a *App) SelectDirectory() (string, error) {
	a.opMu.Lock()
	app := a.app
	a.opMu.Unlock()
	if app == nil {
		return "", fmt.Errorf("application is not initialised")
	}

	dialogue := app.Dialog.OpenFile().
		SetTitle("Select Directory").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true)

	var window application.Window
	if a.currentWindow != nil {
		window = a.currentWindow()
	} else {
		window = app.Window.Current()
	}
	if window != nil {
		dialogue.AttachToWindow(window)
	}

	if a.openDirectoryDialogue != nil {
		return a.openDirectoryDialogue(dialogue)
	}
	return dialogue.PromptForSingleSelection()
}

// GetVersion returns the application version.
func (a *App) GetVersion() string {
	return version
}

// validateExistingDir ensures the provided path is non-empty, exists, and is a directory.
func validateExistingDir(rawPath, label string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("%s directory is required", label)
	}

	cleaned := filepath.Clean(trimmed)
	info, err := os.Stat(cleaned)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%s directory does not exist: %w", label, err)
		}
		return "", fmt.Errorf("cannot access %s directory: %w", label, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s path is not a directory: %s", label, cleaned)
	}

	return cleaned, nil
}

// parseRestoreFilter parses and validates optional FROM and TO filters and verifies from <= to.
func parseRestoreFilter(fromRaw, toRaw string) (pics.RestoreFilter, error) {
	filter := pics.RestoreFilter{}
	fromStr := strings.TrimSpace(fromRaw)
	toStr := strings.TrimSpace(toRaw)

	if fromStr != "" {
		year, month, err := parseYearMonth(fromStr)
		if err != nil {
			return filter, fmt.Errorf("invalid FROM filter (expected YYYY or MM/YYYY): %w", err)
		}
		filter.FromYear = year
		filter.FromMonth = month
	}

	if toStr != "" {
		year, month, err := parseYearMonth(toStr)
		if err != nil {
			return filter, fmt.Errorf("invalid TO filter (expected YYYY or MM/YYYY): %w", err)
		}
		filter.ToYear = year
		filter.ToMonth = month
	}

	// Reject inverted ranges when both bounds are set, treating year-only
	// bounds as January (from) to December (to).
	if filter.FromYear > 0 && filter.ToYear > 0 {
		fromMonth := filter.FromMonth
		if fromMonth == 0 {
			fromMonth = 1
		}
		toMonth := filter.ToMonth
		if toMonth == 0 {
			toMonth = 12
		}
		if filter.FromYear > filter.ToYear || (filter.FromYear == filter.ToYear && fromMonth > toMonth) {
			return filter, fmt.Errorf("invalid date range: FROM (%s) must not be after TO (%s)", fromStr, toStr)
		}
	}

	return filter, nil
}

// normaliseThawTier validates and normalises a Glacier retrieval tier string.
func normaliseThawTier(raw string) (pics.ThawTier, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", strings.ToLower(string(pics.ThawTierBulk)):
		return pics.ThawTierBulk, nil
	case strings.ToLower(string(pics.ThawTierStandard)):
		return pics.ThawTierStandard, nil
	case strings.ToLower(string(pics.ThawTierExpedited)):
		return pics.ThawTierExpedited, nil
	default:
		return "", fmt.Errorf("invalid retrieval tier %q (expected %s, %s, or %s)", raw, pics.ThawTierBulk, pics.ThawTierStandard, pics.ThawTierExpedited)
	}
}

// computeRenamedDirPath mirrors pics.DirectoryRenamer's target path calculation.
func computeRenamedDirPath(absDir, newName string) string {
	baseName := filepath.Base(absDir)
	parts := strings.Fields(baseName)
	if len(parts) < 4 {
		return absDir
	}
	newDirName := strings.Join(parts[:4], " ")
	normalisedName := strings.Join(strings.Fields(newName), " ")
	if normalisedName != "" {
		newDirName = newDirName + " " + normalisedName
	}
	return filepath.Join(filepath.Dir(absDir), newDirName)
}

// parseYearMonth parses a date string in format "YYYY" or "MM/YYYY".
// Returns (year, month, error). Month is 0 if not specified.
func parseYearMonth(s string) (int, int, error) {
	parts := strings.Split(s, "/")

	if len(parts) == 1 {
		// Format: YYYY
		year, err := strconv.Atoi(parts[0])
		if err != nil || year < 1000 || year > 9999 {
			return 0, 0, fmt.Errorf("invalid year: %s", parts[0])
		}
		return year, 0, nil
	} else if len(parts) == 2 {
		// Format: MM/YYYY
		month, err := strconv.Atoi(parts[0])
		if err != nil || month < 1 || month > 12 {
			return 0, 0, fmt.Errorf("invalid month (must be 1-12): %s", parts[0])
		}
		year, err := strconv.Atoi(parts[1])
		if err != nil || year < 1000 || year > 9999 {
			return 0, 0, fmt.Errorf("invalid year: %s", parts[1])
		}
		return year, month, nil
	}

	return 0, 0, fmt.Errorf("invalid format (expected YYYY or MM/YYYY): %s", s)
}
