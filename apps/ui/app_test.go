package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/acm19/pics/internal/pics"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestApp_ServiceLifecycleAndProgressEmission(t *testing.T) {
	app := NewApp(filepath.Join(t.TempDir(), "missing-exiftool"), "")

	var (
		mu       sync.Mutex
		gotName  string
		gotEvent map[string]any
	)
	app.emitEvent = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		gotName = name
		gotEvent, _ = data.(map[string]any)
	}

	ctx := context.Background()
	if err := app.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatalf("ServiceStartup returned unexpected error: %v", err)
	}
	if app.ctx != ctx {
		t.Fatal("Expected ServiceStartup to store startup context")
	}

	app.progressChan <- pics.ProgressEvent{
		Stage:   "processing",
		Current: 2,
		Total:   5,
		Message: "Organising photos",
		File:    "IMG_0001.jpg",
	}

	// ServiceShutdown must drain listenForProgress and be idempotent.
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("First ServiceShutdown returned unexpected error: %v", err)
	}
	if err := app.ServiceShutdown(); err != nil {
		t.Fatalf("Second ServiceShutdown returned unexpected error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotName != "progress" {
		t.Fatalf("Expected progress event name %q, got %q", "progress", gotName)
	}
	if gotEvent["stage"] != "processing" || gotEvent["current"] != 2 || gotEvent["total"] != 5 ||
		gotEvent["message"] != "Organising photos" || gotEvent["file"] != "IMG_0001.jpg" {
		t.Fatalf("Unexpected progress event payload: %+v", gotEvent)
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
	picsApp.emitProgress("progress", map[string]any{"stage": "idle"})

	wailsApp := newWailsApp(picsApp)
	if wailsApp == nil {
		t.Fatal("Expected newWailsApp to return non-nil application")
	}
	if picsApp.app != wailsApp {
		t.Fatal("Expected newWailsApp to attach Wails application instance")
	}
	picsApp.emitProgress("progress", map[string]any{"stage": "ready"})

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
		select {
		case _, ok := <-createdApp.progressChan:
			if ok {
				t.Fatal("Expected ServiceShutdown to close progressChan on Run() failure")
			}
		default:
			t.Fatal("Expected ServiceShutdown to have closed progressChan on Run() failure")
		}
	})
}
