package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

var errSaveChanged = errors.New("the file changed before it could be saved")

func saveFile(path string, data []byte, original fs.FileInfo) (fs.FileInfo, error) {
	target := path
	if original != nil {
		if original.Mode().Perm()&0o222 == 0 {
			return nil, &os.PathError{Op: "save", Path: path, Err: fs.ErrPermission}
		}
		var err error
		target, err = filepath.EvalSymlinks(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errSaveChanged
		}
		if err != nil {
			return nil, err
		}
	}

	temp, err := os.CreateTemp(filepath.Dir(target), ".mdview-save-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return nil, err
	}
	if original != nil {
		if err := temp.Chmod(original.Mode().Perm()); err != nil {
			return nil, err
		}
	}
	if err := temp.Sync(); err != nil {
		return nil, err
	}
	saved, err := temp.Stat()
	if err != nil {
		return nil, err
	}
	if err := temp.Close(); err != nil {
		return nil, err
	}

	if original != nil {
		current, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errSaveChanged
		}
		if err != nil {
			return nil, err
		}
		if !os.SameFile(original, current) || current.Size() != original.Size() ||
			!current.ModTime().Equal(original.ModTime()) || current.Mode() != original.Mode() {
			return nil, errSaveChanged
		}
	}
	if err := commitSave(temp.Name(), target, original != nil); err != nil {
		return nil, err
	}
	return saved, nil
}
