package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestViewerDisplaysAppNameAndVersion(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47821/", nil)
	w := httptest.NewRecorder()
	routes().ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "<title>"+friendlyName+"</title>") ||
		!strings.Contains(body, `id="about-version">`+appVersion+`</dd>`) ||
		strings.Contains(body, "__APP_NAME__") || strings.Contains(body, "__APP_VERSION__") {
		t.Fatalf("viewer did not render its name and version (HTTP %d)", w.Code)
	}
}

func TestDocumentWindowsKeepDistinctPaths(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a", "同じ名前.md")
	second := filepath.Join(dir, "b", "同じ名前.md")
	if fileWindowTitle(first) == fileWindowTitle(second) {
		t.Fatal("two files with the same name share the same window title")
	}
	if isDesktop {
		t.Skip("checking fallback URLs without opening native windows")
	}
	for _, path := range []string{first, second} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# 文書"), 0o600); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(map[string]any{"path": path, "mode": "split", "anchor": "文書"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/window", strings.NewReader(string(body)))
		w := httptest.NewRecorder()
		handleOpenWindow(w, req)
		var response struct{ URL string }
		if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != http.StatusOK || err != nil {
			t.Fatalf("opening %s returned %d: %s", path, w.Code, w.Body.String())
		}
		target, err := url.Parse(response.URL)
		if err != nil {
			t.Fatal(err)
		}
		query := target.Query()
		if !reflect.DeepEqual(query["open"], []string{path}) || query.Get("mode") != "split" || query.Get("anchor") != "文書" || query.Has("peek") {
			t.Fatalf("opening %s returned %s", path, target)
		}
	}
}

func TestOpeningDocumentKeepsModeAndAnchorIntent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "document.md")
	rememberViewerIntent(path, viewerIntent{Mode: "edit", Anchor: "heading"})
	rememberViewerIntent(path, viewerIntent{Mode: "split"})
	if intent := takeViewerIntent(path); intent == nil || intent.Mode != "split" || intent.Anchor != "heading" {
		t.Fatalf("unexpected document intent: %+v", intent)
	}
	if intent := takeViewerIntent(path); intent != nil {
		t.Fatalf("document intent was not consumed: %+v", intent)
	}
}

func TestSelectedFilesUseNormalPreviewWindows(t *testing.T) {
	if isDesktop {
		t.Skip("checking preview URLs without opening native windows")
	}
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "文書.md"), filepath.Join(dir, "other.md")}
	for _, path := range files {
		if err := os.WriteFile(path, []byte("# Preview"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	targets := openSelectedPreviews(files)
	if len(targets) != len(files) {
		t.Fatalf("expected a window for each selection, got %v", targets)
	}
	for i, target := range targets {
		if want := viewerURL(url.Values{"open": {files[i]}, "mode": {"preview"}}); target != want {
			t.Errorf("preview target = %q, want %q", target, want)
		}
	}
}

func TestLaunchFocusMatchesOnlyRequestedViewer(t *testing.T) {
	dir := t.TempDir()
	file := fileWindowTitle(filepath.Join(dir, "document.md"))
	for _, title := range []string{"● " + file, "Untitled 12 - " + friendlyName, "無題 12 - " + friendlyName, "● document.md (12) - " + friendlyName} {
		if !matchesLaunchedViewer(title, file, 12) {
			t.Errorf("could not locate launched window %q", title)
		}
	}
	for _, title := range []string{"Untitled 2 - " + friendlyName, "無題 112 - " + friendlyName, fileWindowTitle(filepath.Join(dir, "other.md")), friendlyName} {
		if matchesLaunchedViewer(title, file, 12) {
			t.Errorf("matched an unrelated window %q", title)
		}
	}
}

func TestNewFileUsesResolvedDirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	if got, want := canonicalViewerPath(filepath.Join(alias, "new.md")), canonicalViewerPath(filepath.Join(target, "new.md")); got != want {
		t.Fatalf("new file path = %q, want %q", got, want)
	}
}

func TestSettingsPreserveDefaultsAndRejectInvalidChanges(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	if err := writeStateFile("settings.json", []byte(`{"space":true,"theme":"light","openMode":"edit"}`)); err != nil {
		t.Fatal(err)
	}
	legacy, err := loadPreferences()
	if err != nil || legacy.PeekShortcut != "Space" || legacy.ModeShortcut != "Ctrl+Shift+V" || legacy.Language != "system" {
		t.Fatalf("loading old settings: %+v, %v", legacy, err)
	}
	old := prefs
	prefs = legacy
	t.Cleanup(func() { prefs = old })
	post := func(body string, wantStatus int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(body))
		w := httptest.NewRecorder()
		handleSettings(w, req)
		if w.Code != wantStatus {
			t.Fatalf("POST %s returned %d, want %d: %s", body, w.Code, wantStatus, w.Body.String())
		}
	}
	post(`{"modeShortcut":"Ctrl+Shift+S","theme":"system"}`, http.StatusBadRequest)
	post(`{"modeShortcut":"Space"}`, http.StatusBadRequest)
	post(`{"peekShortcut":"Ctrl+Shift+N"}`, http.StatusBadRequest)
	post(`{"modeShortcut":"F8"}`, http.StatusOK)
	post(`{"language":"fr","theme":"system"}`, http.StatusBadRequest)
	post(`{"language":"en"}`, http.StatusOK)
	peek := legacy.PeekShortcut
	if isDesktop {
		post(`{"peekShortcut":"Ctrl+Alt+P"}`, http.StatusOK)
		peek = "Ctrl+Alt+P"
	} else {
		post(`{"peekShortcut":"Ctrl+Alt+P"}`, http.StatusBadRequest)
	}
	saved, err := loadPreferences()
	want := legacy
	want.PeekShortcut = peek
	want.ModeShortcut = "F8"
	want.Language = "en"
	if err != nil || saved != want {
		t.Fatalf("loading saved settings: %+v, %v; want %+v", saved, err, want)
	}
	post(`{"modeShortcut":"Ctrl+Shift+V"}`, http.StatusOK)
	post(`{"language":"system"}`, http.StatusOK)
	if isDesktop {
		post(`{"peekShortcut":"Space"}`, http.StatusOK)
	}
	if restored, err := loadPreferences(); err != nil || restored != legacy {
		t.Fatalf("loading reset settings: %+v, %v; want %+v", restored, err, legacy)
	}
}

func TestPickerStateBypassesFullEventQueue(t *testing.T) {
	sub := &liveSubscriber{events: make(chan string, 1), pickerChanged: make(chan struct{}, 1)}
	subsMu.Lock()
	subs[sub] = struct{}{}
	subsMu.Unlock()
	defer func() {
		subsMu.Lock()
		delete(subs, sub)
		subsMu.Unlock()
	}()
	broadcast("fill the general queue")
	setPickerActive(true)
	setPickerActive(false)
	select {
	case <-sub.pickerChanged:
		if pickerActive.Load() {
			t.Fatal("subscriber was not notified of the latest picker state")
		}
	default:
		t.Fatal("general queue prevented the picker state notification")
	}
}

func TestTrayPopupPlacement(t *testing.T) {
	for _, tc := range []struct {
		name         string
		anchor, work trayRect
		gap          int32
		want         trayPopup
	}{
		{"primary bottom taskbar", trayRect{1401, 904, 1402, 905}, trayRect{0, 0, 1493, 885}, 12, trayPopup{1401, 872, true, true}},
		{"primary at 150 percent", trayRect{1401, 904, 1402, 905}, trayRect{0, 0, 1493, 885}, 18, trayPopup{1401, 866, true, true}},
		{"monitor above and left", trayRect{-540, 894, -538, 895}, trayRect{-2560, -234, -512, 870}, 12, trayPopup{-539, 857, true, true}},
		{"top taskbar", trayRect{72, 20, 86, 36}, trayRect{0, 48, 1920, 1080}, 12, trayPopup{79, 60, false, false}},
		{"right taskbar with display offset", trayRect{4134, 600, 4148, 614}, trayRect{2240, 119, 4112, 1199}, 12, trayPopup{4099, 626, true, false}},
		{"overflow panel above taskbar", trayRect{1220, 746, 1244, 770}, trayRect{0, 0, 1493, 885}, 12, trayPopup{1232, 734, true, true}},
		{"missing monitor information", trayRect{1220, 746, 1244, 770}, trayRect{}, 12, trayPopup{1232, 734, true, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := placeTrayPopup(tc.anchor, tc.work, tc.gap); got != tc.want {
				t.Fatalf("popup placement = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSaveFilePreservesOriginalOnConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "日本語.md")
	if _, err := saveFile(path, []byte("original"), nil); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := saveFile(path, []byte("new file"), nil); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("create over existing file returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatalf("conflicting create left %q, %v", got, err)
	}
	if _, err := saveFile(path, []byte("updated document"), original); err != nil {
		t.Fatal(err)
	}
	if _, err := saveFile(path, []byte("stale edit"), original); !errors.Is(err, errSaveChanged) {
		t.Fatalf("save over external change returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "updated document" {
		t.Fatalf("stale save left %q, %v", got, err)
	}
	if names, err := os.ReadDir(filepath.Dir(path)); err != nil || len(names) != 1 {
		t.Fatalf("save left temporary files: %v, %v", names, err)
	}
}

func TestLaunchModes(t *testing.T) {
	filename, err := filepath.Abs(filepath.Join("文書", "テスト.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		args     []string
		packaged bool
		mode     launchMode
		files    []string
	}{
		{name: "normal Store launch", packaged: true, mode: launchNormal},
		{name: "normal portable launch", mode: launchNormal},
		{name: "open document", args: []string{filename}, packaged: true, mode: launchNormal, files: []string{filename}},
		{name: "Store sign in", args: []string{"--startup"}, packaged: true, mode: launchBackground},
		{name: "Store sign in ignores document argument", args: []string{"--startup", filename}, packaged: true, mode: launchBackground},
		{name: "legacy portable login", args: []string{"--background"}, mode: launchBackground},
		{name: "portable ignores Store startup entry", args: []string{"--startup"}, mode: launchIgnore},
		{name: "association registration", args: []string{"--register"}, mode: launchRegister},
		{name: "association removal", args: []string{"--unregister"}, mode: launchUnregister},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, files := parseLaunch(tc.args, tc.packaged)
			if mode != tc.mode || !reflect.DeepEqual(files, tc.files) {
				t.Fatalf("got mode %v and files %q, want %v and %q", mode, files, tc.mode, tc.files)
			}
		})
	}
}

func TestResidentActivation(t *testing.T) {
	previous := instanceSecret
	instanceSecret = "resident-test-secret"
	t.Cleanup(func() { instanceSecret = previous })
	activated := make(chan []string, 2)
	handler := handleActivation(func(files []string) { activated <- files })
	for _, tc := range []struct {
		name, method, key, body string
		want                    int
		files                   []string
	}{
		{"reject GET", http.MethodGet, instanceSecret, "null", http.StatusMethodNotAllowed, nil},
		{"reject missing secret", http.MethodPost, "", "null", http.StatusForbidden, nil},
		{"reject invalid input", http.MethodPost, instanceSecret, "{}", http.StatusBadRequest, nil},
		{"reopen resident viewer", http.MethodPost, instanceSecret, "null", http.StatusNoContent, nil},
		{"open a document from Explorer", http.MethodPost, instanceSecret, `["日本語.md"]`, http.StatusNoContent, []string{"日本語.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/api/activate", strings.NewReader(tc.body))
			r.Header.Set("X-Instance", tc.key)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d", w.Code, tc.want)
			}
			if tc.want != http.StatusNoContent {
				return
			}
			select {
			case files := <-activated:
				if !reflect.DeepEqual(files, tc.files) {
					t.Fatalf("files %v, want %v", files, tc.files)
				}
			case <-time.After(time.Second):
				t.Fatal("resident was not activated")
			}
		})
	}
}

func TestPickerResponses(t *testing.T) {
	for _, tc := range []struct {
		name, method, body, path string
		err                      error
		want                     int
	}{
		{"reject GET", http.MethodGet, "", "", nil, http.StatusMethodNotAllowed},
		{"reject malformed body", http.MethodPost, "{", "", nil, http.StatusBadRequest},
		{"open chosen path", http.MethodPost, `{"windowTitle":"はじめに.md - ` + friendlyName + `"}`, "日本語.md", nil, http.StatusOK},
		{"cancel Save As", http.MethodPost, `{"save":true,"name":"日本語.md"}`, "", nil, http.StatusOK},
		{"window closed while selecting", http.MethodPost, "{}", "", errors.New("owner not available"), http.StatusInternalServerError},
		{"browser-only development", http.MethodPost, "{}", "", errPickerUnsupported, http.StatusNotImplemented},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			handler := handlePick(func(req pickRequest) (string, error) {
				calls++
				if !pickerActive.Load() {
					t.Fatal("picker opened without acquiring the modal state")
				}
				if tc.name == "cancel Save As" && (!req.Save || req.Name != "日本語.md") {
					t.Fatalf("incorrect save request: %+v", req)
				}
				return tc.path, tc.err
			})
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tc.method, "/api/pick", strings.NewReader(tc.body)))
			if w.Code != tc.want || pickerActive.Load() {
				t.Fatalf("request returned %d, picker still active: %v, body %s", w.Code, pickerActive.Load(), w.Body)
			}
			if tc.want == http.StatusOK {
				var result struct{ Path string }
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Path != tc.path || calls != 1 {
					t.Fatalf("picker returned %q with %d calls: %v", w.Body, calls, err)
				}
			}
			if (tc.want == http.StatusBadRequest || tc.want == http.StatusMethodNotAllowed) && calls != 0 {
				t.Fatal("invalid request opened a dialog")
			}
		})
	}
}

func TestPickerRejectsSecondDialog(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	first := httptest.NewRecorder()
	done := make(chan struct{})
	pick := handlePick(func(req pickRequest) (string, error) {
		close(started)
		<-release
		return "first.md", nil
	})
	go func() {
		defer close(done)
		pick.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/pick", strings.NewReader("{}")))
	}()
	t.Cleanup(func() {
		close(release)
		<-done
		if first.Code != http.StatusOK || pickerActive.Load() {
			t.Error("first picker did not close cleanly")
		}
	})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first picker did not open")
	}
	second := httptest.NewRecorder()
	pick.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/pick", strings.NewReader("{}")))
	if second.Code != http.StatusConflict || !pickerActive.Load() {
		t.Fatalf("second picker returned %d and active = %v", second.Code, pickerActive.Load())
	}
}
