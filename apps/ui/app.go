package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/acm19/pics/internal/logger"
	"github.com/acm19/pics/internal/pics"
	"github.com/barasher/go-exiftool"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	defaultBackupConcurrency  = 10
	defaultRestoreConcurrency = 10

	eventProgress = "progress"
)

var (
	_ application.ServiceStartup  = (*App)(nil)
	_ application.ServiceShutdown = (*App)(nil)
)

// App struct manages desktop application state and Wails v3 service operations.
type App struct {
	ctx           context.Context
	app           *application.App
	exiftoolPath  string
	jpegoptimPath string
	exiftool      *exiftool.Exiftool
	renamer       pics.DirectoryRenamer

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

// NewApp creates a new App service instance.
func NewApp(exiftoolPath, jpegoptimPath string) *App {
	// Initialise single exiftool instance for reuse
	et, err := exiftool.NewExiftool(exiftool.SetExiftoolBinaryPath(exiftoolPath))
	if err != nil {
		logger.Error("Failed to initialise exiftool", "error", err)
		// Create app without exiftool - will fail later if needed
		return &App{
			exiftoolPath:  exiftoolPath,
			jpegoptimPath: jpegoptimPath,
		}
	}

	return &App{
		exiftoolPath:  exiftoolPath,
		jpegoptimPath: jpegoptimPath,
		exiftool:      et,
		renamer:       pics.NewDirectoryRenamer(et),
	}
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
	})
	return closeErr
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

func (a *App) snapshotExiftool() (*exiftool.Exiftool, error) {
	a.opMu.Lock()
	et := a.exiftool
	a.opMu.Unlock()

	if et == nil {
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
	_, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	et, err := a.snapshotExiftool()
	if err != nil {
		return err
	}

	logger.Info("Starting parse operation", "source", opts.SourceDir, "target", opts.TargetDir)

	organiser := pics.NewFileOrganiser(et)
	exifWriter := pics.NewExifWriter(et)
	parser := pics.NewMediaParser(a.jpegoptimPath, organiser, exifWriter)

	progressChan, stopProgress := a.startProgressForwarder(eventProgress, "parse")
	defer stopProgress()

	parseOpts := pics.ParseOptions{
		CompressJPEGs:  opts.CompressJPEGs,
		JPEGQuality:    opts.JPEGQuality,
		MaxConcurrency: opts.MaxConcurrency,
		TempDirName:    ".pics-temp",
		ProgressChan:   progressChan,
	}

	if err := parser.Parse(opts.SourceDir, opts.TargetDir, parseOpts); err != nil {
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
	opCtx, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	logger.Info("Starting backup operation", "source", opts.SourceDir, "bucket", opts.Bucket)

	backup, err := a.createBackup(opCtx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	progressChan, stopProgress := a.startProgressForwarder(eventProgress, "backup")
	defer stopProgress()

	if err := backup.BackupDirectories(opCtx, opts.SourceDir, opts.Bucket, defaultBackupConcurrency, progressChan); err != nil {
		logger.Error("Backup operation failed", "error", err)
		return err
	}

	logger.Info("Backup operation completed successfully")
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
	filter := pics.RestoreFilter{}
	if opts.FromFilter != "" {
		year, month, err := parseYearMonth(opts.FromFilter)
		if err != nil {
			return fmt.Errorf("invalid FROM filter (expected YYYY or MM/YYYY): %w", err)
		}
		filter.FromYear = year
		filter.FromMonth = month
	}
	if opts.ToFilter != "" {
		year, month, err := parseYearMonth(opts.ToFilter)
		if err != nil {
			return fmt.Errorf("invalid TO filter (expected YYYY or MM/YYYY): %w", err)
		}
		filter.ToYear = year
		filter.ToMonth = month
	}

	opCtx, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	logger.Info("Starting restore operation", "bucket", opts.Bucket, "target", opts.TargetDir, "from", opts.FromFilter, "to", opts.ToFilter)

	backup, err := a.createBackup(opCtx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	progressChan, stopProgress := a.startProgressForwarder(eventProgress, "restore")
	defer stopProgress()

	if err := backup.RestoreDirectories(opCtx, opts.Bucket, opts.TargetDir, filter, defaultRestoreConcurrency, progressChan); err != nil {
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

// Rename renames a date-based directory and its images.
func (a *App) Rename(opts RenameOptions) error {
	_, finishOp, err := a.beginOperation()
	if err != nil {
		return err
	}
	defer finishOp()

	a.opMu.Lock()
	et := a.exiftool
	renamer := a.renamer
	a.opMu.Unlock()
	if et == nil {
		return fmt.Errorf("exiftool is not available")
	}
	if renamer == nil {
		return fmt.Errorf("directory renamer is not available")
	}

	logger.Info("Starting rename operation", "directory", opts.Directory, "newName", opts.NewName)

	if err := renamer.RenameDirectory(opts.Directory, opts.NewName); err != nil {
		logger.Error("Rename operation failed", "error", err)
		return err
	}

	logger.Info("Rename operation completed successfully")
	return nil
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
