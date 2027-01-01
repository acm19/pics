package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

// version is set at build time via -ldflags
var version = "dev"

var (
	extractBinariesFn = ExtractBinaries
	newAppFn          = NewApp
	runWailsAppFn     = (*application.App).Run
	fatalFn           = log.Fatalf
)

func newWailsApp(picsApp *App) *application.App {
	app := application.New(application.Options{
		Name:        "Pics - Media Organiser",
		Description: "Media organiser and compressor",
		Services: []application.Service{
			application.NewService(picsApp),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	picsApp.setApplication(app)

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Pics - Media Organiser",
		Width:            1024,
		Height:           768,
		BackgroundColour: application.NewRGB(27, 38, 54),
		URL:              "/",
	})

	return app
}

func main() {
	// Extract embedded binaries on startup
	exiftoolPath, jpegoptimPath, toolsDir, err := extractBinariesFn()
	if err != nil {
		fatalFn("Failed to extract binaries: %v", err)
		return
	}

	// Create application service instance with extracted binary paths
	picsApp := newAppFn(exiftoolPath, jpegoptimPath, toolsDir)

	// Create and run Wails v3 application
	if err := runWailsAppFn(newWailsApp(picsApp)); err != nil {
		_ = picsApp.ServiceShutdown()
		fatalFn("Error: %v", err)
	}
}
