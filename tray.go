package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const trayWatchInterval = 200 * time.Millisecond

func hideInsteadOfQuit(quitting, trayReady bool) bool {
	return !quitting && trayReady
}

func (a *App) isQuitting() bool {
	return a.quitting.Load()
}

func (a *App) markQuitting() {
	a.quitting.Store(true)
}

func (a *App) trayReady() bool {
	return a.trayAlive.Load()
}

func (a *App) onBeforeClose(ctx context.Context) bool {
	if !hideInsteadOfQuit(a.isQuitting(), a.trayReady()) {
		return false
	}
	a.hideToTray(ctx)
	return true
}

func (a *App) hideToTray(ctx context.Context) {
	if ctx == nil {
		ctx = a.ctx
	}
	if ctx == nil {
		return
	}
	rememberWindowPlacement()
	runtime.WindowHide(ctx)
}

func (a *App) showFromTray() {
	if a.ctx == nil || a.isQuitting() {
		return
	}
	// Put the hidden window back into its normal state before it is shown.
	// SC_RESTORE on a window that is merely hidden replays the restore
	// animation and paints the page down and to the right of center.
	prepareWindowForShow()
	runtime.WindowShow(a.ctx)
	refreshWindowLayout()
	runtime.WindowSetAlwaysOnTop(a.ctx, true)
	runtime.WindowSetAlwaysOnTop(a.ctx, false)
}

func (a *App) watchMinimize(ctx context.Context) {
	ticker := time.NewTicker(trayWatchInterval)
	defer ticker.Stop()
	hiddenFromMinimize := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if a.isQuitting() {
				return
			}
			if !a.trayReady() || a.ctx == nil {
				continue
			}
			minimised := runtime.WindowIsMinimised(a.ctx)
			if minimised && !hiddenFromMinimize {
				// Let the minimize animation play, then hide into the tray.
				hideMinimizedToTray()
				hiddenFromMinimize = true
				continue
			}
			if !minimised {
				hiddenFromMinimize = false
			}
		}
	}
}

func (a *App) quitFromTray() {
	a.markQuitting()
	a.stopSystemTray()
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
