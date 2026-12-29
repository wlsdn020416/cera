package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wlsdn020416/cera/internal/envsetup"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	envsetup.FixPath() // Finder에서 켜도 설치된 도구를 찾게 한다. 데몬도 이 PATH를 물려받는다.

	// Create an instance of the app structure
	app := NewApp()

	// Create application with options
	err := wails.Run(&options.App{
		Title:    "Cera",
		Width:    1280,
		Height:   800,
		MinWidth: 760,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 24, G: 20, B: 14, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
