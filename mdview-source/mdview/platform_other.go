//go:build !windows

package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Non-Windows build: used for testing the server; prints the URL.
const isDesktop = false

func systemLanguage() string {
	for _, variable := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(variable); value != "" {
			if end := strings.IndexAny(value, "-_.@"); end >= 0 {
				value = value[:end]
			}
			if strings.EqualFold(value, "ja") {
				return "ja"
			}
			break
		}
	}
	return "en"
}

func fatal(msg string)                     { fmt.Fprintln(os.Stderr, msg); os.Exit(1) }
func notify(msg string)                    { fmt.Println(msg) }
func openWindow(u string) error            { fmt.Println("OPEN", u); return nil }
func runViewer(string) error               { return errors.New("Windows only") }
func openExternal(u string)                { fmt.Println("EXTERNAL", u) }
func reveal(p string)                      {}
func pickFile(pickRequest) (string, error) { return "", errPickerUnsupported }
func decodeLegacy(b []byte) (string, bool) { return "", false }
func encodeLegacy(s string) ([]byte, bool) { return nil, false }
func register() error                      { return errors.New("Windows only") }
func unregister() error                    { return errors.New("Windows only") }
func isRegistered() bool                   { return false }
func isPackaged() bool                     { return false }
func openWithDialog() error                { return errors.New("Windows only") }
func openStartupSettings() error           { return errors.New("Windows only") }

func claimResident() (func(), error)         { return func() {}, nil }
func runTray(bool, []string) error           { return nil }
func previousSpaceSetting() bool             { return false }
func clearLegacySpaceStartup() error         { return nil }
func replaceStateFile(from, to string) error { return os.Rename(from, to) }
func updateSpaceHook()                       {}
func focusWindow(string) bool                { return false }
func viewerExists(string) bool               { return false }
func allowForeground(int)                    {}

func activateViewer(files []string) {
	if len(files) == 0 {
		launchWindow(baseURL + "/")
		return
	}
	for _, path := range files {
		launchWindow(baseURL + viewerURL(url.Values{"open": {path}}))
	}
}

func dataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "MDDarkPreview")
	os.MkdirAll(dir, 0o755)
	return dir
}

// Test-only route (non-Windows builds): simulate a Space press.
func debugRoutes(api func(string, http.HandlerFunc)) {
	api("/api/debugpeek", func(w http.ResponseWriter, r *http.Request) {
		targets := openSelectedPreviews(r.URL.Query()["path"])
		for _, target := range targets {
			launchWindow(baseURL + target)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "urls": targets})
	})
}

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }
