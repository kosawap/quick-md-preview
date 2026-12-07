//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var pReplaceFile = kernel32.NewProc("ReplaceFileW")

func savePathPointer(path string) (*uint16, error) {
	if !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) {
		if strings.HasPrefix(path, `\\`) {
			path = `\\?\UNC\` + path[2:]
		} else {
			path = `\\?\` + path
		}
	}
	return syscall.UTF16PtrFromString(path)
}

func commitSave(temp, target string, replace bool) error {
	from, err := savePathPointer(temp)
	if err != nil {
		return err
	}
	to, err := savePathPointer(target)
	if err != nil {
		return err
	}
	if !replace {
		return syscall.MoveFile(from, to)
	}

	// Keep the original recoverable even if ReplaceFileW moves it and then fails.
	backupDir, err := os.MkdirTemp(filepath.Dir(target), ".mdview-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(backupDir)
	backup := filepath.Join(backupDir, filepath.Base(target))
	backupName, err := savePathPointer(backup)
	if err != nil {
		return err
	}
	ok, _, replaceErr := pReplaceFile.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)),
		uintptr(unsafe.Pointer(backupName)), 0, 0, 0)
	if ok != 0 {
		if err := os.Remove(backup); err != nil {
			logf("remove save backup %q: %v", backup, err)
		}
		return nil
	}
	if _, err := os.Stat(backup); err == nil {
		if restoreErr := syscall.MoveFile(backupName, to); restoreErr != nil {
			return fmt.Errorf("%s %s: %w", appText("保存前のファイルは次の場所にあります:", "The previous file is available at:"), backup, errors.Join(replaceErr, restoreErr))
		}
	}
	return &os.PathError{Op: "replace", Path: target, Err: replaceErr}
}
