//go:build windows

package main

import (
	"context"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmNull          = 0x0000
	wmCommand       = 0x0111
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmSize          = 0x0005
	wmSysCommand    = 0x0112
	wmTimer         = 0x0113
	wmTrayCallback  = 0x8001
	wmHideToTray    = 0x8002

	scMinimize    = 0xF020
	sizeRestored  = 0
	sizeMinimized = 1
	gwlpWndProc   = ^uintptr(3)  // GWLP_WNDPROC = -4
	gwlExStyle    = ^uintptr(19) // GWL_EXSTYLE = -20

	swHide           = 0
	swShowNoActivate = 4
	swShow           = 5

	wsExLayered = 0x00080000
	lwaAlpha    = 0x00000002

	spiGetAnimation = 0x0048

	timerHideMinimized = 1
	minimizeAnimWaitMs = 280

	dwmwaTransitionsForceDisabled = 3

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	nimAdd     = 0x00000000
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmRightBtn = 0x0002

	idiApplication = 32512
	hwndMessage    = ^uintptr(2) // HWND_MESSAGE

	trayMenuShow = 1001
	trayMenuQuit = 1002
	trayIconID   = 1
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type windowPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    point
	PtMaxPosition    point
	RcNormalPosition rect
}

type animationInfo struct {
	CbSize      uint32
	IMinAnimate int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type trayHost struct {
	app  *App
	hwnd uintptr
	icon uintptr
	nid  notifyIconData
}

var (
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassEx    = user32.NewProc("RegisterClassExW")
	procCreateWindowEx     = user32.NewProc("CreateWindowExW")
	procDefWindowProc      = user32.NewProc("DefWindowProcW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procGetMessage         = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessage    = user32.NewProc("DispatchMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procPostMessage        = user32.NewProc("PostMessageW")
	procLoadIcon           = user32.NewProc("LoadIconW")
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenu         = user32.NewProc("AppendMenuW")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procSetForegroundWnd   = user32.NewProc("SetForegroundWindow")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procShellNotifyIcon    = shell32.NewProc("Shell_NotifyIconW")
	procExtractIcon        = shell32.NewProc("ExtractIconW")
	procGetModuleHandle    = kernel32.NewProc("GetModuleHandleW")
	procEnumWindows        = user32.NewProc("EnumWindows")
	procGetWindowPid       = user32.NewProc("GetWindowThreadProcessId")
	procGetClassName       = user32.NewProc("GetClassNameW")
	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procSetWindowLongPtr   = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc     = user32.NewProc("CallWindowProcW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procIsIconic           = user32.NewProc("IsIconic")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement = user32.NewProc("SetWindowPlacement")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procGetWindowLongPtr   = user32.NewProc("GetWindowLongPtrW")
	procSetLayeredAlpha    = user32.NewProc("SetLayeredWindowAttributes")
	procSetTimer           = user32.NewProc("SetTimer")
	procKillTimer          = user32.NewProc("KillTimer")
	procSystemParameters   = user32.NewProc("SystemParametersInfoW")
	procDwmSetWindowAttr   = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

	placementMu      sync.Mutex
	savedPlacement   windowPlacement
	savedPlacementOK bool

	trayMu      sync.Mutex
	activeTray  *trayHost
	trayWndProc = syscall.NewCallback(trayWindowProc)

	hookMu       sync.Mutex
	hookedHwnd   uintptr
	hookedPrev   uintptr
	hookWndProc  = syscall.NewCallback(mainWindowProc)
	enumFindProc = syscall.NewCallback(enumMainWindow)
	enumFindPid  uint32
	enumFindHwnd uintptr
)

func (a *App) setupSystemTray(ctx context.Context) {
	a.trayOnce.Do(func() {
		go a.runNativeTray()
		go a.hookMinimizeToTray(ctx)
		go a.watchMinimize(ctx)
	})
}

func (a *App) stopSystemTray() {
	trayMu.Lock()
	host := activeTray
	trayMu.Unlock()
	if host != nil && host.hwnd != 0 {
		_, _, _ = procPostMessage.Call(host.hwnd, wmClose, 0, 0)
	}
	a.trayAlive.Store(false)
}

func (a *App) runNativeTray() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host := &trayHost{app: a}
	trayMu.Lock()
	activeTray = host
	trayMu.Unlock()
	if err := host.create(); err != nil {
		trayMu.Lock()
		if activeTray == host {
			activeTray = nil
		}
		trayMu.Unlock()
		return
	}
	a.trayAlive.Store(true)
	defer func() {
		a.trayAlive.Store(false)
		host.removeIcon()
		trayMu.Lock()
		if activeTray == host {
			activeTray = nil
		}
		trayMu.Unlock()
	}()

	var m msg
	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (h *trayHost) create() error {
	className, err := windows.UTF16PtrFromString("YuveLauncherTray")
	if err != nil {
		return err
	}
	instance, _, _ := procGetModuleHandle.Call(0)
	var wc wndClassEx
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = trayWndProc
	wc.HInstance = instance
	wc.LpszClassName = className
	if ret, _, callErr := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
		if errno, ok := callErr.(syscall.Errno); !ok || errno != 1410 { // ERROR_CLASS_ALREADY_EXISTS
			return callErr
		}
	}

	hwnd, _, callErr := procCreateWindowEx.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		0,
		0, 0, 0, 0,
		hwndMessage,
		0,
		instance,
		0,
	)
	if hwnd == 0 {
		return callErr
	}
	h.hwnd = hwnd
	h.icon = loadTrayIcon()
	tip, _ := windows.UTF16FromString("Yuve Launcher")
	h.nid = notifyIconData{
		HWnd:             hwnd,
		UID:              trayIconID,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            h.icon,
	}
	h.nid.CbSize = uint32(unsafe.Sizeof(h.nid))
	copy(h.nid.SzTip[:], tip)
	if !shellNotify(nimAdd, &h.nid) {
		_, _, _ = procDestroyWindow.Call(hwnd)
		h.hwnd = 0
		return syscall.EINVAL
	}
	return nil
}

func (h *trayHost) removeIcon() {
	if h.nid.HWnd != 0 {
		_ = shellNotify(nimDelete, &h.nid)
		h.nid.HWnd = 0
	}
	if h.hwnd != 0 {
		_, _, _ = procDestroyWindow.Call(h.hwnd)
		h.hwnd = 0
	}
}

func trayWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	trayMu.Lock()
	host := activeTray
	trayMu.Unlock()
	switch msg {
	case wmTrayCallback:
		switch lParam {
		case wmLButtonUp, wmLButtonDblClk:
			if host != nil {
				host.app.showFromTray()
			}
			return 0
		case wmRButtonUp:
			if host != nil {
				host.showMenu()
			}
			return 0
		}
	case wmCommand:
		switch wParam & 0xffff {
		case trayMenuShow:
			if host != nil {
				host.app.showFromTray()
			}
			return 0
		case trayMenuQuit:
			if host != nil {
				host.app.quitFromTray()
			}
			return 0
		}
	case wmClose:
		if host != nil {
			host.removeIcon()
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (h *trayHost) showMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	appendMenu(menu, mfString, trayMenuShow, "Show Yuve Launcher")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, trayMenuQuit, "Quit")
	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWnd.Call(h.hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmRightBtn, uintptr(pt.X), uintptr(pt.Y), 0, h.hwnd, 0)
	_, _, _ = procPostMessage.Call(h.hwnd, wmNull, 0, 0)
}

func appendMenu(menu uintptr, flags, id uintptr, text string) {
	var ptr uintptr
	if text != "" {
		p, err := windows.UTF16PtrFromString(text)
		if err != nil {
			return
		}
		ptr = uintptr(unsafe.Pointer(p))
	}
	_, _, _ = procAppendMenu.Call(menu, flags, id, ptr)
}

func loadTrayIcon() uintptr {
	if exe, err := os.Executable(); err == nil {
		if p, err := windows.UTF16PtrFromString(exe); err == nil {
			icon, _, _ := procExtractIcon.Call(0, uintptr(unsafe.Pointer(p)), 0)
			if icon > 1 {
				return icon
			}
		}
	}
	icon, _, _ := procLoadIcon.Call(0, idiApplication)
	return icon
}

func shellNotify(cmd uintptr, nid *notifyIconData) bool {
	ret, _, _ := procShellNotifyIcon.Call(cmd, uintptr(unsafe.Pointer(nid)))
	return ret != 0
}

func (a *App) hookMinimizeToTray(ctx context.Context) {
	ticker := time.NewTicker(trayWatchInterval)
	defer ticker.Stop()
	for {
		if a.isQuitting() {
			unhookMainWindow()
			return
		}
		if a.trayReady() {
			if hwnd := findMainWindow(); hwnd != 0 {
				hookMainWindow(hwnd)
			}
		}
		select {
		case <-ctx.Done():
			unhookMainWindow()
			return
		case <-ticker.C:
		}
	}
}

func findMainWindow() uintptr {
	hookMu.Lock()
	enumFindPid = windows.GetCurrentProcessId()
	enumFindHwnd = 0
	hookMu.Unlock()
	_, _, _ = procEnumWindows.Call(enumFindProc, 0)
	hookMu.Lock()
	hwnd := enumFindHwnd
	hookMu.Unlock()
	return hwnd
}

func enumMainWindow(hwnd, lParam uintptr) uintptr {
	var pid uint32
	_, _, _ = procGetWindowPid.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	hookMu.Lock()
	want := enumFindPid
	hookMu.Unlock()
	if pid != want {
		return 1
	}
	var className [64]uint16
	n, _, _ := procGetClassName.Call(hwnd, uintptr(unsafe.Pointer(&className[0])), uintptr(len(className)))
	if n == 0 || windows.UTF16ToString(className[:n]) != "wailsWindow" {
		return 1
	}
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	hookMu.Lock()
	defer hookMu.Unlock()
	if visible != 0 || enumFindHwnd == 0 {
		enumFindHwnd = hwnd
	}
	if visible != 0 {
		return 0
	}
	return 1
}

func hookMainWindow(hwnd uintptr) {
	hookMu.Lock()
	defer hookMu.Unlock()
	if hwnd == 0 || hookedHwnd == hwnd {
		return
	}
	if hookedHwnd != 0 {
		_, _, _ = procSetWindowLongPtr.Call(hookedHwnd, gwlpWndProc, hookedPrev)
		hookedHwnd, hookedPrev = 0, 0
	}
	prev, _, _ := procSetWindowLongPtr.Call(hwnd, gwlpWndProc, hookWndProc)
	if prev == 0 {
		return
	}
	hookedHwnd, hookedPrev = hwnd, prev
}

func unhookMainWindow() {
	hookMu.Lock()
	defer hookMu.Unlock()
	if hookedHwnd != 0 && hookedPrev != 0 {
		_, _, _ = procSetWindowLongPtr.Call(hookedHwnd, gwlpWndProc, hookedPrev)
	}
	hookedHwnd, hookedPrev = 0, 0
}

func mainWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	trayMu.Lock()
	host := activeTray
	trayMu.Unlock()
	if host != nil && host.app.trayReady() && !host.app.isQuitting() {
		switch msg {
		case wmSize:
			if wParam == sizeMinimized {
				scheduleHideAfterMinimize(hwnd)
			} else if wParam == sizeRestored {
				cancelHideAfterMinimize(hwnd)
			}
		case wmTimer:
			if wParam == timerHideMinimized {
				cancelHideAfterMinimize(hwnd)
				hideMinimizedWindow(hwnd)
				return 0
			}
		case wmHideToTray:
			scheduleHideAfterMinimize(hwnd)
			return 0
		}
	}
	hookMu.Lock()
	prev := hookedPrev
	hookMu.Unlock()
	if prev == 0 {
		ret, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	ret, _, _ := procCallWindowProc.Call(prev, hwnd, msg, wParam, lParam)
	return ret
}

func mainWindowHandle() uintptr {
	hookMu.Lock()
	hwnd := hookedHwnd
	hookMu.Unlock()
	if hwnd != 0 {
		return hwnd
	}
	return findMainWindow()
}

func rememberWindowPlacement() {
	hwnd := mainWindowHandle()
	if hwnd == 0 {
		return
	}
	cancelHideAfterMinimize(hwnd)
	var wp windowPlacement
	wp.Length = uint32(unsafe.Sizeof(wp))
	ok, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	if ok == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		return
	}
	placementMu.Lock()
	savedPlacement = wp
	savedPlacementOK = true
	placementMu.Unlock()
}

func restoreWindowPlacement() {
	hwnd := mainWindowHandle()
	if hwnd == 0 {
		return
	}
	placementMu.Lock()
	saved := savedPlacement
	ok := savedPlacementOK
	placementMu.Unlock()
	if !ok {
		return
	}
	var current windowPlacement
	current.Length = uint32(unsafe.Sizeof(current))
	if got, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&current))); got == 0 {
		return
	}
	current.RcNormalPosition = saved.RcNormalPosition
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if visible == 0 {
		current.ShowCmd = swHide
	}
	_, _, _ = procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&current)))
}

func refreshWindowLayout() {
	hwnd := mainWindowHandle()
	if hwnd == 0 {
		return
	}
	_, _, _ = procSetWindowPos.Call(
		hwnd,
		0,
		0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged,
	)
}

func hideMinimizedToTray() {
	hwnd := mainWindowHandle()
	if hwnd == 0 {
		return
	}
	_, _, _ = procPostMessage.Call(hwnd, wmHideToTray, 0, 0)
}

func scheduleHideAfterMinimize(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	delay := uintptr(minimizeAnimWaitMs)
	if !minimizeAnimationEnabled() {
		delay = 1
	}
	_, _, _ = procSetTimer.Call(hwnd, timerHideMinimized, delay, 0)
}

func cancelHideAfterMinimize(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procKillTimer.Call(hwnd, timerHideMinimized)
}

func minimizeAnimationEnabled() bool {
	info := animationInfo{CbSize: uint32(unsafe.Sizeof(animationInfo{}))}
	ok, _, _ := procSystemParameters.Call(spiGetAnimation, uintptr(info.CbSize), uintptr(unsafe.Pointer(&info)), 0)
	if ok == 0 {
		return true
	}
	return info.IMinAnimate != 0
}

func hideMinimizedWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if iconic == 0 && visible == 0 {
		return
	}
	var wp windowPlacement
	wp.Length = uint32(unsafe.Sizeof(wp))
	if ok, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); ok != 0 {
		placementMu.Lock()
		savedPlacement = wp
		if savedPlacement.ShowCmd == 2 { // SW_SHOWMINIMIZED
			savedPlacement.ShowCmd = swShow
		}
		savedPlacementOK = true
		placementMu.Unlock()
	}
	// Clear the minimized state while the window is fully transparent, then
	// hide it. The next Show can appear in place instead of flying back from
	// the taskbar.
	clearMinimizedHidden(hwnd)
}

func clearMinimizedHidden(hwnd uintptr) {
	ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	addedLayer := ex&wsExLayered == 0
	if addedLayer {
		_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlExStyle, ex|wsExLayered)
	}
	_, _, _ = procSetLayeredAlpha.Call(hwnd, 0, 0, lwaAlpha)
	_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
	_, _, _ = procShowWindow.Call(hwnd, swHide)
	if addedLayer {
		_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlExStyle, ex)
	} else {
		_, _, _ = procSetLayeredAlpha.Call(hwnd, 0, 255, lwaAlpha)
	}
}

func prepareWindowForShow() {
	hwnd := mainWindowHandle()
	if hwnd == 0 {
		return
	}
	setWindowTransitions(hwnd, false)
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		clearMinimizedHidden(hwnd)
	}
	restoreWindowPlacement()
	refreshWindowLayout()
	// Re-enable transitions after the first painted frame so a later minimize
	// still animates into the taskbar.
	go func() {
		time.Sleep(400 * time.Millisecond)
		setWindowTransitions(hwnd, true)
	}()
}

func setWindowTransitions(hwnd uintptr, enabled bool) {
	if hwnd == 0 || procDwmSetWindowAttr.Find() != nil {
		return
	}
	var disable uint32 = 1
	if enabled {
		disable = 0
	}
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaTransitionsForceDisabled, uintptr(unsafe.Pointer(&disable)), 4)
}
