package main

import (
	"embed"
	"log"
	"os"
	"runtime"

	"openrouting/internal/cli"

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
	app := application.New(application.Options{
		Name:        "openroute",
		Description: "Route coding briefs to agent CLIs",
		Services: []application.Service{
			application.NewService(NewUsageService()),
			application.NewService(&ProjectsService{}),
			application.NewService(&FilesService{}),
			application.NewService(&HistoryService{}),
			application.NewService(NewRunService()),
			application.NewService(&AccountsService{}),
			application.NewService(&RoutesService{}),
			application.NewService(NewLoginService()),
			application.NewService(NewChatService()),
			application.NewService(NewAPIService()),
			application.NewService(appearance),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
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
