// Quick MD preview is a small Markdown viewer for Windows.
// It serves an embedded viewer on 127.0.0.1 and opens it in an
// Edge (or Chrome) app window. Usage: mdview.exe [file.md]
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web
var webFS embed.FS

const (
	appID        = "mddark-resident"
	friendlyName = "Quick MD preview"
	prefPort     = 47821
	maxRead      = 50 << 20
)

// The MSIX build sets appVersion to the version written to the package manifest.
var appVersion string

var (
	token        string
	liveCount    atomic.Int64
	everLive     atomic.Bool
	lastChange   atomic.Int64 // unix ms when liveCount last hit 0
	windowNumber atomic.Uint64
	started      = time.Now()

	subsMu sync.Mutex
	subs   = map[*liveSubscriber]struct{}{}

	saveMu  sync.Mutex
	watchMu sync.Mutex
	watched = map[string]int64{}
)

var baseURL string
var instanceSecret string

type instanceAddress struct {
	Port   int    `json:"port"`
	Secret string `json:"secret"`
	PID    int    `json:"pid"`
}

type launchMode uint8

const (
	launchNormal launchMode = iota
	launchBackground
	launchRegister
	launchUnregister
	launchIgnore
)

func parseLaunch(args []string, packaged bool) (launchMode, []string) {
	var files []string
	mode := launchNormal
	for _, a := range args {
		switch a {
		case "--register":
			return launchRegister, nil
		case "--unregister":
			return launchUnregister, nil
		case "--background":
			mode = launchBackground // legacy login entry for portable installations
		case "--startup":
			if !packaged {
				return launchIgnore, nil
			}
			mode = launchBackground
		default:
			if abs, err := filepath.Abs(a); err == nil {
				a = abs
			}
			files = append(files, a)
		}
	}
	if mode == launchBackground {
		return mode, nil
	}
	return mode, files
}

func main() {
	if isDesktop && len(os.Args) == 3 && os.Args[1] == "--viewer" {
		if err := runViewer(os.Args[2]); err != nil {
			fatal(appText("ウィンドウを開けませんでした: ", "Could not open the window: ") + err.Error())
		}
		return
	}
	mode, files := parseLaunch(os.Args[1:], isPackaged())
	switch mode {
	case launchRegister:
		report(register(), appText("関連付けを登録しました。", "Registered file associations."))
		return
	case launchUnregister:
		report(unregister(), appText("関連付けを解除しました。", "Removed file associations."))
		return
	case launchIgnore:
		return
	}
	bg := mode == launchBackground
	if isDesktop {
		// A second launch uses the resident instance, including on a fallback port.
		release, err := claimResident()
		if err != nil {
			fatal(appText("起動できませんでした: ", "Could not start: ") + err.Error())
			return
		}
		if release == nil {
			if !bg && !activateResident(files) {
				fatal(appText("常駐アプリに接続できませんでした", "Could not connect to Quick MD preview in the notification area."))
			}
			return
		}
		defer release()
	}

	var err error
	prefs, err = loadPreferences()
	if err != nil {
		logf("load settings: %v", err)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", prefPort))
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fatal(appText("起動できませんでした: ", "Could not start: ") + err.Error())
		}
	}
	token = randHex(16)
	baseURL = "http://" + ln.Addr().String()
	if isDesktop {
		instanceSecret = randHex(16)
		addr := instanceAddress{Port: ln.Addr().(*net.TCPAddr).Port, Secret: instanceSecret, PID: os.Getpid()}
		data, _ := json.Marshal(addr)
		if err := writeStateFile("resident-address.json", data); err != nil {
			fatal(appText("常駐アプリの接続情報を保存できませんでした: ", "Could not save the connection information: ") + err.Error())
			return
		}
		defer os.Remove(filepath.Join(dataDir(), "resident-address.json"))
	}
	go http.Serve(ln, routes())
	go watcher()

	if isDesktop {
		if err := runTray(bg, files); err != nil {
			fatal(appText("通知領域に登録できませんでした: ", "Could not register in the notification area: ") + err.Error())
		}
		return
	}
	activateViewer(files)

	// The non-Windows server is used for local frontend testing.
	for {
		time.Sleep(time.Second)
		if liveCount.Load() > 0 {
			continue
		}
		if everLive.Load() {
			if time.Since(time.UnixMilli(lastChange.Load())) > 8*time.Second {
				os.Exit(0)
			}
		} else if time.Since(started) > 2*time.Minute {
			os.Exit(0)
		}
	}
}

func launchWindow(url string) {
	if err := openWindow(url); err != nil {
		logf("open viewer: %v", err)
		notify(appText("ウィンドウを開けませんでした: ", "Could not open the window: ") + err.Error())
	}
}

func report(err error, ok string) {
	if err != nil {
		fatal(err.Error())
	}
	notify(ok)
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func activateResident(files []string) bool {
	c := &http.Client{
		Timeout:       350 * time.Millisecond,
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer c.CloseIdleConnections()
	file := filepath.Join(dataDir(), "resident-address.json")
	payload, _ := json.Marshal(files)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(75 * time.Millisecond) {
		data, err := os.ReadFile(file)
		var addr instanceAddress
		if err != nil || json.Unmarshal(data, &addr) != nil || addr.Port <= 0 || addr.Port > 65535 || len(addr.Secret) != 32 {
			continue
		}
		base := "http://127.0.0.1:" + strconv.Itoa(addr.Port)
		req, _ := http.NewRequest(http.MethodPost, base+"/api/activate", bytes.NewReader(payload))
		req.Header.Set("X-Instance", addr.Secret)
		req.Header.Set("Content-Type", "application/json")
		allowForeground(addr.PID)
		r, err := c.Do(req)
		if err != nil {
			continue
		}
		r.Body.Close()
		if r.StatusCode == http.StatusNoContent {
			return true
		}
	}
	return false
}

func handleActivation(activate func([]string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if instanceSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Instance")), []byte(instanceSecret)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var files []string
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&files); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		go activate(files)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------- HTTP ----------

func routes() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, _ := webFS.ReadFile("web/index.html")
		b = bytes.Replace(b, []byte("__SYSTEM_LANGUAGE__"), []byte(systemLanguage()), 1)
		b = bytes.Replace(b, []byte("__UI_LANGUAGE__"), []byte(effectiveLanguage(currentPreferences().Language)), 1)
		b = bytes.Replace(b, []byte("__TOKEN__"), []byte(token), 1)
		b = bytes.Replace(b, []byte("__THEME__"), []byte(currentPreferences().Theme), 1)
		b = bytes.ReplaceAll(b, []byte("__APP_NAME__"), []byte(friendlyName))
		b = bytes.Replace(b, []byte("__APP_VERSION__"), []byte(html.EscapeString(appVersion)), 1)
		number, _ := strconv.ParseUint(r.URL.Query().Get("windowNumber"), 10, 64)
		if number == 0 {
			number = windowNumber.Add(1)
		}
		b = bytes.Replace(b, []byte("__WINDOW_NUMBER__"), []byte(strconv.FormatUint(number, 10)), 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.Handle("/lib/", http.FileServer(http.FS(sub)))
	mux.Handle("/favicon.png", http.FileServer(http.FS(sub)))
	mux.Handle("/locale.js", http.FileServer(http.FS(sub)))
	mux.Handle("/live-worker.js", http.FileServer(http.FS(sub)))
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) {
		resident := instanceSecret != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Instance")), []byte(instanceSecret)) == 1
		writeJSON(w, 200, map[string]any{"app": appID, "resident": resident})
	})
	mux.HandleFunc("/api/activate", handleActivation(activateViewer))
	api := func(p string, h http.HandlerFunc) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			t := r.Header.Get("X-Token")
			if t == "" {
				t = r.URL.Query().Get("t")
			}
			if subtle.ConstantTimeCompare([]byte(t), []byte(token)) != 1 {
				writeJSON(w, 403, map[string]any{"error": "forbidden"})
				return
			}
			h(w, r)
		})
	}
	api("/api/live", handleLive)
	api("/api/doc", handleDoc)
	api("/api/window", handleOpenWindow)
	api("/api/decode", handleDecode)
	api("/api/save", handleSave)
	api("/api/settings", handleSettings)
	api("/api/legacy-viewer-storage", func(w http.ResponseWriter, r *http.Request) {
		if !isDesktop {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		values, err := loadLegacyViewerStorage(dataDir())
		if err != nil {
			logf("legacy viewer storage: %v", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, values)
	})
	api("/api/asset", handleAsset)
	api("/api/pick", handlePick(pickFile))
	api("/api/openext", func(w http.ResponseWriter, r *http.Request) {
		u := r.URL.Query().Get("url")
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https" && pu.Scheme != "mailto") {
			writeJSON(w, 400, map[string]any{"error": "bad url"})
			return
		}
		openExternal(u)
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	api("/api/reveal", func(w http.ResponseWriter, r *http.Request) {
		reveal(r.URL.Query().Get("path"))
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	api("/api/status", func(w http.ResponseWriter, r *http.Request) {
		exe, _ := os.Executable()
		writeJSON(w, 200, map[string]any{"registered": isRegistered(), "exe": exe, "desktop": isDesktop, "packaged": isPackaged()})
	})
	api("/api/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "POST only"})
			return
		}
		if err := register(); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		if err := openWithDialog(); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	api("/api/startup-settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "POST only"})
			return
		}
		if err := openStartupSettings(); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	debugRoutes(api)
	return hostGuard(mux)
}

// Only answer requests addressed to the loopback host (blocks DNS rebinding).
func hostGuard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "forbidden", 403)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Server-sent events: keeps the process alive while a window is open,
// and pushes file-change notices (immune to background-tab throttling).
type liveSubscriber struct {
	events        chan string
	pickerChanged chan struct{}
}

func handleLive(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no stream", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	sub := &liveSubscriber{events: make(chan string, 16), pickerChanged: make(chan struct{}, 1)}
	subsMu.Lock()
	subs[sub] = struct{}{}
	subsMu.Unlock()
	liveCount.Add(1)
	everLive.Store(true)
	defer func() {
		subsMu.Lock()
		delete(subs, sub)
		subsMu.Unlock()
		if liveCount.Add(-1) == 0 {
			lastChange.Store(time.Now().UnixMilli())
		}
	}()
	io.WriteString(w, "retry: 1000\n\n")
	sendPickerState := func() {
		state, _ := json.Marshal(pickerStatus(pickerActive.Load()))
		fmt.Fprintf(w, "data: %s\n\n", state)
		fl.Flush()
	}
	sendPickerState()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case m := <-sub.events:
			fmt.Fprintf(w, "data: %s\n\n", m)
			fl.Flush()
		case <-sub.pickerChanged:
			sendPickerState()
		case <-tick.C:
			io.WriteString(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func broadcast(v any) {
	b, _ := json.Marshal(v)
	subsMu.Lock()
	defer subsMu.Unlock()
	for sub := range subs {
		select {
		case sub.events <- string(b):
		default:
		}
	}
}

func watcher() {
	for {
		time.Sleep(700 * time.Millisecond)
		watchMu.Lock()
		paths := make(map[string]int64, len(watched))
		for p, m := range watched {
			paths[p] = m
		}
		watchMu.Unlock()
		for p, old := range paths {
			saveMu.Lock()
			st, err := os.Stat(p)
			if err != nil {
				saveMu.Unlock()
				continue
			}
			m := st.ModTime().UnixMilli()
			watchMu.Lock()
			changed := watched[p] == old && old != m
			if changed {
				watched[p] = m
			}
			watchMu.Unlock()
			if changed {
				broadcast(map[string]any{"type": "changed", "path": p, "mtime": m})
			}
			saveMu.Unlock()
		}
	}
}

func watch(p string, m int64) {
	watchMu.Lock()
	if _, exists := watched[p]; !exists {
		watched[p] = m
	}
	watchMu.Unlock()
}

// resolve turns (path) or (base doc, relative ref) into an absolute file path.
func resolve(q url.Values) (string, error) {
	if p := q.Get("path"); p != "" {
		return filepath.Abs(p)
	}
	base, rel := q.Get("base"), q.Get("rel")
	if rel == "" {
		return "", errors.New(appText("パスがありません", "No file path was supplied."))
	}
	if i := strings.IndexAny(rel, "?#"); i >= 0 {
		rel = rel[:i]
	}
	if u, err := url.PathUnescape(rel); err == nil {
		rel = u
	}
	rel = strings.TrimPrefix(rel, "file:///")
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return filepath.Clean(rel), nil
	}
	if base == "" {
		return "", errors.New(appText("基準ファイルがありません", "No source file was supplied."))
	}
	return filepath.Abs(filepath.Join(filepath.Dir(base), filepath.FromSlash(rel)))
}

func handleDoc(w http.ResponseWriter, r *http.Request) {
	p, err := resolve(r.URL.Query())
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	p = canonicalViewerPath(p)
	st, err := os.Stat(p)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": appText("ファイルが見つかりません: ", "File not found: ") + p})
		return
	}
	if st.IsDir() || st.Size() > maxRead {
		writeJSON(w, 400, map[string]any{"error": appText("開けないファイルです: ", "Could not open file: ") + p})
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	text, format, err := decodeText(b)
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": err.Error()})
		return
	}
	m := st.ModTime().UnixMilli()
	watch(p, m)
	var intent *viewerIntent
	if r.URL.Query().Get("initial") == "1" {
		intent = takeViewerIntent(p)
	}
	writeJSON(w, 200, struct {
		fileFormat
		Path   string        `json:"path"`
		Name   string        `json:"name"`
		Text   string        `json:"text"`
		Mtime  int64         `json:"mtime"`
		Intent *viewerIntent `json:"intent,omitempty"`
	}{format, p, filepath.Base(p), text, m, intent})
}

func handleDecode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "POST only"})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRead))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": appText("ファイルを読み込めませんでした", "Could not read the file.")})
		return
	}
	text, format, err := decodeText(data)
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, struct {
		fileFormat
		Text string `json:"text"`
	}{format, text})
}

func handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "POST only"})
		return
	}
	var in struct {
		fileFormat
		Path    string `json:"path"`
		Text    string `json:"text"`
		Mtime   int64  `json:"mtime"`
		Client  string `json:"client"`
		NewPath bool   `json:"newPath"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxRead)).Decode(&in); err != nil || in.Path == "" {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	p, err := filepath.Abs(in.Path)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	p = canonicalViewerPath(p)
	if isDesktop && in.NewPath {
		viewerMu.Lock()
		defer viewerMu.Unlock()
		title := fileWindowTitle(p)
		if viewerExists(title) || time.Now().Before(openingFiles[strings.ToLower(title)]) {
			writeJSON(w, http.StatusLocked, map[string]any{"error": appText("保存先のファイルは別のウィンドウで開いています", "The destination file is open in another window.")})
			return
		}
	}
	saveMu.Lock()
	defer saveMu.Unlock()
	format := in.fileFormat
	st, statErr := os.Stat(p)
	if statErr == nil {
		if in.Mtime != 0 && st.ModTime().UnixMilli() != in.Mtime {
			writeJSON(w, 409, map[string]any{"error": appText("ディスク上で変更されています", "The file has changed on disk."), "mtime": st.ModTime().UnixMilli()})
			return
		}
		if !st.Mode().IsRegular() || st.Size() > maxRead {
			writeJSON(w, 400, map[string]any{"error": appText("上書きできないファイルです", "This file cannot be overwritten.")})
			return
		}
		old, err := os.ReadFile(p)
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		_, format, err = decodeText(old)
		if err != nil {
			writeJSON(w, 422, map[string]any{"error": err.Error()})
			return
		}
		// The editor tracks the format across saves even if every newline or
		// distinguishing ASCII character was removed in the previous edit.
		if in.Mtime != 0 {
			if format.Encoding == in.Encoding {
				format.CRLF = format.CRLF || in.CRLF
			} else if format.Encoding == encUTF8 && !format.BOM &&
				(in.Encoding == encUTF16LE || in.Encoding == encUTF16BE || in.Encoding == encCP932) {
				format = in.fileFormat
			}
		}
	} else if !os.IsNotExist(statErr) {
		writeJSON(w, 500, map[string]any{"error": statErr.Error()})
		return
	} else if in.Mtime != 0 {
		writeJSON(w, 409, map[string]any{"error": appText("ディスク上にファイルがありません", "The file no longer exists on disk.")})
		return
	} else {
		st = nil
	}
	data, format := encodeText(in.Text, format)
	saved, err := saveFile(p, data, st)
	if errors.Is(err, errSaveChanged) || errors.Is(err, fs.ErrExist) {
		writeJSON(w, 409, map[string]any{"error": appText("ディスク上で変更されています", "The file has changed on disk.")})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	m := saved.ModTime().UnixMilli()
	if isDesktop && in.NewPath {
		rememberOpening(fileWindowTitle(p))
	}
	watchMu.Lock()
	watched[p] = m
	watchMu.Unlock()
	broadcast(map[string]any{"type": "changed", "path": p, "mtime": m, "client": in.Client})
	writeJSON(w, 200, struct {
		fileFormat
		Path  string `json:"path"`
		Name  string `json:"name"`
		Mtime int64  `json:"mtime"`
	}{format, p, filepath.Base(p), m})
}

func handleAsset(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	q.Set("rel", q.Get("src"))
	q.Set("base", q.Get("doc"))
	q.Del("path")
	p, err := resolve(q)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(p))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeFile(w, r, p)
}
