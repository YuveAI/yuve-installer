//go:build windows

package main

import "syscall"

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
)

// initialWindowSize returns three quarters of the primary screen in logical
// pixels, so the hidden window is created at its final size and the page is
// laid out once, at that size. The manifest makes the process per-monitor DPI
// aware, so the metrics are physical pixels.
func initialWindowSize() (int, int) {
	cw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	ch, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	if cw == 0 || ch == 0 {
		return 700, 440
	}
	dpi := uintptr(96)
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d != 0 {
			dpi = d
		}
	}
	// Same rounding as Wails uses for Screen.Size.
	sw := int(cw) * 96 / int(dpi)
	sh := int(ch) * 96 / int(dpi)
	return windowSize(sw, sh)
}
