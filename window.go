package main

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	minWindowWidth  = 640
	minWindowHeight = 420
)

var windowOnce sync.Once

// windowSize returns three quarters of the screen, never below the minimum.
func windowSize(screenW, screenH int) (int, int) {
	w := int(float64(screenW) * 0.75)
	h := int(float64(screenH) * 0.75)
	return max(w, minWindowWidth), max(h, minWindowHeight)
}

// pickScreen prefers the screen the window is on, then the primary one.
func pickScreen(screens []runtime.Screen) (runtime.Screen, bool) {
	var best runtime.Screen
	found := false
	for _, s := range screens {
		if s.Size.Width <= 0 || s.Size.Height <= 0 {
			continue
		}
		if s.IsCurrent {
			return s, true
		}
		if !found || (s.IsPrimary && !best.IsPrimary) {
			best, found = s, true
		}
	}
	return best, found
}

// showWindow sizes the hidden window to three quarters of the screen in
// logical pixels and then reveals it. The window is normally created at that
// size already (initialWindowSize), so this only corrects it when the window
// is on a screen with another size, and it does so while still hidden.
func showWindow(ctx context.Context) {
	windowOnce.Do(func() {
		defer runtime.WindowShow(ctx)
		screens, _ := runtime.ScreenGetAll(ctx)
		screen, ok := pickScreen(screens)
		if !ok {
			return
		}
		w, h := windowSize(screen.Size.Width, screen.Size.Height)
		runtime.WindowSetSize(ctx, w, h)
		runtime.WindowCenter(ctx)
		if path := os.Getenv("YUVE_WINDOW_LOG"); path != "" {
			aw, ah := runtime.WindowGetSize(ctx)
			line := fmt.Sprintf("%d %d %d %d %d %d\n", screen.Size.Width, screen.Size.Height, screen.PhysicalSize.Width, screen.PhysicalSize.Height, aw, ah)
			_ = os.WriteFile(path, []byte(line), 0o600)
		}
	})
}
