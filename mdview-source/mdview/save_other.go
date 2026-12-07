//go:build !windows

package main

import "os"

func commitSave(temp, target string, replace bool) error {
	if replace {
		return os.Rename(temp, target)
	}
	return os.Link(temp, target)
}
