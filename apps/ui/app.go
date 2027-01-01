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

var (
	_ application.ServiceStartup  = (*App)(nil)
	_ application.ServiceShutdown = (*App)(nil)
)

// App exposes backend operations as a Wails v3 service.
type App struct {
	ctx                   context.Context
	app                   *application.App
	exiftoolPath          string
	jpegoptimPath         string
	progressChan          chan pics.ProgressEvent
	progressDone          chan struct{}
	shutdownOnce          sync.Once
	exiftool              *exiftool.Exiftool
	renamer               pics.DirectoryRenamer
	emitEvent             func(name string, data any)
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
			progressChan:  make(chan pics.ProgressEvent, 100),
		}
	}

	return &App{
		exiftoolPath:  exiftoolPath,
		jpegoptimPath: jpegoptimPath,
		progressChan:  make(chan pics.ProgressEvent, 100),
		exiftool:      et,
		renamer:       pics.NewDirectoryRenamer(et),
	}
}

func (a *App) setApplication(app *application.App) {
	a.app = app
}

// ServiceStartup is called by Wails when the application starts.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	logger.Info("Application started", "version", version)

	a.progressDone = make(chan struct{})
	go a.listenForProgress()
	return nil
}

// ServiceShutdown is called by Wails when the application terminates.
func (a *App) ServiceShutdown() error {
	var closeErr error
	a.shutdownOnce.Do(func() {
		logger.Info("Application shutting down")
		if a.progressChan != nil {
			close(a.progressChan)
		}
		if a.progressDone != nil {
			<-a.progressDone
		}
		if a.exiftool != nil {
			closeErr = a.exiftool.Close()
			a.exiftool = nil
			a.renamer = nil
		}
	})
	return closeErr
}

// listenForProgress listens for progress events and emits them to the frontend.
func (a *App) listenForProgress() {
	if a.progressDone != nil {
		defer close(a.progressDone)
	}
	for event := range a.progressChan {
		payload := map[string]any{
			"stage":   event.Stage,
			"current": event.Current,
			"total":   event.Total,
			"message": event.Message,
			"file":    event.File,
		}
		a.emitProgress("progress", payload)
	}
}

func (a *App) emitProgress(name string, payload any) {
	if a.emitEvent != nil {
		a.emitEvent(name, payload)
		return
	}
	if a.app != nil {
		a.app.Event.Emit(name, payload)
	}
}

// ParseOptions holds options for the Parse operation
type ParseOptions struct {
	SourceDir      string `json:"sourceDir"`
	TargetDir      string `json:"targetDir"`
	CompressJPEGs  bool   `json:"compressJPEGs"`
	JPEGQuality    int    `json:"jpegQuality"`
	MaxConcurrency int    `json:"maxConcurrency"`
}

// Parse processes media files from source to target directory
func (a *App) Parse(opts ParseOptions) error {
	logger.Info("Starting parse operation", "source", opts.SourceDir, "target", opts.TargetDir)

	// Create file organiser with shared exiftool instance
	organiser := pics.NewFileOrganiser(a.exiftool)

	// Create EXIF writer with shared exiftool instance
	exifWriter := pics.NewExifWriter(a.exiftool)

	// Create media parser with custom binary paths, organiser, and EXIF writer
	parser := pics.NewMediaParser(a.jpegoptimPath, organiser, exifWriter)

	// Create parse options with progress channel
	parseOpts := pics.ParseOptions{
		CompressJPEGs:  opts.CompressJPEGs,
		JPEGQuality:    opts.JPEGQuality,
		MaxConcurrency: opts.MaxConcurrency,
		TempDirName:    ".pics-temp",
		ProgressChan:   a.progressChan,
	}

	// Execute parse
	if err := parser.Parse(opts.SourceDir, opts.TargetDir, parseOpts); err != nil {
		logger.Error("Parse operation failed", "error", err)
		return err
	}

	logger.Info("Parse operation completed successfully")
	return nil
}

// BackupOptions holds options for the Backup operation
type BackupOptions struct {
	SourceDir string `json:"sourceDir"`
	Bucket    string `json:"bucket"`
}

// Backup creates tar.gz archives and uploads to S3
func (a *App) Backup(opts BackupOptions) error {
	logger.Info("Starting backup operation", "source", opts.SourceDir, "bucket", opts.Bucket)

	backup, err := pics.NewS3Backup(a.ctx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	if err := backup.BackupDirectories(a.ctx, opts.SourceDir, opts.Bucket, 10, a.progressChan); err != nil {
		logger.Error("Backup operation failed", "error", err)
		return err
	}

	logger.Info("Backup operation completed successfully")
	return nil
}

// RestoreOptions holds options for the Restore operation
type RestoreOptions struct {
	Bucket     string `json:"bucket"`
	TargetDir  string `json:"targetDir"`
	FromFilter string `json:"fromFilter"`
	ToFilter   string `json:"toFilter"`
}

// Restore downloads and extracts archives from S3
func (a *App) Restore(opts RestoreOptions) error {
	logger.Info("Starting restore operation", "bucket", opts.Bucket, "target", opts.TargetDir, "from", opts.FromFilter, "to", opts.ToFilter)

	backup, err := pics.NewS3Backup(a.ctx)
	if err != nil {
		logger.Error("Failed to create S3 backup client", "error", err)
		return err
	}

	// Parse filter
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

	if err := backup.RestoreDirectories(a.ctx, opts.Bucket, opts.TargetDir, filter, 10, a.progressChan); err != nil {
		logger.Error("Restore operation failed", "error", err)
		return err
	}

	logger.Info("Restore operation completed successfully")
	return nil
}

// RenameOptions holds options for the Rename operation
type RenameOptions struct {
	Directory string `json:"directory"`
	NewName   string `json:"newName"`
}

// Rename renames a date-based directory and its images
func (a *App) Rename(opts RenameOptions) error {
	logger.Info("Starting rename operation", "directory", opts.Directory, "newName", opts.NewName)

	if err := a.renamer.RenameDirectory(opts.Directory, opts.NewName); err != nil {
		logger.Error("Rename operation failed", "error", err)
		return err
	}

	logger.Info("Rename operation completed successfully")
	return nil
}

// SelectDirectory opens a native directory selection dialogue.
func (a *App) SelectDirectory() (string, error) {
	if a.app == nil {
		return "", fmt.Errorf("application is not initialised")
	}

	dialogue := a.app.Dialog.OpenFile().
		SetTitle("Select Directory").
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true)

	var window application.Window
	if a.currentWindow != nil {
		window = a.currentWindow()
	} else {
		window = a.app.Window.Current()
	}
	if window != nil {
		dialogue.AttachToWindow(window)
	}

	if a.openDirectoryDialogue != nil {
		return a.openDirectoryDialogue(dialogue)
	}
	return dialogue.PromptForSingleSelection()
}

// GetVersion returns the application version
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
