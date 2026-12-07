//go:build windows

package main

// Reads the files selected in an Explorer window through the Shell's COM
// interfaces, directly from this exe (no PowerShell, so it keeps working
// under Smart App Control once the exe is signed).

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

var (
	ole32          = syscall.NewLazyDLL("ole32.dll")
	pCoInit        = ole32.NewProc("CoInitializeEx")
	pCoCreate      = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree = ole32.NewProc("CoTaskMemFree")
	pFindWindowEx  = user32.NewProc("FindWindowExW")
	pGetAncestor   = user32.NewProc("GetAncestor")

	clsidShellWindows   = guid{0x9BA05972, 0xF6A8, 0x11CF, [8]byte{0xA4, 0x42, 0x00, 0xA0, 0xC9, 0x0A, 0x8F, 0x39}}
	iidIShellWindows    = guid{0x85CB6900, 0x4D95, 0x11CF, [8]byte{0x96, 0x0C, 0x00, 0x80, 0xC7, 0xF4, 0xEE, 0x85}}
	iidIServiceProvider = guid{0x6D5140C1, 0x7436, 0x11CE, [8]byte{0x80, 0x34, 0x00, 0xAA, 0x00, 0x60, 0x09, 0xFA}}
	sidTopLevelBrowser  = guid{0x4C96BE40, 0x915C, 0x11CF, [8]byte{0x99, 0xD3, 0x00, 0xAA, 0x00, 0x4A, 0xE8, 0x37}}
	iidIShellBrowser    = guid{0x000214E2, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIFolderView      = guid{0xCDE725B0, 0xCCC9, 0x4519, [8]byte{0x91, 0x7E, 0x32, 0x5D, 0x72, 0xFA, 0xB4, 0xCE}}
	iidIShellItemArray  = guid{0xB63EA76D, 0x1F85, 0x456F, [8]byte{0xA1, 0x9C, 0x48, 0x15, 0x9E, 0xFA, 0x85, 0x8B}}
)

const (
	sigdnFileSysPath = 0x80058000
	svgioSelection   = 0x1
	clsctxServer     = 0x1 | 0x4 // INPROC_SERVER | LOCAL_SERVER
	gaRoot           = 2
	swcDesktop       = 0x8
	swfoNeedDispatch = 0x1
)

// variant is a VARIANT holding a VT_I4 (24 bytes on x64).
type variant struct {
	vt       uint16
	reserved [3]uint16
	val      int64
	pad      int64
}

// vcall calls method idx of a COM interface pointer.
//
//go:uintptrescapes
func vcall(obj uintptr, idx int, args ...uintptr) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vt + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func release(o uintptr) {
	if o != 0 {
		vcall(o, 2)
	}
}

func qi(o uintptr, iid *guid) uintptr {
	var p uintptr
	if vcall(o, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p))) != 0 {
		return 0
	}
	return p
}

func ptrString(p uintptr) string {
	if p == 0 {
		return ""
	}
	var s []uint16
	for i := uintptr(0); ; i += 2 {
		c := *(*uint16)(unsafe.Pointer(p + i))
		if c == 0 {
			break
		}
		s = append(s, c)
	}
	return syscall.UTF16ToString(s)
}

// IShellWindows: 7 get_Count, 8 Item, 15 FindWindowSW. IServiceProvider: 3 QueryService.
// IShellBrowser: 3 GetWindow, 15 QueryActiveShellView. IFolderView: 8 Items.
// IShellItemArray: 7 GetCount, 8 GetItemAt. IShellItem: 5 GetDisplayName.

func connectShellWindows() uintptr {
	var sw uintptr
	if r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidShellWindows)), 0, clsctxServer,
		uintptr(unsafe.Pointer(&iidIShellWindows)), uintptr(unsafe.Pointer(&sw))); r != 0 || sw == 0 {
		logf("CoCreateInstance(ShellWindows) failed: %#x", r)
		return 0
	}
	return sw
}

func shellSelection(fg, tab uintptr, desktop bool) []string {
	sw := connectShellWindows()
	if sw == 0 {
		return nil
	}
	defer release(sw)
	if desktop {
		loc := variant{vt: 3} // VT_I4, CSIDL_DESKTOP (0)
		empty := variant{}
		var hwnd int32
		var disp uintptr
		if vcall(sw, 15, uintptr(unsafe.Pointer(&loc)), uintptr(unsafe.Pointer(&empty)), swcDesktop,
			uintptr(unsafe.Pointer(&hwnd)), swfoNeedDispatch, uintptr(unsafe.Pointer(&disp))) != 0 || disp == 0 {
			return nil
		}
		defer release(disp)
		paths, _ := windowSelection(disp, 0, 0)
		return paths
	}
	var n int32
	vcall(sw, 7, uintptr(unsafe.Pointer(&n)))
	for i := int32(0); i < n; i++ {
		v := variant{vt: 3, val: int64(i)} // VT_I4
		var disp uintptr
		vcall(sw, 8, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&disp)))
		if disp == 0 {
			continue
		}
		paths, mine := windowSelection(disp, fg, tab)
		release(disp)
		if mine {
			return paths
		}
	}
	return nil
}

// windowSelection reports the selection of one ShellWindows entry, and
// whether that entry is the window (and tab) the user is looking at.
func windowSelection(disp, fg, tab uintptr) ([]string, bool) {
	sp := qi(disp, &iidIServiceProvider)
	if sp == 0 {
		return nil, false
	}
	defer release(sp)
	var sb uintptr
	if vcall(sp, 3, uintptr(unsafe.Pointer(&sidTopLevelBrowser)), uintptr(unsafe.Pointer(&iidIShellBrowser)),
		uintptr(unsafe.Pointer(&sb))) != 0 || sb == 0 {
		return nil, false
	}
	defer release(sb)
	var h uintptr
	vcall(sb, 3, uintptr(unsafe.Pointer(&h)))
	if tab != 0 {
		if h != tab {
			return nil, false
		}
	} else if root, _, _ := pGetAncestor.Call(h, gaRoot); fg != 0 && root != fg {
		return nil, false
	}
	var view uintptr
	if vcall(sb, 15, uintptr(unsafe.Pointer(&view))) != 0 || view == 0 {
		return nil, true
	}
	defer release(view)
	fv := qi(view, &iidIFolderView)
	if fv == 0 {
		return nil, true
	}
	defer release(fv)
	var arr uintptr
	if vcall(fv, 8, svgioSelection, uintptr(unsafe.Pointer(&iidIShellItemArray)), uintptr(unsafe.Pointer(&arr))) != 0 || arr == 0 {
		return nil, true // nothing selected
	}
	defer release(arr)
	var c uint32
	vcall(arr, 7, uintptr(unsafe.Pointer(&c)))
	var paths []string
	for j := uint32(0); j < c && j < 50; j++ {
		var it uintptr
		if vcall(arr, 8, uintptr(j), uintptr(unsafe.Pointer(&it))) != 0 || it == 0 {
			continue
		}
		var p uintptr
		if vcall(it, 5, sigdnFileSysPath, uintptr(unsafe.Pointer(&p))) == 0 && p != 0 {
			paths = append(paths, ptrString(p))
			pCoTaskMemFree.Call(p)
		} else {
			paths = append(paths, "") // not a file on disk (e.g. Home, a library)
		}
		release(it)
	}
	return paths, true
}

// ---------- a single COM thread answers the keyboard hook ----------

type selReq struct {
	fg, tab uintptr
	desktop bool
	reply   chan []string
}

var selCh = make(chan selReq, 1)

func selectionWorker() {
	runtime.LockOSThread()
	pCoInit.Call(0, 0x2) // COINIT_APARTMENTTHREADED
	// Initialize the Shell's COM proxy before the first timed key press.
	release(connectShellWindows())
	for r := range selCh {
		r.reply <- shellSelection(r.fg, r.tab, r.desktop)
	}
}

// querySelection asks for the selection of Explorer window fg, giving up
// after budget so the keyboard is never held up for long.
func querySelection(fg uintptr, desktop bool, budget time.Duration) ([]string, bool) {
	r := selReq{fg: fg, desktop: desktop, reply: make(chan []string, 1)}
	if !desktop {
		cls, _ := syscall.UTF16PtrFromString("ShellTabWindowClass")
		r.tab, _, _ = pFindWindowEx.Call(fg, 0, uintptr(unsafe.Pointer(cls)), 0) // the active tab (Windows 11)
	}
	select {
	case selCh <- r:
	default:
		return nil, false // the worker is still busy with an earlier question
	}
	select {
	case p := <-r.reply:
		return p, true
	case <-time.After(budget):
		return nil, false
	}
}
