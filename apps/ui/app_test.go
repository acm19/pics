package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/acm19/pics/internal/pics"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type fakeBackup struct {
	backupFn  func(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error
	thawFn    func(ctx context.Context, bucket string, opts pics.ThawOptions, progressChan chan<- pics.ProgressEvent) error
	restoreFn func(ctx context.Context, bucket, targetDir string, filter pics.RestoreFilter, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error
}

func (f *fakeBackup) BackupDirectories(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error {
	if f.backupFn != nil {
		return f.backupFn(ctx, sourceDir, bucket, maxConcurrent, progressChan)
	}
	return nil
}

func (f *fakeBackup) ThawDirectories(ctx context.Context, bucket string, opts pics.ThawOptions, progressChan chan<- pics.ProgressEvent) error {
	if f.thawFn != nil {
		return f.thawFn(ctx, bucket, opts, progressChan)
	}
	return nil
}

func (f *fakeBackup) RestoreDirectories(ctx context.Context, bucket, targetDir string, filter pics.RestoreFilter, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error {
	if f.restoreFn != nil {
		return f.restoreFn(ctx, bucket, targetDir, filter, maxConcurrent, progressChan)
	}
	return nil
}

func newTestAppWithAvailableExiftool(t *testing.T) *App {
	t.Helper()
	if etPath, err := exec.LookPath("exiftool"); err == nil {
		app := NewApp(etPath, "")
		if app.exiftool != nil {
			t.Cleanup(func() { _ = app.ServiceShutdown() })
			return app
		}
	}

	etPath, joPath, err := ExtractBinaries()
	if err != nil {
		t.Skipf("skipping test: exiftool not on PATH and bundled extraction failed: %v", err)
	}
	app := NewApp(etPath, joPath)
	if app.exiftool == nil {
		t.Skip("skipping test: bundled exiftool failed to initialise")
	}
	t.Cleanup(func() { _ = app.ServiceShutdown() })
	return app
}

func writeMinimalJPEG(t *testing.T, path string) {
	t.Helper()
	data := []byte{
		0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01,
		0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9,
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("Failed to write minimal JPEG: %v", err)
	}
}

func TestApp_ServiceShutdownClosesExiftool(t *testing.T) {
	etPath, err := exec.LookPath("exiftool")
	if err != nil {
		etPath, _, err = ExtractBinaries()
		if err != nil {
			t.Skipf("skipping test: exiftool unavailable: %v", err)
		}
	}

	app := NewApp(etPath, "")
	if app.exiftool == nil {
		t.Skip("skipping test: exiftool failed to initialise")
	}
	if err := app.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatalf("ServiceStartup returned unexpected error: %v", err)
	}
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown returned unexpected error closing exiftool: %v", err)
	}
	if app.exiftool != nil || app.renamer != nil {
		t.Fatal("Expected ServiceShutdown to nil exiftool and renamer references after closing")
	}
}

func TestApp_ServiceShutdownEdgeCases(t *testing.T) {
	t.Run("shutdown without prior startup does not block or panic", func(t *testing.T) {
		fresh := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "")
		if err := fresh.ServiceShutdown(); err != nil {
			t.Fatalf("ServiceShutdown on unstarted app returned unexpected error: %v", err)
		}

		zero := &App{}
		if err := zero.ServiceShutdown(); err != nil {
			t.Fatalf("ServiceShutdown on zero-value App returned unexpected error: %v", err)
		}
	})

	t.Run("shutdown propagates exiftool close error and stays idempotent", func(t *testing.T) {
		etPath, err := exec.LookPath("exiftool")
		if err != nil {
			etPath, _, err = ExtractBinaries()
			if err != nil {
				t.Skipf("skipping test: exiftool unavailable: %v", err)
			}
		}

		app := NewApp(etPath, "")
		if app.exiftool == nil {
			t.Skip("skipping test: exiftool failed to initialise")
		}
		if err := app.exiftool.Close(); err != nil {
			t.Fatalf("Failed to pre-close exiftool: %v", err)
		}

		if err := app.ServiceShutdown(); err == nil {
			t.Fatal("Expected ServiceShutdown to propagate exiftool close error")
		}
		if err := app.ServiceShutdown(); err != nil {
			t.Fatalf("Expected second ServiceShutdown call to be idempotent nil, got: %v", err)
		}
	})
}

func TestApp_NewWailsAppSelectDirectoryAndVersion(t *testing.T) {
	picsApp := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "")

	if _, err := picsApp.SelectDirectory(); err == nil || !strings.Contains(err.Error(), "not initialised") {
		t.Fatalf("Expected uninitialised error when Wails app is nil, got: %v", err)
	}

	// Emitting before Wails app is attached should be a safe no-op.
	picsApp.emitProgress(eventProgress, "parse", pics.ProgressEvent{Stage: "idle"})

	wailsApp := newWailsApp(picsApp)
	if wailsApp == nil {
		t.Fatal("Expected newWailsApp to return non-nil application")
	}
	if picsApp.app != wailsApp {
		t.Fatal("Expected newWailsApp to attach Wails application instance")
	}
	picsApp.emitProgress(eventProgress, "parse", pics.ProgressEvent{Stage: "ready"})

	// setApplication(nil) must not panic, and directly constructed App structs with nil hooks must use safe fallbacks.
	directApp := &App{}
	directApp.setApplication(nil)
	directApp.setApplication(wailsApp)
	if dir, err := directApp.SelectDirectory(); err != nil || dir != "" {
		t.Fatalf("Expected headless SelectDirectory on direct App with nil hooks to return empty path and nil error, got (%q, %v)", dir, err)
	}

	// Headless SelectDirectory with the default Wails dialogue handler returns "", nil before Run().
	if dir, err := picsApp.SelectDirectory(); err != nil || dir != "" {
		t.Fatalf("Expected headless SelectDirectory to return empty path and nil error, got (%q, %v)", dir, err)
	}

	// Attach dialogue to the active window when Window.Current() returns a window.
	windows := wailsApp.Window.GetAll()
	if len(windows) == 0 {
		t.Fatal("Expected newWailsApp to register the main window")
	}
	currentWindowCalled := false
	picsApp.currentWindow = func() application.Window {
		currentWindowCalled = true
		return windows[0]
	}

	wantDir := t.TempDir()
	var gotDialogue *application.OpenFileDialogStruct
	picsApp.openDirectoryDialogue = func(dialogue *application.OpenFileDialogStruct) (string, error) {
		gotDialogue = dialogue
		return wantDir, nil
	}

	gotDir, err := picsApp.SelectDirectory()
	if err != nil {
		t.Fatalf("SelectDirectory returned unexpected error: %v", err)
	}
	if !currentWindowCalled {
		t.Fatal("Expected SelectDirectory to invoke currentWindow hook")
	}
	if gotDialogue == nil {
		t.Fatal("Expected SelectDirectory to build a Wails open-file dialogue")
	}
	if gotDir != wantDir {
		t.Errorf("Expected directory %q, got %q", wantDir, gotDir)
	}

	picsApp.openDirectoryDialogue = func(*application.OpenFileDialogStruct) (string, error) {
		return "", errors.New("dialogue cancelled")
	}
	if _, err := picsApp.SelectDirectory(); err == nil || !strings.Contains(err.Error(), "dialogue cancelled") {
		t.Fatalf("Expected dialogue error to propagate, got: %v", err)
	}

	if picsApp.GetVersion() == "" {
		t.Error("Expected non-empty version")
	}
}

func TestMainEntryPoint(t *testing.T) {
	origExtract := extractBinariesFn
	origNewApp := newAppFn
	origRun := runWailsAppFn
	origFatal := fatalFn
	t.Cleanup(func() {
		extractBinariesFn = origExtract
		newAppFn = origNewApp
		runWailsAppFn = origRun
		fatalFn = origFatal
	})

	t.Run("happy path wires binaries and runs Wails app", func(t *testing.T) {
		tmpDir := t.TempDir()
		extractBinariesFn = func() (string, string, error) {
			return filepath.Join(tmpDir, "missing-exiftool"), filepath.Join(tmpDir, "missing-jpegoptim"), nil
		}
		var ranApp *application.App
		runWailsAppFn = func(app *application.App) error {
			ranApp = app
			return nil
		}
		fatalFn = func(format string, args ...any) {
			t.Fatalf("unexpected fatal call: "+format, args...)
		}

		main()

		if ranApp == nil {
			t.Fatal("Expected main to pass constructed Wails application to runWailsAppFn")
		}
	})

	t.Run("extraction failure reports fatal error", func(t *testing.T) {
		extractBinariesFn = func() (string, string, error) {
			return "", "", errors.New("extract boom")
		}
		runCalled := false
		runWailsAppFn = func(*application.App) error {
			runCalled = true
			return nil
		}
		var gotFormat string
		fatalFn = func(format string, args ...any) {
			gotFormat = format
		}

		main()

		if runCalled {
			t.Fatal("Expected runWailsAppFn not to be called when extraction fails")
		}
		if !strings.Contains(gotFormat, "Failed to extract binaries") {
			t.Fatalf("Expected binary extraction fatal message, got %q", gotFormat)
		}
	})

	t.Run("run failure shuts down service and reports fatal error", func(t *testing.T) {
		tmpDir := t.TempDir()
		extractBinariesFn = func() (string, string, error) {
			return filepath.Join(tmpDir, "missing-exiftool"), filepath.Join(tmpDir, "missing-jpegoptim"), nil
		}
		var createdApp *App
		newAppFn = func(exiftoolPath, jpegoptimPath string) *App {
			createdApp = NewApp(exiftoolPath, jpegoptimPath)
			return createdApp
		}
		runWailsAppFn = func(*application.App) error {
			return errors.New("run boom")
		}
		var gotFormat string
		fatalFn = func(format string, args ...any) {
			gotFormat = format
		}

		main()

		if !strings.Contains(gotFormat, "Error:") {
			t.Fatalf("Expected run fatal message, got %q", gotFormat)
		}
		if createdApp == nil {
			t.Fatal("Expected main to construct App before running")
		}
		createdApp.opMu.Lock()
		shuttingDown := createdApp.shuttingDown
		createdApp.opMu.Unlock()
		if !shuttingDown {
			t.Fatal("Expected ServiceShutdown to mark app shuttingDown on Run() failure")
		}
	})
}

func TestApp_ConcurrentOperationRejectedAndShutdownSafe(t *testing.T) {
	srcDir := t.TempDir()
	app := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "")
	if err := app.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatalf("ServiceStartup failed: %v", err)
	}

	firstEvent := make(chan struct{})
	var firstOnce sync.Once
	var emitMu sync.Mutex
	var preShutdownEvents int
	var postShutdownEvents int
	shutdownInitiated := false

	app.emitEvent = func(name string, data any) {
		emitMu.Lock()
		if shutdownInitiated {
			postShutdownEvents++
		} else {
			preShutdownEvents++
		}
		emitMu.Unlock()
		firstOnce.Do(func() { close(firstEvent) })
	}

	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return &fakeBackup{
			backupFn: func(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error {
				// Emit an initial event before blocking on cancellation so delivery is deterministic.
				progressChan <- pics.ProgressEvent{Stage: "backing up", Current: 1, Total: 100}
				<-ctx.Done()
				// Trailing event after cancellation must be suppressed once shutdown starts.
				progressChan <- pics.ProgressEvent{Stage: "backing up", Current: 2, Total: 100}
				return ctx.Err()
			},
		}, nil
	}

	backupDone := make(chan error, 1)
	go func() {
		backupDone <- app.Backup(BackupOptions{SourceDir: srcDir, Bucket: "my-bucket"})
	}()

	// Wait until the first progress event has been delivered before testing concurrency and shutdown.
	<-firstEvent

	if err := app.Restore(RestoreOptions{TargetDir: t.TempDir(), Bucket: "my-bucket"}); err == nil || !strings.Contains(err.Error(), "another operation is already in progress") {
		t.Fatalf("Expected concurrent operation error, got: %v", err)
	}

	emitMu.Lock()
	shutdownInitiated = true
	emitMu.Unlock()

	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown returned unexpected error: %v", err)
	}

	err := <-backupDone
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Expected context.Canceled from cancelled backup, got: %v", err)
	}

	// Emitting after shutdown must also be suppressed.
	app.emitProgress(eventProgress, "backup", pics.ProgressEvent{Stage: "trailing"})

	emitMu.Lock()
	gotPre := preShutdownEvents
	gotPost := postShutdownEvents
	emitMu.Unlock()
	if gotPre != 1 {
		t.Errorf("Expected exactly 1 pre-shutdown progress event, got %d", gotPre)
	}
	if gotPost != 0 {
		t.Errorf("Expected 0 post-shutdown progress events, got %d", gotPost)
	}

	if err := app.Backup(BackupOptions{SourceDir: srcDir, Bucket: "my-bucket"}); err == nil || !strings.Contains(err.Error(), "shutting down") {
		t.Fatalf("Expected shutdown error when starting Backup after shutdown, got: %v", err)
	}
	if err := app.Parse(ParseOptions{SourceDir: srcDir, TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !strings.Contains(err.Error(), "shutting down") {
		t.Fatalf("Expected shutdown error when starting Parse after shutdown, got: %v", err)
	}
	if err := app.Rename(RenameOptions{Directory: srcDir, NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "shutting down") {
		t.Fatalf("Expected shutdown error when starting Rename after shutdown, got: %v", err)
	}
}

func TestApp_NilExiftoolRejectedBeforeShutdown(t *testing.T) {
	app := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "")
	if err := app.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
		t.Fatalf("Expected exiftool unavailable error from Parse, got: %v", err)
	}
	if err := app.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
		t.Fatalf("Expected exiftool unavailable error from Rename, got: %v", err)
	}
}

func TestApp_ParseEndToEndEmitsProgress(t *testing.T) {
	app := newTestAppWithAvailableExiftool(t)
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	writeMinimalJPEG(t, filepath.Join(srcDir, "IMG_0001.jpg"))

	type emitted struct {
		name string
		data map[string]any
	}
	var events []emitted
	var mu sync.Mutex
	app.emitEvent = func(name string, data any) {
		mu.Lock()
		if m, ok := data.(map[string]any); ok {
			events = append(events, emitted{name: name, data: m})
		}
		mu.Unlock()
	}

	if err := app.Parse(ParseOptions{
		SourceDir:      srcDir,
		TargetDir:      dstDir,
		CompressJPEGs:  false,
		JPEGQuality:    80,
		MaxConcurrency: 2,
	}); err != nil {
		t.Fatalf("Expected Parse to succeed, got: %v", err)
	}

	mu.Lock()
	gotEvents := append([]emitted(nil), events...)
	mu.Unlock()
	if len(gotEvents) == 0 {
		t.Fatal("Expected at least one progress event")
	}
	for _, ev := range gotEvents {
		if ev.name != eventProgress || ev.data["operation"] != "parse" {
			t.Errorf("Expected event %q with operation 'parse', got %+v", eventProgress, ev)
		}
	}
}

func TestApp_LifecycleErrorsAndGuards(t *testing.T) {
	app := newTestAppWithAvailableExiftool(t)

	app.newBackup = func(context.Context) (pics.Backup, error) {
		return nil, errors.New("s3 init failed")
	}
	if err := app.Backup(BackupOptions{SourceDir: t.TempDir(), Bucket: "b"}); err == nil || !strings.Contains(err.Error(), "s3 init failed") {
		t.Fatalf("Expected backup init error, got: %v", err)
	}
	if err := app.Restore(RestoreOptions{TargetDir: t.TempDir(), Bucket: "b"}); err == nil || !strings.Contains(err.Error(), "s3 init failed") {
		t.Fatalf("Expected restore init error, got: %v", err)
	}

	app.newBackup = func(context.Context) (pics.Backup, error) {
		return &fakeBackup{
			backupFn: func(_ context.Context, _, _ string, _ int, ch chan<- pics.ProgressEvent) error {
				ch <- pics.ProgressEvent{Stage: "backing up", Current: 1, Total: 1}
				return nil
			},
			restoreFn: func(_ context.Context, _, _ string, _ pics.RestoreFilter, _ int, ch chan<- pics.ProgressEvent) error {
				ch <- pics.ProgressEvent{Stage: "restoring", Current: 1, Total: 1}
				return nil
			},
		}, nil
	}
	app.emitEvent = func(string, any) {}
	if err := app.Backup(BackupOptions{SourceDir: t.TempDir(), Bucket: "b"}); err != nil {
		t.Fatalf("Expected backup success, got: %v", err)
	}
	if err := app.Restore(RestoreOptions{TargetDir: t.TempDir(), Bucket: "b"}); err != nil {
		t.Fatalf("Expected restore success, got: %v", err)
	}

	app.newBackup = func(context.Context) (pics.Backup, error) {
		return &fakeBackup{
			restoreFn: func(_ context.Context, _, _ string, _ pics.RestoreFilter, _ int, ch chan<- pics.ProgressEvent) error {
				ch <- pics.ProgressEvent{Stage: "restoring", Current: 1, Total: 1}
				return errors.New("restore failed")
			},
		}, nil
	}
	if err := app.Restore(RestoreOptions{TargetDir: t.TempDir(), Bucket: "b"}); err == nil || !strings.Contains(err.Error(), "restore failed") {
		t.Fatalf("Expected restore error, got: %v", err)
	}

	if err := app.Parse(ParseOptions{SourceDir: filepath.Join(t.TempDir(), "missing"), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil {
		t.Fatal("Expected Parse to fail for missing source directory")
	}
	if err := app.Rename(RenameOptions{Directory: filepath.Join(t.TempDir(), "missing"), NewName: "trip"}); err == nil {
		t.Fatal("Expected Rename to fail for missing directory")
	}
	renameDir := filepath.Join(t.TempDir(), "2024 01 January 01")
	if err := os.MkdirAll(renameDir, 0755); err != nil {
		t.Fatalf("Failed to create rename test dir: %v", err)
	}
	if err := app.Rename(RenameOptions{Directory: renameDir, NewName: "Holiday"}); err != nil {
		t.Fatalf("Expected Rename to succeed, got: %v", err)
	}

	app.renamer = nil
	if err := app.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "directory renamer is not available") {
		t.Fatalf("Expected nil renamer error, got: %v", err)
	}

	wailsApp := newWailsApp(app)
	app.emitEvent = nil
	app.setApplication(wailsApp)
	app.emitProgress(eventProgress, "parse", pics.ProgressEvent{Stage: "organising", Current: 1, Total: 1})
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown returned unexpected error: %v", err)
	}
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("Second ServiceShutdown returned unexpected error: %v", err)
	}
	app.emitProgress(eventProgress, "parse", pics.ProgressEvent{Stage: "after-shutdown"})
}
