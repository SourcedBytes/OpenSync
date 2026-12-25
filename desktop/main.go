package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"openrouting/internal/cli"
	"openrouting/internal/config"
	"openrouting/internal/update"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if os.Getenv("OPENROUTE_DESKTOP_CLI") == "1" {
		os.Exit(cli.Main(os.Args[1:]))
	}

	fixPath()
	appearance := &AppearanceService{}
	chatService := NewChatService()
	runService := NewRunService()
	apiService := NewAPIService()
	updateService := &UpdateService{
		check:   (update.Checker{BaseURL: updateBaseURL}).Newer,
		blocked: executableUpdateBlocked,
		attempt: filepath.Join(config.Home(), "desktop-update.json"),
		busy: func() string {
			latest := runService.Latest()
			return updateBusy(len(chatService.manager.Running()), latest != nil && latest.Done == nil, apiService.Status().Active)
		},
	}
	app := application.New(application.Options{
		Name:        "openroute",
		Description: "Route coding briefs to agent CLIs",
		Services: []application.Service{
			application.NewService(NewUsageService()),
			application.NewService(&ProjectsService{}),
			application.NewService(&FilesService{}),
			application.NewService(&HistoryService{}),
			application.NewService(runService),
			application.NewService(&AccountsService{}),
			application.NewService(&RoutesService{}),
			application.NewService(NewLoginService()),
			application.NewService(chatService),
			application.NewService(apiService),
			application.NewService(appearance),
			application.NewService(updateService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	if err := initUpdateInstaller(app.Updater); err != nil {
		log.Printf("Could not set up updates: %v", err)
	} else {
		updateService.installer = app.Updater
	}
	// macOS draws its vibrancy through the Mac backdrop below (the webview is
	// transparent only in builds with -tags private_mac_apis). Windows 11 gets
	// Mica; Linux keeps a solid window, which the frontend also assumes.
	background := application.BackgroundTypeSolid
	if runtime.GOOS == "windows" {
		background = application.BackgroundTypeTranslucent
	}
	appearance.window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:          "openroute",
		BackgroundType: background,
		Windows: application.WindowsWindow{
			BackdropType: application.Mica,
		},
		Width:     1240,
		Height:    800,
		MinWidth:  900,
		MinHeight: 600,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 44,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		URL: "/",
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
