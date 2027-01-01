package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/getlantern/systray"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type TrayApp struct {
	app *App
	quitChan chan struct{}
}

func (a *App) setupSystemTray(ctx context.Context) {
	a.quitChan = make(chan struct{})
	go systray.Run(func() {
		app := &TrayApp{app: a, quitChan: a.quitChan}
		app.onReady(ctx)
	}, app.onExit)
}

func (t *TrayApp) onReady(ctx context.Context) {
	systray.SetTooltip("Yuve Launcher")

	// Load the app icon from the embedded assets.
	// The icons are stored in the same directory as the executable in the build.
	iconPath := filepath.Join("build", "windows", "icon.ico")
	if _, err := os.Stat(iconPath); err == nil {
		icon, err := os.Open(iconPath)
		if err == nil {
			systray.SetIcon(mustReadAll(icon))
			icon.Close()
		}
	}

	mShow := systray.AddMenuItem("Показать Yuve Launcher", "Развернуть окно")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Выйти", "Полностью завершить работу")

	go func() {
		for {
			select {
			case <-mShow.ClickedCh:
				runtime.WindowShow(t.app.ctx)
				runtime.WindowUnminimise(t.app.ctx)
			case <-mQuit.ClickedCh:
				close(t.quitChan)
				systray.Quit()
				return
			}
		}
	}()
}

func (t *TrayApp) onExit() {
	// Cleanup if needed
}

func (a *App) isQuitting() bool {
	if a.quitChan == nil {
		return false
	}
	select {
	case <-a.quitChan:
		return true
	default:
		return false
	}
}

func mustReadAll(f *os.File) []byte {
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	data := make([]byte, info.Size())
	n, err := f.Read(data)
	if err != nil && n == 0 {
		return nil
	}
	return data[:n]
}