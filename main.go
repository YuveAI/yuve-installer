package main

import (
	"context"
	"embed"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if code, handled := runCLI(os.Args[1:]); handled {
		os.Exit(code)
	}
	app, err := newApp()
	if err != nil {
		os.Exit(1)
	}
	if app.selfUpdate() {
		// The updated launcher has been relaunched.
		os.Exit(0)
	}
	width, height := initialWindowSize()
	err = wails.Run(&options.App{
		Title:            "Yuve Launcher",
		Width:            width,
		Height:           height,
		MinWidth:         minWindowWidth,
		MinHeight:        minWindowHeight,
		DisableResize:    false,
		StartHidden:      true,
		BackgroundColour: &options.RGBA{R: 0x11, G: 0x16, B: 0x17, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnDomReady:       showWindow,
		OnBeforeClose: func(ctx context.Context) bool {
			// Return true if the app is not quitting, to prevent the window from closing.
			return !app.isQuitting()
		},
		OnShutdown:       func(context.Context) { app.account.Cancel() },
		Bind:             []interface{}{app},
		Windows: &windows.Options{
			Theme: windows.Dark,
		},
	})
	if err != nil {
		os.Exit(1)
	}
}
