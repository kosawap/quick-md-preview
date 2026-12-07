//go:build windows

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const isDesktop = true

const (
	progID   = "MDDarkPreview.md"
	noWindow = 0x08000000 // CREATE_NO_WINDOW
)

var exts = []string{".md", ".markdown", ".mdown", ".mkd"}

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	user32         = syscall.NewLazyDLL("user32.dll")
	advapi32       = syscall.NewLazyDLL("advapi32.dll")
	shell32        = syscall.NewLazyDLL("shell32.dll")
	pMB2WC         = kernel32.NewProc("MultiByteToWideChar")
	pWC2MB         = kernel32.NewProc("WideCharToMultiByte")
	pMessageBox    = user32.NewProc("MessageBoxW")
	pRegCreateKey  = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValue   = advapi32.NewProc("RegSetValueExW")
	pRegDeleteTree = advapi32.NewProc("RegDeleteTreeW")
	pRegDeleteVal  = advapi32.NewProc("RegDeleteKeyValueW")
	pSHChange      = shell32.NewProc("SHChangeNotify")
	pShellExecute  = shell32.NewProc("ShellExecuteW")
	pPackageFamily = kernel32.NewProc("GetCurrentPackageFamilyName")
)

var packageFamily = currentPackageFamily()

func currentPackageFamily() string {
	var size uint32
	status, _, _ := pPackageFamily.Call(uintptr(unsafe.Pointer(&size)), 0)
	if status != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) || size == 0 {
		return ""
	}
	name := make([]uint16, size)
	status, _, _ = pPackageFamily.Call(uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&name[0])))
	if status != 0 {
		return ""
	}
	return syscall.UTF16ToString(name)
}

func isPackaged() bool { return packageFamily != "" }

var getUserDefaultUILanguage = kernel32.NewProc("GetUserDefaultUILanguage")

func systemLanguage() string {
	language, _, _ := getUserDefaultUILanguage.Call()
	if language&0x03ff == 0x11 { // PRIMARYLANGID and LANG_JAPANESE
		return "ja"
	}
	return "en"
}

func msgBox(text string, flags uintptr) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(friendlyName)
	pMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags)
}

func fatal(msg string)  { msgBox(msg, 0x10); os.Exit(1) }
func notify(msg string) { msgBox(msg, 0x40) }

func dataDir() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		d = os.TempDir()
	}
	if isPackaged() {
		d = filepath.Join(d, "Packages", packageFamily, "LocalState")
	} else {
		d = filepath.Join(d, "MDDarkPreview")
	}
	os.MkdirAll(d, 0o755)
	return d
}

func replaceStateFile(from, to string) error {
	const sharingViolation = syscall.Errno(32)
	for attempt := 0; ; attempt++ {
		err := os.Rename(from, to)
		if attempt == 7 || !errors.Is(err, sharingViolation) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func findBrowser() string {
	var c []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		if b := os.Getenv(env); b != "" {
			c = append(c, filepath.Join(b, `Microsoft\Edge\Application\msedge.exe`))
		}
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if b := os.Getenv(env); b != "" {
			c = append(c, filepath.Join(b, `Google\Chrome\Application\chrome.exe`))
		}
	}
	for _, p := range c {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// openWindow opens the viewer as a chromeless app window with its own profile.
func openWindow(u string) error {
	b := findBrowser()
	if b == "" {
		openExternal(u)
		return nil
	}
	target, err := url.Parse(u)
	if err != nil {
		return err
	}
	query := target.Query()
	var title string
	if path := query.Get("open"); path != "" {
		title = fileWindowTitle(path)
	}
	number := windowNumber.Add(1)
	query.Set("windowNumber", strconv.FormatUint(number, 10))
	target.RawQuery = query.Encode()
	logf("openWindow %s via %s", u, b)
	cmd := exec.Command(b,
		"--app="+target.String(),
		"--user-data-dir="+filepath.Join(dataDir(), "browser"),
		"--no-first-run", "--no-default-browser-check",
		"--disable-features=Translate,msUndersideButton,msEdgeSidebarV2",
		"--window-size=1200,860")
	if err := cmd.Start(); err != nil {
		return err
	}
	allowForeground(cmd.Process.Pid)
	cmd.Process.Release()
	go focusLaunchedViewer(title, number)
	return nil
}

func openExternal(u string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	cmd.Start()
}

func reveal(p string) {
	if p == "" {
		return
	}
	cmd := exec.Command("explorer")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer /select,"` + p + `"`}
	cmd.Start()
}

// ---------- legacy (Shift_JIS / CP932) text ----------

func decodeLegacy(b []byte) (string, bool) {
	if len(b) == 0 {
		return "", true
	}
	n, _, _ := pMB2WC.Call(932, 8 /*MB_ERR_INVALID_CHARS*/, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if n == 0 {
		return "", false
	}
	buf := make([]uint16, n)
	pMB2WC.Call(932, 8, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&buf[0])), n)
	return syscall.UTF16ToString(buf), true
}

func encodeLegacy(s string) ([]byte, bool) {
	u := utf16.Encode([]rune(s))
	if len(u) == 0 {
		return []byte{}, true
	}
	var used int32
	n, _, _ := pWC2MB.Call(932, 0, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), 0, 0, 0, uintptr(unsafe.Pointer(&used)))
	if n == 0 || used != 0 {
		return nil, false // a character CP932 can't hold: save as UTF-8 instead
	}
	out := make([]byte, n)
	pWC2MB.Call(932, 0, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&out[0])), n, 0, 0)
	return out, true
}

// ---------- file association (per user, no admin) ----------

func regSet(key, name, val string) error {
	k, _ := syscall.UTF16PtrFromString(key)
	var h syscall.Handle
	r, _, _ := pRegCreateKey.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(k)), 0, 0, 0,
		uintptr(syscall.KEY_SET_VALUE|syscall.KEY_QUERY_VALUE), 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(h)
	var np *uint16
	if name != "" {
		np, _ = syscall.UTF16PtrFromString(name)
	}
	d := syscall.StringToUTF16(val)
	r, _, _ = pRegSetValue.Call(uintptr(h), uintptr(unsafe.Pointer(np)), 0, syscall.REG_SZ,
		uintptr(unsafe.Pointer(&d[0])), uintptr(len(d)*2))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func regGet(key string) string {
	k, _ := syscall.UTF16PtrFromString(key)
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, k, 0, syscall.KEY_QUERY_VALUE, &h) != nil {
		return ""
	}
	defer syscall.RegCloseKey(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf) * 2)
	var typ uint32
	if syscall.RegQueryValueEx(h, nil, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func openCmd() string {
	exe, _ := os.Executable()
	return `"` + exe + `" "%1"`
}

func register() error {
	if isPackaged() {
		return nil // the manifest already registers Markdown file types
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cls := `Software\Classes\`
	app := cls + `Applications\` + filepath.Base(exe)
	steps := [][3]string{
		{cls + progID, "", appText("Markdown ドキュメント", "Markdown Document")},
		{cls + progID + `\DefaultIcon`, "", `"` + exe + `",0`},
		{cls + progID + `\shell\open`, "FriendlyAppName", friendlyName},
		{cls + progID + `\shell\open\command`, "", openCmd()},
		{app, "FriendlyAppName", friendlyName},
		{app + `\DefaultIcon`, "", `"` + exe + `",0`},
		{app + `\shell\open\command`, "", openCmd()},
	}
	for _, e := range exts {
		steps = append(steps,
			[3]string{cls + e + `\OpenWithProgids`, progID, ""},
			[3]string{app + `\SupportedTypes`, e, ""})
	}
	for _, s := range steps {
		if err := regSet(s[0], s[1], s[2]); err != nil {
			return err
		}
	}
	pSHChange.Call(0x08000000, 0, 0, 0) // SHCNE_ASSOCCHANGED
	return nil
}

func unregister() error {
	if isPackaged() {
		return errors.New(appText("既定のアプリは Windows の設定から変更してください", "Change the default app in Windows Settings."))
	}
	exe, _ := os.Executable()
	del := func(k string) {
		p, _ := syscall.UTF16PtrFromString(k)
		pRegDeleteTree.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(p)))
	}
	del(`Software\Classes\` + progID)
	del(`Software\Classes\Applications\` + filepath.Base(exe))
	for _, e := range exts {
		k, _ := syscall.UTF16PtrFromString(`Software\Classes\` + e + `\OpenWithProgids`)
		v, _ := syscall.UTF16PtrFromString(progID)
		pRegDeleteVal.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(v)))
	}
	pSHChange.Call(0x08000000, 0, 0, 0)
	return nil
}

func isRegistered() bool {
	return isPackaged() || strings.EqualFold(regGet(`Software\Classes\`+progID+`\shell\open\command`), openCmd())
}

func openWindowsSettings(uri string) error {
	target, err := syscall.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}
	result, _, _ := pShellExecute.Call(0, 0, uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if result <= 32 {
		return fmt.Errorf("%s (ShellExecute: %d)", appText("Windows の設定を開けませんでした", "Could not open Windows Settings"), result)
	}
	return nil
}

func openStartupSettings() error {
	if !isPackaged() {
		return errors.New(appText("この設定は Microsoft Store 版で使えます", "This setting is available in the Microsoft Store version."))
	}
	return openWindowsSettings("ms-settings:startupapps")
}

func openWithDialog() error {
	if isPackaged() {
		return openWindowsSettings("ms-settings:defaultapps?registeredAUMID=" + url.QueryEscape(packageFamily+"!MDDarkPreview"))
	}
	p := filepath.Join(dataDir(), appText("サンプル.md", "Sample.md"))
	if _, err := os.Stat(p); err != nil {
		text := appText("このファイルは既定のアプリを選ぶためのサンプルです。", "Use this sample file to choose your default Markdown app.")
		if err := os.WriteFile(p, []byte("# "+friendlyName+"\n\n"+text+"\n"), 0o644); err != nil {
			return err
		}
	}
	sys := os.Getenv("SystemRoot")
	if sys == "" {
		sys = `C:\Windows`
	}
	return exec.Command(filepath.Join(sys, `System32\OpenWith.exe`), p).Start()
}

var logMu sync.Mutex

// logf appends a line to debug.log in the app's data directory.
func logf(format string, a ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	p := filepath.Join(dataDir(), "debug.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 1<<20 {
		os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, time.Now().Format("01-02 15:04:05.000 ")+format+"\n", a...)
}
