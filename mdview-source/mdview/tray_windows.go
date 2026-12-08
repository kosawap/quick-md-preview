//go:build windows

package main

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmClose       = 0x0010
	wmContextMenu = 0x007b
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmTray        = 0x8001 // WM_APP + 1
	wmSpace       = 0x8002 // WM_APP + 2
	ninSelect     = 0x0400
	ninKeySelect  = 0x0401
	nimAdd        = 0
	nimDelete     = 2
	nimSetFocus   = 3
	nimSetVersion = 4
	trayTimer     = 1

	tpmRightButton = 0x0002
	tpmRightAlign  = 0x0008
	tpmBottomAlign = 0x0020
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100
	swpNoZOrder    = 0x0004
	swpNoActivate  = 0x0010
)

var (
	pRegisterClass = user32.NewProc("RegisterClassExW")
	pRegisterMsg   = user32.NewProc("RegisterWindowMessageW")
	pCreateWindow  = user32.NewProc("CreateWindowExW")
	pDefWindow     = user32.NewProc("DefWindowProcW")
	pDestroyWindow = user32.NewProc("DestroyWindow")
	pLoadImage     = user32.NewProc("LoadImageW")
	pLoadIcon      = user32.NewProc("LoadIconW")
	pShellIcon     = shell32.NewProc("Shell_NotifyIconW")
	pShellIconRect = shell32.NewProc("Shell_NotifyIconGetRect")
	pTranslate     = user32.NewProc("TranslateMessage")
	pDispatch      = user32.NewProc("DispatchMessageW")
	pPost          = user32.NewProc("PostMessageW")
	pPostQuit      = user32.NewProc("PostQuitMessage")
	pKillTimer     = user32.NewProc("KillTimer")
	pCreateMenu    = user32.NewProc("CreatePopupMenu")
	pAppendMenu    = user32.NewProc("AppendMenuW")
	pTrackMenu     = user32.NewProc("TrackPopupMenuEx")
	pDestroyMenu   = user32.NewProc("DestroyMenu")
	pCursorPos     = user32.NewProc("GetCursorPos")
	pMonitorByRect = user32.NewProc("MonitorFromRect")
	pMonitorInfo   = user32.NewProc("GetMonitorInfoW")
	pSetThreadDPI  = user32.NewProc("SetThreadDpiAwarenessContext")
	pSetWindowPos  = user32.NewProc("SetWindowPos")
	pGetTrayDPI    = user32.NewProc("GetDpiForWindow")

	trayWindow     atomic.Uintptr
	quitting       atomic.Bool
	openingViewer  atomic.Bool
	taskbarCreated uintptr
	trayIcon       notifyIconData
	trayAdded      bool
	trayVersion4   bool
	lastTrayClick  time.Time
)

type windowClass struct {
	size, style             uint32
	wndProc                 uintptr
	classExtra, windowExtra int32
	instance, icon, cursor  uintptr
	background, menuName    uintptr
	className, smallIcon    uintptr
}

type notifyIconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, stateMask    uint32
	info                [256]uint16
	version             uint32
	infoTitle           [64]uint16
	infoFlags           uint32
	item                guid
	balloonIcon         uintptr
}

type notifyIconIdentifier struct {
	size   uint32
	window uintptr
	id     uint32
	item   guid
}

type trayMonitorInfo struct {
	size         uint32
	bounds, work trayRect
	flags        uint32
}

func claimResident() (func(), error) {
	path := strings.ToLower(filepath.Clean(dataDir()))
	hash := sha256.Sum256([]byte(path))
	name, _ := syscall.UTF16PtrFromString(fmt.Sprintf(`Local\MDDarkPreview.Resident.%x`, hash[:12]))
	handle, _, err := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return nil, err
	}
	if err == syscall.ERROR_ALREADY_EXISTS {
		pCloseHandle.Call(handle)
		return nil, nil
	}
	return func() { pCloseHandle.Call(handle) }, nil
}

func usePerMonitorDPI() func() {
	if pSetThreadDPI.Find() == nil {
		const perMonitorAwareV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
		if previous, _, _ := pSetThreadDPI.Call(perMonitorAwareV2); previous != 0 {
			return func() { pSetThreadDPI.Call(previous) }
		}
	}
	return func() {}
}

func runTray(background bool, files []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restoreDPI := usePerMonitorDPI()
	defer restoreDPI()

	instance, _, _ := pGetModule.Call(0)
	icon, _, _ := pLoadImage.Call(instance, 1, 1, 0, 0, 0x8040) // IMAGE_ICON, LR_SHARED | LR_DEFAULTSIZE
	if icon == 0 {
		icon, _, _ = pLoadIcon.Call(0, 32512) // IDI_APPLICATION
	}
	name, _ := syscall.UTF16PtrFromString("MDDarkPreviewTray")
	class := windowClass{wndProc: syscall.NewCallback(trayProc), instance: instance, icon: icon, smallIcon: icon, className: uintptr(unsafe.Pointer(name))}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := pRegisterClass.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return err
	}
	taskbarMessage, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, _ = pRegisterMsg.Call(uintptr(unsafe.Pointer(taskbarMessage)))
	window, _, err := pCreateWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		0, 0, 0, 0, 0, 0, 0, instance, 0)
	runtime.KeepAlive(name)
	if window == 0 {
		return err
	}
	defer pDestroyWindow.Call(window)
	trayWindow.Store(window)
	defer trayWindow.Store(0)
	trayIcon = notifyIconData{window: window, id: 1, flags: 0x87, callback: wmTray, icon: icon}
	trayIcon.size = uint32(unsafe.Sizeof(trayIcon))
	copy(trayIcon.tip[:], syscall.StringToUTF16(friendlyName))
	addTrayIcon()
	defer pShellIcon.Call(nimDelete, uintptr(unsafe.Pointer(&trayIcon)))

	go selectionWorker()
	hookCB = syscall.NewCallback(hookProc)
	syncSpaceHook()
	defer removeHook()
	pSetTimer.Call(window, trayTimer, 15000, 0)
	defer pKillTimer.Call(window, trayTimer)
	logf("tray started (pid %d, %s) background=%v", syscall.Getpid(), baseURL, background)
	if !background {
		go activateViewer(files)
	}
	var m msg
	for {
		value, _, err := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(value) == -1 {
			return err
		}
		if value == 0 {
			return nil
		}
		pTranslate.Call(uintptr(unsafe.Pointer(&m)))
		pDispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func addTrayIcon() {
	data := uintptr(unsafe.Pointer(&trayIcon))
	if result, _, err := pShellIcon.Call(nimAdd, data); result == 0 {
		trayAdded = false
		logf("could not add tray icon: %v", err)
		return
	}
	trayAdded = true
	trayIcon.version = 4
	result, _, _ := pShellIcon.Call(nimSetVersion, data)
	trayVersion4 = result != 0
}

func updateSpaceHook() {
	if window := trayWindow.Load(); window != 0 {
		pPost.Call(window, wmSpace, 0, 0)
	}
}

func syncSpaceHook() {
	prefs := currentPreferences()
	if prefs.Space {
		setPeekShortcut(prefs.PeekShortcut)
		installHook()
	} else if hookHandle != 0 {
		removeHook()
		handledKey = 0
	}
}

func trayProc(window, message, wParam, lParam uintptr) uintptr {
	switch message {
	case wmTray:
		switch uint16(lParam) {
		case ninSelect, ninKeySelect:
			go openFromTray(false)
		case wmLButtonUp:
			if !trayVersion4 {
				go openFromTray(false)
			}
		case wmRButtonDown:
			lastTrayClick = time.Now()
		case wmRButtonUp:
			if !trayVersion4 {
				showTrayMenu(window, true)
			}
		case wmContextMenu:
			mouse := time.Since(lastTrayClick) < time.Second
			lastTrayClick = time.Time{}
			showTrayMenu(window, mouse)
		}
		return 0
	case wmSpace:
		syncSpaceHook()
		return 0
	case wmTimer:
		if wParam == trayTimer {
			if !trayAdded {
				addTrayIcon()
			}
			syncSpaceHook()
			return 0
		}
	case wmClose:
		pPostQuit.Call(0)
		return 0
	default:
		if message != 0 && message == taskbarCreated {
			addTrayIcon()
			return 0
		}
	}
	result, _, _ := pDefWindow.Call(window, message, wParam, lParam)
	return result
}

func trayPopupAnchor(window uintptr, mouse bool) (trayRect, bool) {
	var point [2]int32
	if mouse {
		if ok, _, _ := pCursorPos.Call(uintptr(unsafe.Pointer(&point))); ok != 0 {
			return trayRect{point[0], point[1], point[0] + 1, point[1] + 1}, true
		}
	}
	icon := notifyIconIdentifier{window: window, id: trayIcon.id}
	icon.size = uint32(unsafe.Sizeof(icon))
	var rect trayRect
	if result, _, _ := pShellIconRect.Call(uintptr(unsafe.Pointer(&icon)), uintptr(unsafe.Pointer(&rect))); result == 0 &&
		rect.left < rect.right && rect.top < rect.bottom {
		return rect, true
	}
	ok, _, _ := pCursorPos.Call(uintptr(unsafe.Pointer(&point)))
	return trayRect{point[0], point[1], point[0] + 1, point[1] + 1}, ok != 0
}

func showTrayMenu(window uintptr, mouse bool) {
	anchor, ok := trayPopupAnchor(window, mouse)
	if !ok {
		return
	}
	menu, _, _ := pCreateMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	language := currentPreferences().Language
	for i, label := range []string{
		textFor(language, "開く", "Open"),
		textFor(language, "新規ウィンドウ", "New Window"),
		textFor(language, "設定", "Settings"),
		textFor(language, "終了", "Quit"),
	} {
		text, _ := syscall.UTF16PtrFromString(label)
		pAppendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(text)))
	}
	var monitor trayMonitorInfo
	monitor.size = uint32(unsafe.Sizeof(monitor))
	handle, _, _ := pMonitorByRect.Call(uintptr(unsafe.Pointer(&anchor)), 2) // MONITOR_DEFAULTTONEAREST
	if handle != 0 {
		pMonitorInfo.Call(handle, uintptr(unsafe.Pointer(&monitor)))
	}
	const normalDPI, normalGap = 96, 12
	dpi := uintptr(normalDPI)
	placement := placeTrayPopup(anchor, monitor.work, normalGap)
	if monitor.work.left < monitor.work.right && monitor.work.top < monitor.work.bottom {
		// Keep the hidden owner inside this work area even if Windows enforces a minimum size.
		moved, _, _ := pSetWindowPos.Call(window, 0, uintptr(monitor.work.left), uintptr(monitor.work.top),
			1, 1, swpNoZOrder|swpNoActivate)
		if moved != 0 && pGetTrayDPI.Find() == nil {
			if current, _, _ := pGetTrayDPI.Call(window); current != 0 {
				dpi = current
				gap := int32((normalGap*dpi + normalDPI/2) / normalDPI)
				placement = placeTrayPopup(anchor, monitor.work, gap)
			}
		}
	}
	flags := uintptr(tpmRightButton | tpmNoNotify | tpmReturnCmd)
	if placement.alignRight {
		flags |= tpmRightAlign
	}
	if placement.alignBottom {
		flags |= tpmBottomAlign
	}
	pSetFg.Call(window)
	logf("tray menu mouse=%v dpi=%d anchor=%+v work=%+v placement=%+v", mouse, dpi, anchor, monitor.work, placement)
	id, _, _ := pTrackMenu.Call(menu, flags, uintptr(placement.x), uintptr(placement.y), window, 0)
	pPost.Call(window, 0, 0, 0)
	switch id {
	case 0:
		if foreground, _, _ := pGetFg.Call(); foreground == window {
			pShellIcon.Call(nimSetFocus, uintptr(unsafe.Pointer(&trayIcon)))
		}
	case 1:
		go openFromTray(false)
	case 2:
		if !pickerActive.Load() {
			go launchWindow(baseURL + viewerURL(url.Values{"edit": {"1"}}))
		}
	case 3:
		go openFromTray(true)
	case 4:
		go quitTray(window)
	}
}

func activateViewer(files []string) {
	if len(files) == 0 {
		openFromTray(false)
		return
	}
	pickerMu.Lock()
	defer pickerMu.Unlock()
	for _, path := range files {
		if _, err := openDocumentWindow(path, "", ""); err != nil {
			logf("open viewer: %v", err)
			go notify(err.Error())
		}
	}
}

func openFromTray(settings bool) {
	if pickerActive.Load() || !openingViewer.CompareAndSwap(false, true) {
		return
	}
	defer openingViewer.Store(false)

	if viewer := findTrayViewer(); viewer != 0 {
		bringToFront(viewer)
		if settings {
			broadcast(map[string]string{"type": "open-settings", "title": windowTitle(viewer)})
		}
		return
	}
	url := baseURL + "/"
	if settings {
		url += "?settings=1"
	}
	launchWindow(url)
	// A second click during browser startup should reuse this launch.
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if findTrayViewer() != 0 {
			return
		}
	}
}

func quitTray(window uintptr) {
	if pickerActive.Load() || !quitting.CompareAndSwap(false, true) {
		return
	}
	defer quitting.Store(false)
	broadcast(map[string]string{"type": "quit"})
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if !viewerExists("") {
			pPost.Call(window, wmClose, 0, 0)
			return
		}
		if time.Now().After(deadline) {
			go notify(appText("プレビューを閉じてから、通知領域のメニューで終了してください。", "Close the preview windows, then choose Quit from the notification area."))
			return
		}
	}
}
