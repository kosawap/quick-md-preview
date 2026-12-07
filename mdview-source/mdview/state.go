package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

type preferences struct {
	Space        bool   `json:"space"`
	PeekShortcut string `json:"peekShortcut"`
	ModeShortcut string `json:"modeShortcut"`
	Theme        string `json:"theme"`
	OpenMode     string `json:"openMode"`
	Language     string `json:"language"`
}

var (
	prefsMu sync.RWMutex
	prefs   preferences
)

func loadPreferences() (preferences, error) {
	defaults := preferences{Theme: "dark", OpenMode: "preview", Language: "system", PeekShortcut: defaultPeekShortcut, ModeShortcut: defaultModeShortcut}
	data, err := os.ReadFile(filepath.Join(dataDir(), "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		defaults.Space = previousSpaceSetting()
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	loaded := defaults
	if err := json.Unmarshal(data, &loaded); err != nil {
		defaults.Space = previousSpaceSetting()
		return defaults, err
	}
	if !validTheme(loaded.Theme) {
		loaded.Theme = defaults.Theme
	}
	if !validMode(loaded.OpenMode) {
		loaded.OpenMode = defaults.OpenMode
	}
	if !validLanguage(loaded.Language) {
		loaded.Language = defaults.Language
	}
	if !validShortcut(loaded.PeekShortcut, true) {
		loaded.PeekShortcut = defaults.PeekShortcut
	}
	if !validShortcut(loaded.ModeShortcut, false) {
		loaded.ModeShortcut = defaults.ModeShortcut
	}
	return loaded, nil
}

func validTheme(theme string) bool {
	return theme == "dark" || theme == "light" || theme == "system"
}

func validMode(mode string) bool {
	return mode == "preview" || mode == "split" || mode == "edit"
}

func currentPreferences() preferences {
	prefsMu.RLock()
	defer prefsMu.RUnlock()
	return prefs
}

func handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, currentPreferences())
		return
	case http.MethodPost:
	default:
		writeJSON(w, 405, map[string]string{"error": "GET or POST only"})
		return
	}
	var changes struct {
		Space        *bool   `json:"space"`
		PeekShortcut *string `json:"peekShortcut"`
		ModeShortcut *string `json:"modeShortcut"`
		Theme        *string `json:"theme"`
		OpenMode     *string `json:"openMode"`
		Language     *string `json:"language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&changes); err != nil ||
		(changes.Theme != nil && !validTheme(*changes.Theme)) ||
		(changes.OpenMode != nil && !validMode(*changes.OpenMode)) ||
		(changes.Language != nil && !validLanguage(*changes.Language)) {
		writeJSON(w, 400, map[string]string{"error": appText("設定値を入力し直してください", "Enter a valid setting and try again.")})
		return
	}
	if (changes.PeekShortcut != nil && !validShortcut(*changes.PeekShortcut, true)) ||
		(changes.ModeShortcut != nil && !validShortcut(*changes.ModeShortcut, false)) {
		writeJSON(w, 400, map[string]string{"error": appText("このキーは割り当てられません。別の組み合わせを押してください。", "That shortcut is unavailable. Press a different key combination.")})
		return
	}
	if (changes.Space != nil || changes.PeekShortcut != nil) && !isDesktop {
		writeJSON(w, 400, map[string]string{"error": appText("Windows で使える設定です", "This setting is available on Windows.")})
		return
	}
	prefsMu.Lock()
	defer prefsMu.Unlock()
	next := prefs
	if changes.Space != nil {
		next.Space = *changes.Space
	}
	if changes.PeekShortcut != nil {
		next.PeekShortcut = *changes.PeekShortcut
	}
	if changes.ModeShortcut != nil {
		next.ModeShortcut = *changes.ModeShortcut
	}
	if changes.Theme != nil {
		next.Theme = *changes.Theme
	}
	if changes.OpenMode != nil {
		next.OpenMode = *changes.OpenMode
	}
	if changes.Language != nil {
		next.Language = *changes.Language
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = writeStateFile("settings.json", data)
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": textFor(prefs.Language, "設定を保存できませんでした: ", "Could not save settings: ") + err.Error()})
		return
	}
	peekChanged := prefs.Space != next.Space || prefs.PeekShortcut != next.PeekShortcut
	prefs = next
	if peekChanged {
		updateSpaceHook()
	}
	if changes.Space != nil && !next.Space {
		if err := clearLegacySpaceStartup(); err != nil {
			logf("remove legacy Space startup: %v", err)
		}
	}
	broadcast(map[string]any{"type": "settings", "settings": next})
	writeJSON(w, 200, next)
}

func writeStateFile(name string, data []byte) error {
	dir := dataDir()
	file, err := os.CreateTemp(dir, ".mdview-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceStateFile(file.Name(), filepath.Join(dir, name))
}
