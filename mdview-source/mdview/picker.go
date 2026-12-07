package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
)

type pickRequest struct {
	Save        bool   `json:"save"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	WindowTitle string `json:"windowTitle"`
}

var (
	pickerMu             sync.Mutex
	pickerActive         atomic.Bool
	errPickerUnsupported = errors.New("file picker requires Windows")
)

func pickerStatus(active bool) map[string]any {
	return map[string]any{"type": "file-picker", "active": active}
}

func setPickerActive(active bool) {
	pickerActive.Store(active)
	subsMu.Lock()
	defer subsMu.Unlock()
	for sub := range subs {
		select {
		case sub.pickerChanged <- struct{}{}:
		default:
		}
	}
}

func handlePick(pick func(pickRequest) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
			return
		}
		var req pickRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": appText("ファイルの選択情報が正しくありません", "Invalid file selection request.")})
			return
		}
		if !pickerMu.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": appText("ファイルの選択画面が開いています", "A file selection dialog is already open.")})
			return
		}
		path, err := func() (string, error) {
			defer pickerMu.Unlock()
			setPickerActive(true)
			defer setPickerActive(false)
			return pick(req)
		}()
		if errors.Is(err, errPickerUnsupported) {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": appText("Windows で使える機能です", "The native file picker is available on Windows.")})
			return
		}
		if err != nil {
			logf("file picker failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"path": path})
	}
}
