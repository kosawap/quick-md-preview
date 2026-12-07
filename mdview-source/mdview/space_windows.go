//go:build windows

package main

// Quick preview: a low-level keyboard hook that, when the shortcut is pressed in
// an Explorer file list or the desktop with Markdown files selected, opens
// them in the viewer instead of passing the key on (e.g. to PowerToys Peek).

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName      = "MDDarkPreview"
	whKbLL       = 13
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104
	wmTimer      = 0x0113
	vkSpace      = 0x20
	llkhfUp      = 0x80
	ourMarker    = 0x4D44_5052 // dwExtraInfo of input we inject ourselves
	replyBudget  = 250 * time.Millisecond
)

var (
	pSetHook        = user32.NewProc("SetWindowsHookExW")
	pUnhook         = user32.NewProc("UnhookWindowsHookEx")
	pCallNext       = user32.NewProc("CallNextHookEx")
	pGetMessage     = user32.NewProc("GetMessageW")
	pSetTimer       = user32.NewProc("SetTimer")
	pGetFg          = user32.NewProc("GetForegroundWindow")
	pGetClassName   = user32.NewProc("GetClassNameW")
	pGetParent      = user32.NewProc("GetParent")
	pGetWinThread   = user32.NewProc("GetWindowThreadProcessId")
	pGetGUIThread   = user32.NewProc("GetGUIThreadInfo")
	pGetAsyncKey    = user32.NewProc("GetAsyncKeyState")
	pEnumWindows    = user32.NewProc("EnumWindows")
	pGetWindowText  = user32.NewProc("GetWindowTextW")
	pWindowTextLen  = user32.NewProc("GetWindowTextLengthW")
	pIsVisible      = user32.NewProc("IsWindowVisible")
	pIsIconic       = user32.NewProc("IsIconic")
	pShowWindow     = user32.NewProc("ShowWindow")
	pSetFg          = user32.NewProc("SetForegroundWindow")
	pAllowFg        = user32.NewProc("AllowSetForegroundWindow")
	pBringTop       = user32.NewProc("BringWindowToTop")
	pAttachInput    = user32.NewProc("AttachThreadInput")
	pGetCurThread   = kernel32.NewProc("GetCurrentThreadId")
	pGetModule      = kernel32.NewProc("GetModuleHandleW")
	pCreateMutex    = kernel32.NewProc("CreateMutexW")
	pCloseHandle    = kernel32.NewProc("CloseHandle")
	pRegQueryValueW = advapi32.NewProc("RegGetValueW")
	pGetShellWindow = user32.NewProc("GetShellWindow")
)

type kbdLL struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}

type guiThreadInfo struct {
	cbSize, flags                                      uint32
	active, focus, capture, menuOwner, moveSize, caret uintptr
	rcCaret                                            [4]int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

func regValue(key, name string) string {
	k, _ := syscall.UTF16PtrFromString(key)
	n, _ := syscall.UTF16PtrFromString(name)
	buf := make([]uint16, 2048)
	size := uint32(len(buf) * 2)
	r, _, _ := pRegQueryValueW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(n)),
		0x2 /*RRF_RT_REG_SZ*/, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// The Store's marker and the portable version's Run entry predate settings.json.
func previousSpaceSetting() bool {
	if isPackaged() {
		_, err := os.Stat(filepath.Join(dataDir(), "space-enabled"))
		return err == nil
	}
	return legacySpaceStartupRegistered()
}

func legacySpaceStartupRegistered() bool {
	return strings.HasSuffix(regValue(runKey, runName), " --background")
}

func clearLegacySpaceStartup() error {
	if isPackaged() || !legacySpaceStartupRegistered() {
		return nil
	}
	key, _ := syscall.UTF16PtrFromString(runKey)
	name, _ := syscall.UTF16PtrFromString(runName)
	result, _, _ := pRegDeleteVal.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(name)))
	if result != 0 && result != uintptr(syscall.ERROR_FILE_NOT_FOUND) {
		return syscall.Errno(result)
	}
	return nil
}

// ---------- the hook ----------

var (
	handledKey    uint32 // keep the release paired with the key-down we consumed
	peekKey       uint32
	peekModifiers int
	hookHandle    uintptr
	hookCB        uintptr
	mdExts        = map[string]bool{".md": true, ".markdown": true, ".mdown": true, ".mkd": true}
)

func className(h uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := pGetClassName.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	return syscall.UTF16ToString(buf[:n])
}

// focusedFileList recognizes Explorer lists and the desktop icon list, excluding
// text fields and menus where the Space key belongs to Windows.
func focusedFileList() (hwnd uintptr, desktop bool) {
	fg, _, _ := pGetFg.Call()
	switch className(fg) {
	case "CabinetWClass", "ExploreWClass":
	case "Progman", "WorkerW":
		desktop = true
	default:
		return 0, false
	}
	var process uint32
	tid, _, _ := pGetWinThread.Call(fg, uintptr(unsafe.Pointer(&process)))
	if desktop {
		shell, _, _ := pGetShellWindow.Call()
		var shellProcess uint32
		pGetWinThread.Call(shell, uintptr(unsafe.Pointer(&shellProcess)))
		if shellProcess == 0 || process != shellProcess {
			return 0, false
		}
	}
	gi := guiThreadInfo{}
	gi.cbSize = uint32(unsafe.Sizeof(gi))
	if r, _, _ := pGetGUIThread.Call(tid, uintptr(unsafe.Pointer(&gi))); r == 0 {
		return 0, false
	}
	if gi.caret != 0 || gi.menuOwner != 0 || gi.focus == 0 {
		return 0, false
	}
	focusClass := className(gi.focus)
	if focusClass != "DirectUIHWND" && !(desktop && focusClass == "SysListView32") {
		return 0, false
	}
	parent, _, _ := pGetParent.Call(gi.focus)
	if className(parent) != "SHELLDLL_DefView" {
		return 0, false
	}
	return fg, desktop
}

func setPeekShortcut(value string) {
	key, modifiers := shortcutParts(value)
	peekModifiers = modifiers
	switch key {
	case "Space":
		peekKey = vkSpace
	case "F8":
		peekKey = 0x77
	case "F9":
		peekKey = 0x78
	default:
		peekKey = 0
		if len(key) == 1 {
			peekKey = uint32(key[0]) // A–Z correspond to the Win32 virtual-key codes.
		}
	}
}

func keyIsDown(vk uintptr) bool {
	s, _, _ := pGetAsyncKey.Call(vk)
	return s&0x8000 != 0
}

func peekModifiersMatch() bool {
	// Right Alt can synthesize Ctrl on layouts that use AltGr for text input.
	return !keyIsDown(0x5B) && !keyIsDown(0x5C) && !keyIsDown(0xA5) &&
		keyIsDown(0x11) == (peekModifiers&shortcutCtrl != 0) &&
		keyIsDown(0x10) == (peekModifiers&shortcutShift != 0) &&
		keyIsDown(0x12) == (peekModifiers&shortcutAlt != 0)
}

func allMarkdown(paths []string) bool {
	if len(paths) == 0 || len(paths) > 20 {
		return false
	}
	for _, p := range paths {
		if !mdExts[strings.ToLower(filepath.Ext(p))] {
			return false
		}
	}
	return true
}

func hookProc(code int, wParam uintptr, lParam uintptr) uintptr {
	if code == 0 {
		k := (*kbdLL)(unsafe.Pointer(lParam))
		if k.extra != ourMarker && handledKey != 0 && k.vk == handledKey {
			if k.flags&llkhfUp != 0 {
				handledKey = 0
			}
			return 1 // Suppress release and auto-repeat of the press we took.
		}
		if k.extra != ourMarker && handledKey == 0 && k.vk == peekKey &&
			(wParam == wmKeyDown || wParam == wmSysKeyDown) && !pickerActive.Load() && peekModifiersMatch() {
			if fg, desktop := focusedFileList(); fg != 0 {
				t0 := time.Now()
				paths, ok := querySelection(fg, desktop, replyBudget)
				md := ok && allMarkdown(paths)
				logf("peek shortcut on file list desktop=%v hwnd=%x answered=%v in %v paths=%q markdown=%v", desktop, fg, ok, time.Since(t0).Round(time.Millisecond), paths, md)
				if next, _ := focusedFileList(); md && next == fg {
					handledKey = k.vk
					go openSelectedPreviews(paths)
					return 1
				}
			} else if fg, _, _ := pGetFg.Call(); className(fg) == "CabinetWClass" {
				logf("peek shortcut in Explorer passed through: focus is not on the file list")
			}
		}
	}
	r, _, _ := pCallNext.Call(0, uintptr(code), wParam, lParam)
	return r
}

func installHook() {
	removeHook()
	mod, _, _ := pGetModule.Call(0)
	var err error
	hookHandle, _, err = pSetHook.Call(whKbLL, hookCB, mod, 0)
	if hookHandle == 0 {
		logf("SetWindowsHookEx failed: %v", err)
	}
}

func removeHook() {
	if hookHandle != 0 {
		pUnhook.Call(hookHandle)
		hookHandle = 0
	}
}

// ---------- bring the viewer window to the front ----------

var (
	enumMatch func(string) bool
	enumFound uintptr
	enumCB    = syscall.NewCallback(enumProc) // created once: callbacks are never freed
)

func enumProc(h, _ uintptr) uintptr {
	if v, _, _ := pIsVisible.Call(h); v == 0 {
		return 1
	}
	if !isBrowserWindow(h) || !enumMatch(windowTitle(h)) {
		return 1
	}
	enumFound = h
	return 0
}

func isBrowserWindow(h uintptr) bool {
	return strings.HasPrefix(className(h), "Chrome_WidgetWin_")
}

func windowTitle(h uintptr) string {
	size, _, _ := pWindowTextLen.Call(h)
	if size == 0 {
		return ""
	}
	buf := make([]uint16, size+1)
	n, _, _ := pGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

var focusMu sync.Mutex

func findMatchingViewer(match func(string) bool) uintptr {
	focusMu.Lock()
	defer focusMu.Unlock()
	enumMatch, enumFound = match, 0
	pEnumWindows.Call(enumCB, 0)
	enumMatch = nil
	return enumFound
}

func findViewer(title string) uintptr {
	return findMatchingViewer(func(actual string) bool { return matchesViewerTitle(actual, title) })
}

func findTrayViewer() uintptr { return findViewer("") }

func viewerExists(title string) bool {
	return findViewer(title) != 0
}

func focusWindow(title string) bool {
	if h := findViewer(title); h != 0 {
		bringToFront(h)
		return true
	}
	return false
}

func allowForeground(pid int) {
	if pid > 0 {
		pAllowFg.Call(uintptr(pid))
	}
}

// Chromium may hand the launch off to a browser process that is already running.
// Wait for the requested viewer's title before trying to activate its window.
func focusLaunchedViewer(title string, number uint64) {
	match := func(actual string) bool { return matchesLaunchedViewer(actual, title, number) }
	for deadline := time.Now().Add(windowStartTimeout); time.Now().Before(deadline); time.Sleep(75 * time.Millisecond) {
		if pickerActive.Load() {
			return
		}
		if h := findMatchingViewer(match); h != 0 {
			bringToFront(h)
			return
		}
	}
}

func bringToFront(h uintptr) {
	if ic, _, _ := pIsIconic.Call(h); ic != 0 {
		pShowWindow.Call(h, 9) // SW_RESTORE
	}
	if r, _, _ := pSetFg.Call(h); r != 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	fg, _, _ := pGetFg.Call()
	fgThread, _, _ := pGetWinThread.Call(fg, 0)
	me, _, _ := pGetCurThread.Call()
	if fgThread != 0 && fgThread != me {
		if attached, _, _ := pAttachInput.Call(me, fgThread, 1); attached != 0 {
			defer pAttachInput.Call(me, fgThread, 0)
		}
	}
	pBringTop.Call(h)
	if r, _, _ := pSetFg.Call(h); r == 0 {
		logf("Windows declined foreground activation for window %x", h)
	}
}

func debugRoutes(func(string, http.HandlerFunc)) {}
