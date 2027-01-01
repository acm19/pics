package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
		app := NewApp(etPath, "", "")
		if app.exiftool != nil {
			t.Cleanup(func() { _ = app.ServiceShutdown() })
			return app
		}
	}

	etPath, joPath, toolsDir, err := ExtractBinaries()
	if err != nil {
		t.Skipf("skipping test: exiftool not on PATH and bundled extraction failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(toolsDir) })
	app := NewApp(etPath, joPath, toolsDir)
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
	var toolsDir string
	etPath, err := exec.LookPath("exiftool")
	if err != nil {
		etPath, _, toolsDir, err = ExtractBinaries()
		if err != nil {
			t.Skipf("skipping test: exiftool unavailable: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(toolsDir) })
	}

	app := NewApp(etPath, "", toolsDir)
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
		fresh := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "", "")
		if err := fresh.ServiceShutdown(); err != nil {
			t.Fatalf("ServiceShutdown on unstarted app returned unexpected error: %v", err)
		}

		zero := &App{}
		if err := zero.ServiceShutdown(); err != nil {
			t.Fatalf("ServiceShutdown on zero-value App returned unexpected error: %v", err)
		}
	})

	t.Run("shutdown propagates exiftool close error and stays idempotent", func(t *testing.T) {
		var toolsDir string
		etPath, err := exec.LookPath("exiftool")
		if err != nil {
			etPath, _, toolsDir, err = ExtractBinaries()
			if err != nil {
				t.Skipf("skipping test: exiftool unavailable: %v", err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(toolsDir) })
		}

		app := NewApp(etPath, "", toolsDir)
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
	picsApp := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "", "")

	if _, err := picsApp.SelectDirectory(); err == nil || !strings.Contains(err.Error(), "not initialised") {
		t.Fatalf("Expected uninitialised error when Wails app is nil, got: %v", err)
	}

	// Emitting before Wails app is attached should be a safe no-op.
	picsApp.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{Stage: "idle"})

	wailsApp := newWailsApp(picsApp)
	if wailsApp == nil {
		t.Fatal("Expected newWailsApp to return non-nil application")
	}
	if picsApp.app != wailsApp {
		t.Fatal("Expected newWailsApp to attach Wails application instance")
	}
	picsApp.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{Stage: "ready"})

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
		extractBinariesFn = func() (string, string, string, error) {
			return filepath.Join(tmpDir, "missing-exiftool"), filepath.Join(tmpDir, "missing-jpegoptim"), tmpDir, nil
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
		extractBinariesFn = func() (string, string, string, error) {
			return "", "", "", errors.New("extract boom")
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
		extractBinariesFn = func() (string, string, string, error) {
			return filepath.Join(tmpDir, "missing-exiftool"), filepath.Join(tmpDir, "missing-jpegoptim"), tmpDir, nil
		}
		var createdApp *App
		newAppFn = func(exiftoolPath, jpegoptimPath, toolsDir string) *App {
			createdApp = NewApp(exiftoolPath, jpegoptimPath, toolsDir)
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
	app := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "", "")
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
	app.emitProgress(eventBackupProgress, "backup", pics.ProgressEvent{Stage: "trailing"})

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
	if _, err := app.Rename(RenameOptions{Directory: srcDir, NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "shutting down") {
		t.Fatalf("Expected shutdown error when starting Rename after shutdown, got: %v", err)
	}
}

func TestApp_NilExiftoolRejectedBeforeShutdown(t *testing.T) {
	app := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "", "")
	if err := app.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
		t.Fatalf("Expected exiftool unavailable error from Parse, got: %v", err)
	}
	if _, err := app.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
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
		if ev.name != eventParseProgress || ev.data["operation"] != "parse" {
			t.Errorf("Expected event %q with operation 'parse', got %+v", eventParseProgress, ev)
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
	if _, err := app.Rename(RenameOptions{Directory: filepath.Join(t.TempDir(), "missing"), NewName: "trip"}); err == nil {
		t.Fatal("Expected Rename to fail for missing directory")
	}
	renameDir := filepath.Join(t.TempDir(), "2024 01 January 01")
	if err := os.MkdirAll(renameDir, 0755); err != nil {
		t.Fatalf("Failed to create rename test dir: %v", err)
	}
	if _, err := app.Rename(RenameOptions{Directory: renameDir, NewName: "Holiday"}); err != nil {
		t.Fatalf("Expected Rename to succeed, got: %v", err)
	}

	app.renamer = nil
	if _, err := app.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "directory renamer is not available") {
		t.Fatalf("Expected nil renamer error, got: %v", err)
	}

	wailsApp := newWailsApp(app)
	app.emitEvent = nil
	app.setApplication(wailsApp)
	app.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{Stage: "organising", Current: 1, Total: 1})
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown returned unexpected error: %v", err)
	}
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("Second ServiceShutdown returned unexpected error: %v", err)
	}
	app.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{Stage: "after-shutdown"})
}

type fakeRenamer struct {
	calledDir     string
	calledNewName string
	err           error
}

func (f *fakeRenamer) RenameDirectory(directory, newName string) error {
	f.calledDir = directory
	f.calledNewName = newName
	return f.err
}

type emittedEvent struct {
	name string
	data map[string]any
}

func newTestAppWithInvalidExiftool(t *testing.T) *App {
	t.Helper()
	tmpDir := t.TempDir()
	app := NewApp(filepath.Join(tmpDir, "missing-exiftool"), filepath.Join(tmpDir, "missing-jpegoptim"), "")
	app.emitEvent = func(string, any) {}
	return app
}

func newTestAppWithRealExiftool(t *testing.T) *App {
	t.Helper()
	app := newTestAppWithAvailableExiftool(t)
	app.emitEvent = func(string, any) {}
	return app
}

func TestApp_ParseValidation(t *testing.T) {
	app := newTestAppWithRealExiftool(t)
	validSrc := t.TempDir()
	validDst := t.TempDir()

	filePath := filepath.Join(validSrc, "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0600); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	cases := []struct {
		name    string
		opts    ParseOptions
		wantErr string
	}{
		{
			name:    "empty source directory",
			opts:    ParseOptions{SourceDir: "   ", TargetDir: validDst, JPEGQuality: 50, MaxConcurrency: 10},
			wantErr: "source directory is required",
		},
		{
			name:    "missing source directory",
			opts:    ParseOptions{SourceDir: filepath.Join(validSrc, "missing"), TargetDir: validDst, JPEGQuality: 50, MaxConcurrency: 10},
			wantErr: "source directory does not exist",
		},
		{
			name:    "source path is file",
			opts:    ParseOptions{SourceDir: filePath, TargetDir: validDst, JPEGQuality: 50, MaxConcurrency: 10},
			wantErr: "source path is not a directory",
		},
		{
			name:    "empty target directory",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: "", JPEGQuality: 50, MaxConcurrency: 10},
			wantErr: "target directory is required",
		},
		{
			name:    "target path is file",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: filePath, JPEGQuality: 50, MaxConcurrency: 10},
			wantErr: "target path is not a directory",
		},
		{
			name:    "JPEG quality too low when compressing",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: validDst, CompressJPEGs: true, JPEGQuality: 0, MaxConcurrency: 10},
			wantErr: "JPEG quality must be between 1 and 100",
		},
		{
			name:    "JPEG quality too high when compressing",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: validDst, CompressJPEGs: true, JPEGQuality: 101, MaxConcurrency: 10},
			wantErr: "JPEG quality must be between 1 and 100",
		},
		{
			name:    "negative JPEG quality when not compressing",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: validDst, CompressJPEGs: false, JPEGQuality: -1, MaxConcurrency: 10},
			wantErr: "JPEG quality must be between 1 and 100",
		},
		{
			name:    "concurrency below minimum",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: validDst, CompressJPEGs: false, MaxConcurrency: 0},
			wantErr: "max concurrency must be between 1 and 500",
		},
		{
			name:    "concurrency above maximum",
			opts:    ParseOptions{SourceDir: validSrc, TargetDir: validDst, CompressJPEGs: false, MaxConcurrency: 501},
			wantErr: "max concurrency must be between 1 and 500",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := app.Parse(tc.opts)
			if err == nil {
				t.Fatalf("Expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		lockedParent := filepath.Join(t.TempDir(), "locked")
		child := filepath.Join(lockedParent, "child")
		if err := os.MkdirAll(child, 0700); err != nil {
			t.Fatalf("Failed to create locked dir: %v", err)
		}
		if err := os.Chmod(lockedParent, 0000); err != nil {
			t.Fatalf("Failed to chmod lockedParent: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockedParent, 0700) })

		if _, err := validateExistingDir(child, "source"); err == nil || !strings.Contains(err.Error(), "cannot access source directory") {
			t.Errorf("Expected permission error distinguishing EACCES from ErrNotExist, got: %v", err)
		}
	}
}

func TestApp_BackupValidationAndTrimming(t *testing.T) {
	app := newTestAppWithInvalidExiftool(t)
	srcDir := t.TempDir()

	if err := app.Backup(BackupOptions{SourceDir: "", Bucket: "my-bucket"}); err == nil {
		t.Fatal("Expected error for empty source directory")
	}
	if err := app.Backup(BackupOptions{SourceDir: srcDir, Bucket: "   "}); err == nil {
		t.Fatal("Expected error for blank bucket name")
	}

	var gotBucket string
	var gotSource string
	var events []emittedEvent
	var mu sync.Mutex

	app.emitEvent = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, data: data.(map[string]any)})
	}
	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return &fakeBackup{
			backupFn: func(ctx context.Context, sourceDir, bucket string, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error {
				gotSource = sourceDir
				gotBucket = bucket
				progressChan <- pics.ProgressEvent{
					Stage:   "backing up",
					Current: 1,
					Total:   1,
					Message: "Backing up directory 1 of 1",
					File:    "2025 01 January 01",
				}
				return nil
			},
		}, nil
	}

	if err := app.Backup(BackupOptions{SourceDir: srcDir, Bucket: "  pics-bucket  "}); err != nil {
		t.Fatalf("Expected Backup to succeed, got: %v", err)
	}
	if gotBucket != "pics-bucket" {
		t.Errorf("Expected trimmed bucket %q, got %q", "pics-bucket", gotBucket)
	}
	if gotSource != srcDir {
		t.Errorf("Expected source %q, got %q", srcDir, gotSource)
	}

	// Progress events must already be flushed before Backup returns.
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("Expected 1 flushed progress event before return, got %d", len(events))
	}
	if events[0].name != eventBackupProgress {
		t.Errorf("Expected event name %q, got %q", eventBackupProgress, events[0].name)
	}
	if events[0].data["operation"] != "backup" {
		t.Errorf("Expected operation %q, got %v", "backup", events[0].data["operation"])
	}
}

func TestApp_RestoreValidationAndDateRange(t *testing.T) {
	app := newTestAppWithInvalidExiftool(t)
	targetDir := t.TempDir()

	invalidCases := []struct {
		name    string
		opts    RestoreOptions
		wantErr string
	}{
		{
			name:    "blank bucket",
			opts:    RestoreOptions{Bucket: "  ", TargetDir: targetDir},
			wantErr: "S3 bucket name is required",
		},
		{
			name:    "missing target directory",
			opts:    RestoreOptions{Bucket: "bucket", TargetDir: filepath.Join(targetDir, "missing")},
			wantErr: "target directory does not exist",
		},
		{
			name:    "invalid FROM filter format",
			opts:    RestoreOptions{Bucket: "bucket", TargetDir: targetDir, FromFilter: "13/2024"},
			wantErr: "invalid FROM filter",
		},
		{
			name:    "invalid TO filter format",
			opts:    RestoreOptions{Bucket: "bucket", TargetDir: targetDir, ToFilter: "bad"},
			wantErr: "invalid TO filter",
		},
		{
			name:    "FROM year after TO year",
			opts:    RestoreOptions{Bucket: "bucket", TargetDir: targetDir, FromFilter: "2025", ToFilter: "2024"},
			wantErr: "invalid date range",
		},
		{
			name:    "FROM month after TO month in same year",
			opts:    RestoreOptions{Bucket: "bucket", TargetDir: targetDir, FromFilter: "07/2024", ToFilter: "06/2024"},
			wantErr: "invalid date range",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := app.Restore(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}

	var gotBucket string
	var gotFilter pics.RestoreFilter
	var events []emittedEvent
	var mu sync.Mutex
	app.emitEvent = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, data: data.(map[string]any)})
	}
	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return &fakeBackup{
			restoreFn: func(ctx context.Context, bucket, dir string, filter pics.RestoreFilter, maxConcurrent int, progressChan chan<- pics.ProgressEvent) error {
				gotBucket = bucket
				gotFilter = filter
				progressChan <- pics.ProgressEvent{Stage: "restoring", Current: 1, Total: 1}
				return nil
			},
		}, nil
	}

	if err := app.Restore(RestoreOptions{
		Bucket:     " archive-bucket ",
		TargetDir:  targetDir,
		FromFilter: "06/2024",
		ToFilter:   "2024",
	}); err != nil {
		t.Fatalf("Expected valid Restore to succeed, got: %v", err)
	}
	if gotBucket != "archive-bucket" {
		t.Errorf("Expected trimmed bucket %q, got %q", "archive-bucket", gotBucket)
	}
	if gotFilter.FromYear != 2024 || gotFilter.FromMonth != 6 || gotFilter.ToYear != 2024 || gotFilter.ToMonth != 0 {
		t.Errorf("Unexpected parsed filter: %+v", gotFilter)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("Expected 1 flushed restore progress event, got %d", len(events))
	}
	if events[0].name != eventRestoreProgress || events[0].data["operation"] != "restore" {
		t.Errorf("Unexpected restore progress event: %+v", events[0])
	}
}

func TestApp_RenameReturnsUpdatedPathAndAllowsClearingSuffix(t *testing.T) {
	app := newTestAppWithRealExiftool(t)
	renamer := &fakeRenamer{}
	app.renamer = renamer

	parentDir := t.TempDir()
	datedDir := filepath.Join(parentDir, "2024 01 January 15 holiday")
	if err := os.MkdirAll(datedDir, 0700); err != nil {
		t.Fatalf("Failed to create dated directory: %v", err)
	}

	// Reject path separators, NUL bytes, and dot names in newName
	for _, badName := range []string{"../escape", `a\b`, "bad\x00name", ".", ".."} {
		if _, err := app.Rename(RenameOptions{Directory: datedDir, NewName: badName}); err == nil {
			t.Errorf("Expected error for invalid newName %q", badName)
		}
	}

	// Rename with multi-space suffix normalises internal whitespace
	updated, err := app.Rename(RenameOptions{Directory: datedDir, NewName: "  Summer\t\tTrip  "})
	if err != nil {
		t.Fatalf("Expected Rename to succeed, got: %v", err)
	}
	wantWithSuffix := filepath.Join(parentDir, "2024 01 January 15 Summer Trip")
	if updated != wantWithSuffix {
		t.Errorf("Expected updated path %q, got %q", wantWithSuffix, updated)
	}
	if renamer.calledNewName != "Summer Trip" {
		t.Errorf("Expected normalised newName %q, got %q", "Summer Trip", renamer.calledNewName)
	}

	// Clear suffix by passing empty newName
	cleared, err := app.Rename(RenameOptions{Directory: datedDir, NewName: "   "})
	if err != nil {
		t.Fatalf("Expected clearing suffix to succeed, got: %v", err)
	}
	wantCleared := filepath.Join(parentDir, "2024 01 January 15")
	if cleared != wantCleared {
		t.Errorf("Expected cleared path %q, got %q", wantCleared, cleared)
	}
	if renamer.calledNewName != "" {
		t.Errorf("Expected empty newName when clearing suffix, got %q", renamer.calledNewName)
	}

	// Propagate renamer errors
	renamer.err = errors.New("target exists")
	if _, err := app.Rename(RenameOptions{Directory: datedDir, NewName: "conflict"}); err == nil {
		t.Fatal("Expected error propagated from DirectoryRenamer")
	}
}

func TestApp_RenameEndToEndWithRealDirectoryRenamer(t *testing.T) {
	app := newTestAppWithRealExiftool(t)

	parentDir := t.TempDir()
	datedDir := filepath.Join(parentDir, "2024 01 January 15 holiday")
	if err := os.MkdirAll(datedDir, 0700); err != nil {
		t.Fatalf("Failed to create dated directory: %v", err)
	}
	writeMinimalJPEG(t, filepath.Join(datedDir, "holiday_00001.jpg"))

	updatedPath, err := app.Rename(RenameOptions{
		Directory: datedDir,
		NewName:   "Summer   Trip",
	})
	if err != nil {
		t.Fatalf("Expected real Rename to succeed, got: %v", err)
	}

	wantPath := filepath.Join(parentDir, "2024 01 January 15 Summer Trip")
	if updatedPath != wantPath {
		t.Fatalf("Expected returned path %q, got %q", wantPath, updatedPath)
	}
	if _, err := os.Stat(updatedPath); err != nil {
		t.Fatalf("Expected renamed directory to exist on disk at %q: %v", updatedPath, err)
	}
	if _, err := os.Stat(filepath.Join(updatedPath, "2024_01_January_15_Summer_Trip_00001.jpg")); err != nil {
		t.Fatalf("Expected renamed image inside %q: %v", updatedPath, err)
	}
}

func TestApp_AdditionalErrorAndFallbackBranches(t *testing.T) {
	t.Run("Parse validates directories and propagates parser errors", func(t *testing.T) {
		app := newTestAppWithRealExiftool(t)
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		validDir := t.TempDir()

		if err := app.Parse(ParseOptions{SourceDir: missing, TargetDir: validDir, MaxConcurrency: 1}); err == nil {
			t.Fatal("Expected error for missing source directory")
		}
		if err := app.Parse(ParseOptions{SourceDir: validDir, TargetDir: missing, MaxConcurrency: 1}); err == nil {
			t.Fatal("Expected error for missing target directory")
		}
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			src := t.TempDir()
			dst := t.TempDir()
			badFile := filepath.Join(src, "unreadable.jpg")
			if err := os.WriteFile(badFile, []byte("not-empty"), 0000); err != nil {
				t.Fatalf("Failed to write unreadable file: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(badFile, 0644) })
			if err := app.Parse(ParseOptions{SourceDir: src, TargetDir: dst, MaxConcurrency: 1}); err == nil {
				t.Fatal("Expected Parse to propagate parser error on unreadable source file")
			}
		}
	})

	t.Run("Nil exiftool and nil renamer guards", func(t *testing.T) {
		invalidApp := newTestAppWithInvalidExiftool(t)
		if err := invalidApp.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
			t.Fatalf("Expected unavailable exiftool error from Parse, got: %v", err)
		}
		if _, err := invalidApp.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
			t.Fatalf("Expected unavailable exiftool error from Rename, got: %v", err)
		}

		realApp := newTestAppWithRealExiftool(t)
		realApp.opMu.Lock()
		realApp.renamer = nil
		realApp.opMu.Unlock()
		if _, err := realApp.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "directory renamer is not available") {
			t.Fatalf("Expected nil renamer error from Rename, got: %v", err)
		}
	})

	t.Run("Backup and Restore propagate createBackup and RestoreDirectories errors", func(t *testing.T) {
		app := newTestAppWithInvalidExiftool(t)
		app.newBackup = func(context.Context) (pics.Backup, error) {
			return nil, errors.New("s3 init failed")
		}
		if err := app.Backup(BackupOptions{Bucket: "my-bucket", SourceDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "s3 init failed") {
			t.Fatalf("Expected S3 init error from Backup, got: %v", err)
		}
		if err := app.Restore(RestoreOptions{Bucket: "my-bucket", TargetDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "s3 init failed") {
			t.Fatalf("Expected S3 init error from Restore, got: %v", err)
		}

		app.newBackup = func(context.Context) (pics.Backup, error) {
			return &fakeBackup{restoreFn: func(context.Context, string, string, pics.RestoreFilter, int, chan<- pics.ProgressEvent) error {
				return errors.New("restore failed")
			}}, nil
		}
		if err := app.Restore(RestoreOptions{Bucket: "my-bucket", TargetDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "restore failed") {
			t.Fatalf("Expected RestoreDirectories error from Restore, got: %v", err)
		}
	})

	t.Run("Rename validates directory, operation state, and short dir names", func(t *testing.T) {
		app := newTestAppWithRealExiftool(t)
		if _, err := app.Rename(RenameOptions{Directory: filepath.Join(t.TempDir(), "missing"), NewName: "trip"}); err == nil {
			t.Fatal("Expected error for missing directory in Rename")
		}

		app.opMu.Lock()
		app.shuttingDown = true
		app.opMu.Unlock()
		if err := app.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil {
			t.Fatal("Expected error from Parse when shutting down")
		}
		if _, err := app.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil {
			t.Fatal("Expected error from Rename when shutting down")
		}

		shortPath := filepath.Join(t.TempDir(), "short_dir")
		if got := computeRenamedDirPath(shortPath, "holiday"); got != shortPath {
			t.Errorf("Expected computeRenamedDirPath(%q) to return unchanged path, got %q", shortPath, got)
		}
	})

	t.Run("defaultEmitEvent skips emission during shutdown or nil ctx", func(t *testing.T) {
		app := newTestAppWithInvalidExiftool(t)
		app.emitEvent = nil
		app.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{})
		app.setApplication(newWailsApp(app))
		app.opMu.Lock()
		app.shuttingDown = true
		app.opMu.Unlock()
		app.emitProgress(eventParseProgress, "parse", pics.ProgressEvent{})
	})
}

func TestApp_ThawValidationAndExecution(t *testing.T) {
	app := newTestAppWithInvalidExiftool(t)

	invalidCases := []struct {
		name    string
		opts    ThawOptions
		wantErr string
	}{
		{
			name:    "blank bucket",
			opts:    ThawOptions{Bucket: " "},
			wantErr: "S3 bucket name is required",
		},
		{
			name:    "invalid tier",
			opts:    ThawOptions{Bucket: "my-bucket", Tier: "Instant"},
			wantErr: "invalid retrieval tier",
		},
		{
			name:    "negative restore days",
			opts:    ThawOptions{Bucket: "my-bucket", RestoreDays: -3},
			wantErr: "restore days must be between 1 and 365",
		},
		{
			name:    "restore days above maximum",
			opts:    ThawOptions{Bucket: "my-bucket", RestoreDays: 366},
			wantErr: "restore days must be between 1 and 365",
		},
		{
			name:    "invalid FROM filter format",
			opts:    ThawOptions{Bucket: "my-bucket", FromFilter: "13/2025"},
			wantErr: "invalid FROM filter",
		},
		{
			name:    "invalid TO filter format",
			opts:    ThawOptions{Bucket: "my-bucket", ToFilter: "bad"},
			wantErr: "invalid TO filter",
		},
		{
			name:    "concurrency too high",
			opts:    ThawOptions{Bucket: "my-bucket", MaxConcurrency: 501},
			wantErr: "max concurrency must be between 1 and 500",
		},
		{
			name:    "negative concurrency",
			opts:    ThawOptions{Bucket: "my-bucket", MaxConcurrency: -1},
			wantErr: "max concurrency must be between 1 and 500",
		},
		{
			name:    "FROM after TO",
			opts:    ThawOptions{Bucket: "my-bucket", FromFilter: "08/2025", ToFilter: "03/2025"},
			wantErr: "invalid date range",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := app.Thaw(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}

	var gotBucket string
	var gotOpts pics.ThawOptions
	var events []emittedEvent
	var mu sync.Mutex

	app.emitEvent = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, data: data.(map[string]any)})
	}
	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return &fakeBackup{
			thawFn: func(ctx context.Context, bucket string, opts pics.ThawOptions, progressChan chan<- pics.ProgressEvent) error {
				gotBucket = bucket
				gotOpts = opts
				progressChan <- pics.ProgressEvent{
					Stage:   "thawing",
					Current: 1,
					Total:   2,
					Message: "Checking thaw status 1 of 2",
					File:    "2024 06 June 15.tar.gz",
				}
				return nil
			},
		}, nil
	}

	err := app.Thaw(ThawOptions{
		Bucket:         "  glacier-bucket  ",
		FromFilter:     "01/2024",
		ToFilter:       "12/2024",
		Tier:           "standard",
		RestoreDays:    14,
		MaxConcurrency: 8,
	})
	if err != nil {
		t.Fatalf("Expected Thaw to succeed, got: %v", err)
	}
	if gotBucket != "glacier-bucket" {
		t.Errorf("Expected trimmed bucket %q, got %q", "glacier-bucket", gotBucket)
	}
	if gotOpts.Tier != pics.ThawTierStandard {
		t.Errorf("Expected tier %q, got %q", pics.ThawTierStandard, gotOpts.Tier)
	}
	if gotOpts.RestoreDays != 14 {
		t.Errorf("Expected restore days 14, got %d", gotOpts.RestoreDays)
	}
	if gotOpts.MaxConcurrency != 8 {
		t.Errorf("Expected max concurrency 8, got %d", gotOpts.MaxConcurrency)
	}
	if gotOpts.Filter.FromYear != 2024 || gotOpts.Filter.FromMonth != 1 || gotOpts.Filter.ToYear != 2024 || gotOpts.Filter.ToMonth != 12 {
		t.Errorf("Unexpected filter: %+v", gotOpts.Filter)
	}

	mu.Lock()
	if len(events) != 1 || events[0].name != eventThawProgress || events[0].data["operation"] != "thaw" {
		t.Errorf("Expected 1 %q event with operation 'thaw', got %+v", eventThawProgress, events)
	}
	mu.Unlock()

	// Defaults when optional values are omitted
	if err := app.Thaw(ThawOptions{Bucket: "glacier-bucket"}); err != nil {
		t.Fatalf("Expected Thaw with defaults to succeed, got: %v", err)
	}
	if gotOpts.Tier != pics.ThawTierBulk {
		t.Errorf("Expected default tier Bulk, got %q", gotOpts.Tier)
	}
	if gotOpts.RestoreDays != pics.DefaultThawOptions().RestoreDays {
		t.Errorf("Expected default restore days %d, got %d", pics.DefaultThawOptions().RestoreDays, gotOpts.RestoreDays)
	}
	if gotOpts.MaxConcurrency != pics.DefaultThawOptions().MaxConcurrency {
		t.Errorf("Expected default concurrency %d, got %d", pics.DefaultThawOptions().MaxConcurrency, gotOpts.MaxConcurrency)
	}

	// Propagate ThawDirectories error
	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return &fakeBackup{
			thawFn: func(ctx context.Context, bucket string, opts pics.ThawOptions, progressChan chan<- pics.ProgressEvent) error {
				return errors.New("glacier access denied")
			},
		}, nil
	}
	if err := app.Thaw(ThawOptions{Bucket: "glacier-bucket"}); err == nil || !strings.Contains(err.Error(), "glacier access denied") {
		t.Fatalf("Expected thawFn error propagation, got: %v", err)
	}

	// Propagate createBackup error
	app.newBackup = func(ctx context.Context) (pics.Backup, error) {
		return nil, errors.New("aws config unavailable")
	}
	if err := app.Thaw(ThawOptions{Bucket: "glacier-bucket"}); err == nil || !strings.Contains(err.Error(), "aws config unavailable") {
		t.Fatalf("Expected createBackup error propagation, got: %v", err)
	}
}

func TestNormaliseThawTier(t *testing.T) {
	cases := []struct {
		input   string
		want    pics.ThawTier
		wantErr bool
	}{
		{input: "", want: pics.ThawTierBulk},
		{input: " bulk ", want: pics.ThawTierBulk},
		{input: "Standard", want: pics.ThawTierStandard},
		{input: "Expedited", want: pics.ThawTierExpedited},
		{input: "Instant", wantErr: true},
	}

	for _, tc := range cases {
		got, err := normaliseThawTier(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("normaliseThawTier(%q): expected error, got %q", tc.input, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("normaliseThawTier(%q) = (%q, %v), want (%q, nil)", tc.input, got, err, tc.want)
		}
	}
}

func TestApp_ThawRejectsDuringShutdown(t *testing.T) {
	app := newTestAppWithInvalidExiftool(t)
	_ = app.ServiceShutdown()
	if err := app.Thaw(ThawOptions{Bucket: "my-bucket"}); err == nil {
		t.Fatal("Expected Thaw to fail after shutdown")
	}
}

func TestApp_ServiceShutdownCleansToolsDir(t *testing.T) {
	toolsDir := t.TempDir()
	app := NewApp(filepath.Join(toolsDir, "missing-exiftool"), filepath.Join(toolsDir, "missing-jpegoptim"), toolsDir)
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown returned unexpected error: %v", err)
	}
	if _, err := os.Stat(toolsDir); !os.IsNotExist(err) {
		t.Errorf("Expected toolsDir %s to be removed on shutdown", toolsDir)
	}
	app.cleanupToolsDir()
	(&App{}).cleanupToolsDir()
}

func TestApp_ExiftoolStatusAndWrappedInitError(t *testing.T) {
	emptyApp := &App{}
	status := emptyApp.GetExiftoolStatus()
	if status.Available || status.Error != "exiftool is not available" {
		t.Fatalf("Expected unavailable ExiftoolStatus for empty App, got: %+v", status)
	}
	if err := emptyApp.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
		t.Fatalf("Expected Parse unavailable error on empty App, got: %v", err)
	}
	if _, err := emptyApp.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !strings.Contains(err.Error(), "exiftool is not available") {
		t.Fatalf("Expected Rename unavailable error on empty App, got: %v", err)
	}

	invalidApp := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "", "")
	if invalidApp.exiftoolErr == nil {
		t.Fatal("Expected app.exiftoolErr to be recorded when initialisation fails")
	}
	status = invalidApp.GetExiftoolStatus()
	if status.Available || status.Error == "" {
		t.Fatalf("Expected unavailable ExiftoolStatus with init error, got: %+v", status)
	}
	if err := invalidApp.Parse(ParseOptions{SourceDir: t.TempDir(), TargetDir: t.TempDir(), MaxConcurrency: 1}); err == nil || !errors.Is(err, invalidApp.exiftoolErr) {
		t.Fatalf("Expected Parse error to wrap exiftoolErr, got: %v", err)
	}
	if _, err := invalidApp.Rename(RenameOptions{Directory: t.TempDir(), NewName: "trip"}); err == nil || !errors.Is(err, invalidApp.exiftoolErr) {
		t.Fatalf("Expected Rename error to wrap exiftoolErr, got: %v", err)
	}

	realApp := newTestAppWithRealExiftool(t)
	status = realApp.GetExiftoolStatus()
	if !status.Available || status.Error != "" {
		t.Fatalf("Expected available ExiftoolStatus, got: %+v", status)
	}
}
