package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
	"github.com/syndtr/goleveldb/leveldb/util"
)

// The old Edge/Chrome app profile and WebView2 have separate local storage.
// Read only this app's settings and recovery drafts from the old profile.
func loadLegacyViewerStorage(profile string) (map[string]string, error) {
	path := filepath.Join(profile, "browser", "Default", "Local Storage", "leveldb")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	db, err := leveldb.OpenFile(path, &opt.Options{ReadOnly: true, ErrorIfMissing: true})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	const prefix = "_http://127.0.0.1:"
	values := map[string]string{}
	it := db.NewIterator(util.BytesPrefix([]byte(prefix)), nil)
	defer it.Release()
	for it.Next() {
		port, key, ok := bytes.Cut(it.Key()[len(prefix):], []byte{0})
		if !ok {
			continue
		}
		number, err := strconv.Atoi(string(port))
		if err != nil || number <= 0 || number > 65535 {
			continue
		}
		name := decodeStorageString(key)
		if name != "mddark.settings" && name != "mddark.scratch" && !strings.HasPrefix(name, "mddark.draft.") {
			continue
		}
		if value := decodeStorageString(it.Value()); json.Valid([]byte(value)) {
			if _, exists := values[name]; !exists || number == prefPort {
				values[name] = value
			}
		}
	}
	return values, it.Error()
}

func decodeStorageString(encoded []byte) string {
	if len(encoded) == 0 {
		return ""
	}
	switch encoded[0] {
	case 0: // UTF-16LE
		if len(encoded)%2 == 0 {
			return ""
		}
		units := make([]uint16, len(encoded)/2)
		for index := range units {
			units[index] = binary.LittleEndian.Uint16(encoded[1+2*index:])
		}
		return string(utf16.Decode(units))
	case 1: // Latin-1
		runes := make([]rune, len(encoded)-1)
		for i, b := range encoded[1:] {
			runes[i] = rune(b)
		}
		return string(runes)
	}
	return ""
}
