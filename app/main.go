package main

import (
	"embed"
	"io/fs"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wlsdn020416/cera/internal/envsetup"
)

// version은 빌드 스크립트가 app/wails.json의 값으로 넣는다. 그대로면 개발 빌드이고 업데이트를 확인하지 않는다.
var version = "0.0.0-dev"

// 화면을 빌드하지 않은 체크아웃에서도 테스트가 컴파일되도록, 늘 있는 index.html도 걸리는 패턴으로 dist를 넣는다.
//
//go:embed all:frontend/[di]*
var frontend embed.FS

func main() {
	if updateHelper(os.Args) {
		return
	}
	envsetup.FixPath() // Finder에서 켜도 설치된 도구를 찾게 한다. 데몬도 이 PATH를 물려받는다.

	assets, err := fs.Sub(frontend, "frontend/dist")
	if err != nil {
		println("Error:", err.Error())
		return
	}

	// Create an instance of the app structure
	app := NewApp()

	// Create application with options
	err = wails.Run(&options.App{
		Title:    "Cera",
		Width:    1280,
		Height:   800,
		MinWidth: 760,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 24, G: 20, B: 14, A: 1},
		OnStartup:        app.startup,
		OnDomReady:       app.domReady,
		OnShutdown:       app.shutdown,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}
