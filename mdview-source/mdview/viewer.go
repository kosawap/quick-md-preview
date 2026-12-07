package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	peekWindowTitle    = "Quick Preview - " + friendlyName
	peekWindowTitleJA  = "クイックプレビュー - " + friendlyName
	windowStartTimeout = 5 * time.Second
)

var (
	viewerMu         sync.Mutex
	openingFiles     = map[string]time.Time{}
	openingIntents   = map[string]*viewerIntent{}
	peekMu           sync.Mutex
	peekPaths        []string
	transferID       = regexp.MustCompile(`^(?:[0-9a-f-]{36}|legacy-\d+)$`)
	titlePathEscapes = strings.NewReplacer("␠", "␠␠", "\u00a0", "␠n", " ", "\u00a0")
)

type viewerIntent struct {
	Mode   string `json:"mode,omitempty"`
	Anchor string `json:"anchor,omitempty"`
}

func canonicalViewerPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	// Save As may name a file that does not exist yet inside a junction.
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path))
	}
	return path
}

func fileWindowTitle(path string) string {
	name := filepath.Base(path)
	// Chromium collapses ASCII spaces in window titles. Keep distinct paths
	// distinct even when the only difference is consecutive spaces.
	return titlePathEscapes.Replace(name) + " — " + titlePathEscapes.Replace(strings.TrimSuffix(path, name)) + " - " + friendlyName
}

func matchesViewerTitle(title, wanted string) bool {
	title = strings.TrimPrefix(title, "● ")
	peek := title == peekWindowTitle || strings.HasSuffix(title, " - "+peekWindowTitle) ||
		title == peekWindowTitleJA || strings.HasSuffix(title, " - "+peekWindowTitleJA)
	switch wanted {
	case "":
		return !peek && (title == friendlyName || strings.HasSuffix(title, " - "+friendlyName))
	case peekWindowTitle:
		return peek
	default:
		return strings.EqualFold(title, wanted)
	}
}

func viewerURL(query url.Values) string {
	if len(query) == 0 {
		return "/"
	}
	return "/?" + query.Encode()
}

// A launch is pending until Chromium creates its window. Keep other requests
// for the same document from creating a second window during that interval.
func rememberOpening(title string) {
	key := strings.ToLower(title)
	deadline := time.Now().Add(windowStartTimeout)
	openingFiles[key] = deadline
	go func() {
		for time.Now().Before(deadline) && !viewerExists(title) {
			time.Sleep(75 * time.Millisecond)
		}
		viewerMu.Lock()
		if openingFiles[key] == deadline {
			delete(openingFiles, key)
		}
		viewerMu.Unlock()
	}()
}

// The renderer can fetch a pending action on its first document request if
// the broadcast went out before its live connection was ready.
func rememberViewerIntent(path string, intent viewerIntent) {
	key := strings.ToLower(path)
	viewerMu.Lock()
	if previous := openingIntents[key]; previous != nil {
		if intent.Mode == "" {
			intent.Mode = previous.Mode
		}
		if intent.Anchor == "" {
			intent.Anchor = previous.Anchor
		}
	}
	openingIntents[key] = &intent
	viewerMu.Unlock()
	time.AfterFunc(windowStartTimeout, func() {
		viewerMu.Lock()
		if openingIntents[key] == &intent {
			delete(openingIntents, key)
		}
		viewerMu.Unlock()
	})
}

func takeViewerIntent(path string) *viewerIntent {
	viewerMu.Lock()
	defer viewerMu.Unlock()
	key := strings.ToLower(path)
	intent := openingIntents[key]
	delete(openingIntents, key)
	return intent
}

func openViewerWindow(query url.Values, title string) (string, error) {
	path := viewerURL(query)
	if !isDesktop {
		return path, nil
	}
	viewerMu.Lock()
	defer viewerMu.Unlock()
	if title != "" && (focusWindow(title) || time.Now().Before(openingFiles[strings.ToLower(title)])) {
		return "", nil
	}
	if err := openWindow(baseURL + path); err != nil {
		return "", err
	}
	if title != "" {
		rememberOpening(title)
	}
	return "", nil
}

func openDocumentWindow(path, anchor, mode string) (string, error) {
	path = canonicalViewerPath(path)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRead {
		return "", errors.New(appText("ファイルを開けません: ", "Could not open file: ") + path)
	}
	query := url.Values{"open": {path}}
	if mode != "" {
		query.Set("mode", mode)
	}
	if anchor != "" {
		query.Set("anchor", anchor)
	}
	if isDesktop && (mode != "" || anchor != "") {
		rememberViewerIntent(path, viewerIntent{Mode: mode, Anchor: anchor})
	}
	result, err := openViewerWindow(query, fileWindowTitle(path))
	if err == nil && isDesktop && (mode != "" || anchor != "") {
		broadcast(map[string]string{"type": "document-focus", "path": path, "mode": mode, "anchor": anchor})
	}
	return result, err
}

func handleOpenWindow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Path, Base, Relative, Anchor, Draft, Import, Mode string
		Edit                                              bool
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil ||
		(request.Mode != "" && !validMode(request.Mode)) ||
		(request.Draft != "" && (!transferID.MatchString(request.Draft) || request.Import != "")) ||
		(request.Import != "" && !transferID.MatchString(request.Import)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": appText("開くファイルの情報が正しくありません", "Invalid request to open a file.")})
		return
	}
	if request.Mode == "" && request.Edit {
		request.Mode = "edit"
	}
	if pickerActive.Load() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": appText("ファイル選択画面を閉じてから開いてください", "Close the file selection dialog and try again.")})
		return
	}
	var target string
	var err error
	if request.Path != "" || request.Relative != "" {
		var path string
		path, err = resolve(url.Values{"path": {request.Path}, "base": {request.Base}, "rel": {request.Relative}})
		if err == nil {
			target, err = openDocumentWindow(path, request.Anchor, request.Mode)
		}
	} else {
		query := url.Values{}
		if request.Draft != "" {
			query.Set("draft", request.Draft)
		}
		if request.Import != "" {
			query.Set("import", request.Import)
		}
		if request.Mode != "" {
			query.Set("mode", request.Mode)
		}
		target, err = openViewerWindow(query, "")
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": target})
}

func peekFiles(files []string) {
	if len(files) == 0 || pickerActive.Load() {
		return
	}
	peekMu.Lock()
	defer peekMu.Unlock()
	peekPaths = append([]string(nil), files...)
	received := broadcastTo(true, map[string]any{"type": "peek", "paths": peekPaths})
	if isDesktop {
		query := url.Values{"open": files, "peek": {"1"}}
		if _, err := openViewerWindow(query, peekWindowTitle); err != nil {
			logf("open preview: %v", err)
		}
	} else if !received {
		launchWindow(baseURL + viewerURL(url.Values{"open": files, "peek": {"1"}}))
	}
}
