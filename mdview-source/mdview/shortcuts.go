package main

import "strings"

const (
	defaultPeekShortcut = "Space"
	defaultModeShortcut = "Ctrl+Shift+V"
	shortcutCtrl        = 1
	shortcutShift       = 2
	shortcutAlt         = 4
)

func shortcutParts(value string) (string, int) {
	if key, ok := strings.CutPrefix(value, "Ctrl+Shift+"); ok {
		return key, shortcutCtrl | shortcutShift
	}
	if key, ok := strings.CutPrefix(value, "Ctrl+Alt+"); ok {
		return key, shortcutCtrl | shortcutAlt
	}
	return value, 0
}

func validShortcut(value string, peek bool) bool {
	key, modifiers := shortcutParts(value)
	if modifiers == 0 {
		return key == "F8" || (peek && (key == "Space" || key == "F9"))
	}
	if len(key) != 1 || key[0] < 'A' || key[0] > 'Z' {
		return false
	}
	if peek {
		// Explorer uses Ctrl+Shift+E and Ctrl+Shift+N for navigation and New folder.
		return value != "Ctrl+Shift+E" && value != "Ctrl+Shift+N"
	}
	// Keep the app's document commands and Edge/Chrome shortcuts available.
	if strings.Contains("NOS", key) {
		return false
	}
	return modifiers != shortcutCtrl|shortcutShift || !strings.Contains("ABCDEGIJKLMPRTUWY", key)
}
