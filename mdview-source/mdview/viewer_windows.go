//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const (
	wmViewerClose            = 0x8001 // WM_APP + 1, on the viewer thread
	wmDPIChanged             = 0x02e0
	navCompletedGetIsSuccess = 3 // ICoreWebView2NavigationCompletedEventArgs::get_IsSuccess
)

var (
	viewerProcCallback = syscall.NewCallback(viewerProc)
	pSetWindowText     = user32.NewProc("SetWindowTextW")
	pSetProcessDPI     = user32.NewProc("SetProcessDpiAwarenessContext")
	viewerBrowser      *edge.Chromium // one native window per viewer process
	viewerReady        bool
	viewerClassName    = sync.OnceValue(func() string {
		profileID := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataDir()))))
		return fmt.Sprintf("QuickMDPreview.Viewer.%x", profileID[:12])
	})
)

func openWindow(u string) error {
	target, err := url.Parse(u)
	if err != nil {
		return err
	}
	query := target.Query()
	number := windowNumber.Add(1)
	query.Set("windowNumber", strconv.FormatUint(number, 10))
	target.RawQuery = query.Encode()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--viewer", target.String())
	if err := cmd.Start(); err != nil {
		return err
	}
	allowForeground(cmd.Process.Pid)
	go func() {
		if err := cmd.Wait(); err != nil {
			logf("viewer process: %v", err)
		}
	}()
	var title string
	if path := query.Get("open"); path != "" {
		title = fileWindowTitle(path)
	}
	go focusLaunchedViewer(title, number)
	return nil
}

func runViewer(rawURL string) error {
	target, err := url.Parse(rawURL)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.Port() == "" || target.Path != "/" || target.User != nil {
		return errors.New("invalid viewer address")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// WebView2 uses raw-pixel bounds. Initialize the host window at its monitor's DPI.
	if pSetProcessDPI.Find() == nil {
		const perMonitorAwareV2 = ^uintptr(3)
		pSetProcessDPI.Call(perMonitorAwareV2)
	}
	restoreDPI := usePerMonitorDPI()
	defer restoreDPI()
	status, _, _ := pCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
	if err := checkDialogResult(status, "WebView2 COM initialization"); err != nil {
		return err
	}
	defer pCoUninit.Call()

	instance, _, _ := pGetModule.Call(0)
	icon, _, _ := pLoadImage.Call(instance, 1, 1, 0, 0, 0x8040)
	if icon == 0 {
		icon, _, _ = pLoadIcon.Call(0, 32512)
	}
	name := syscall.StringToUTF16Ptr(viewerClassName())
	appTitle := syscall.StringToUTF16Ptr(friendlyName)
	class := windowClass{wndProc: viewerProcCallback, instance: instance, icon: icon, smallIcon: icon, className: uintptr(unsafe.Pointer(name))}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := pRegisterClass.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return err
	}
	const (
		useDefault = 0x80000000
		style      = 0x00cf0000 | 0x02000000 // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN
	)
	window, _, err := pCreateWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(appTitle)),
		style, useDefault, useDefault, 1200, 860, 0, 0, instance, 0)
	if window == 0 {
		return err
	}

	viewerBrowser = edge.NewChromium()
	viewerBrowser.DataPath = filepath.Join(dataDir(), "webview")
	viewerBrowser.SetErrorCallback(func(err error) {
		logf("WebView2: %v", err)
		msgBox(appText("WebView2 を起動できませんでした。\n", "Could not start WebView2.\n")+err.Error(), 0x10)
		// An environment initialization failure invokes this callback without exiting.
		os.Exit(1)
	})
	viewerBrowser.AcceleratorKeyCallback = func(key uint) bool {
		const vkF4, vkW, vkAlt, vkControl, vkShift = 0x73, 0x57, 0x12, 0x11, 0x10
		if (key == vkF4 && keyIsDown(vkAlt)) || (key == vkW && keyIsDown(vkControl) && !keyIsDown(vkAlt) && !keyIsDown(vkShift)) {
			pPost.Call(window, wmClose, 0, 0)
			return true
		}
		return false
	}
	isViewerPage := func(source string) bool {
		page, err := url.Parse(source)
		return err == nil && page.Scheme == target.Scheme && page.Host == target.Host && page.Path == "/" && page.User == nil
	}
	viewerBrowser.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		var success int32
		vtable := *(**[navCompletedGetIsSuccess + 1]uintptr)(unsafe.Pointer(args))
		status, _, _ := syscall.SyscallN(vtable[navCompletedGetIsSuccess], uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&success)))
		if int32(status) >= 0 && success == 0 {
			viewerReady = false
			logf("WebView2 navigation failed")
			return
		}
		if source, err := sender.GetSource(); err == nil && !isViewerPage(source) {
			viewerReady = false
		}
	}
	viewerBrowser.ProcessFailedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		kind, err := args.GetProcessFailedKind()
		if err != nil {
			logf("WebView2 process failure: %v", err)
			return
		}
		logf("WebView2 process failure kind=%d", kind)
		if kind == edge.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED || kind == edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED {
			viewerReady = false
		}
	}
	viewerBrowser.MessageCallback = func(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if source, err := args.GetSource(); err != nil || !isViewerPage(source) {
			return
		}
		var event struct{ Action, Title string }
		if json.Unmarshal([]byte(message), &event) != nil {
			return
		}
		switch event.Action {
		case "title":
			if title, err := syscall.UTF16PtrFromString(event.Title); err == nil && matchesViewerTitle(event.Title, "") {
				pSetWindowText.Call(window, uintptr(unsafe.Pointer(title)))
			}
		case "ready":
			viewerReady = true
		case "close":
			// Destroy after the WebView2 callback returns.
			pPost.Call(window, wmViewerClose, 0, 0)
		}
	}
	if !viewerBrowser.Embed(window) || viewerBrowser.GetController() == nil {
		return errors.New("WebView2 controller initialization failed")
	}
	if controller3 := viewerBrowser.GetController().GetICoreWebView2Controller3(); controller3 != nil {
		// The binding disables DPI tracking by default. This host uses Windows' scale.
		err := controller3.PutShouldDetectMonitorScaleChanges(true)
		release(uintptr(unsafe.Pointer(controller3)))
		if err != nil {
			logf("WebView2 could not enable monitor DPI tracking: %v", err)
		}
	}
	settings, err := viewerBrowser.GetSettings()
	if err != nil {
		return err
	}
	defer settings.Release()
	if err := settings.PutAreDefaultContextMenusEnabled(false); err != nil {
		return err
	}
	if err := settings.PutAreDevToolsEnabled(false); err != nil {
		return err
	}
	pShowWindow.Call(window, 5) // SW_SHOW
	if err := viewerBrowser.Show(); err != nil {
		return err
	}
	viewerBrowser.Resize()
	viewerBrowser.Navigate(target.String())
	bringToFront(window)
	var message msg
	for {
		result, _, err := pGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) == -1 {
			return err
		}
		if result == 0 {
			return nil
		}
		pTranslate.Call(uintptr(unsafe.Pointer(&message)))
		pDispatch.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func viewerProc(window, message, wParam, lParam uintptr) uintptr {
	switch message {
	case wmClose:
		if viewerReady {
			viewerBrowser.Eval(`if (typeof window.requestViewerClose === 'function') window.requestViewerClose();
else window.chrome?.webview?.postMessage('{"action":"close"}');`)
			return 0
		}
	case wmViewerClose:
		viewerBrowser.ShuttingDown()
		pDestroyWindow.Call(window)
		return 0
	case 0x0002: // WM_DESTROY
		pPostQuit.Call(0)
		return 0
	case 0x0005: // WM_SIZE
		if viewerBrowser != nil && viewerBrowser.GetController() != nil {
			if wParam == 1 { // SIZE_MINIMIZED
				_ = viewerBrowser.Hide()
			} else {
				_ = viewerBrowser.Show()
				viewerBrowser.Resize()
			}
		}
	case wmDPIChanged:
		bounds := (*trayRect)(unsafe.Pointer(lParam)) // suggested physical bounds from Windows
		pSetWindowPos.Call(window, 0, uintptr(bounds.left), uintptr(bounds.top),
			uintptr(bounds.right-bounds.left), uintptr(bounds.bottom-bounds.top), swpNoZOrder|swpNoActivate)
		if viewerBrowser != nil && viewerBrowser.GetController() != nil {
			_ = viewerBrowser.NotifyParentWindowPositionChanged()
			viewerBrowser.Resize()
		}
		return 0
	case 0x0003: // WM_MOVE
		if viewerBrowser != nil && viewerBrowser.GetController() != nil {
			_ = viewerBrowser.NotifyParentWindowPositionChanged()
		}
	case 0x0007: // WM_SETFOCUS
		if viewerBrowser != nil && viewerBrowser.GetController() != nil {
			viewerBrowser.Focus()
		}
	}
	result, _, _ := pDefWindow.Call(window, message, wParam, lParam)
	return result
}
