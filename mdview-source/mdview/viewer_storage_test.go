package main

import (
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
)

func TestReadLegacyViewerStorage(t *testing.T) {
	profile := t.TempDir()
	if values, err := loadLegacyViewerStorage(profile); err != nil || len(values) != 0 {
		t.Fatalf("missing legacy profile = %v, %v", values, err)
	}
	db, err := leveldb.OpenFile(filepath.Join(profile, "browser", "Default", "Local Storage", "leveldb"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const draft = `{"name":"無題","text":"# 未保存 👀","dirty":true}`
	encodedDraft := []byte{0}
	for _, ch := range utf16.Encode([]rune(draft)) {
		encodedDraft = binary.LittleEndian.AppendUint16(encodedDraft, ch)
	}
	entries := map[string][]byte{
		"_http://127.0.0.1:47821\x00\x01mddark.settings":      []byte("\x01{\"fs\":19}"),
		"_http://127.0.0.1:57821\x00\x01mddark.settings":      []byte("\x01{\"fs\":12}"),
		"_http://127.0.0.1:57821\x00\x01mddark.draft.abc":     encodedDraft,
		"_http://127.0.0.1:47821\x00\x01mddark.draft.invalid": []byte("\x01{"),
		"_http://127.0.0.1:47821\x00\x01unrelated":            []byte("\x01true"),
		"_https://example.com\x00\x01mddark.draft.xyz":        []byte("\x01{}"),
	}
	for key, value := range entries {
		if err := db.Put([]byte(key), value, nil); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	values, err := loadLegacyViewerStorage(profile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"mddark.settings": `{"fs":19}`, "mddark.draft.abc": draft}
	if !reflect.DeepEqual(values, want) {
		gotJSON, _ := json.Marshal(values)
		t.Fatalf("unexpected legacy storage: %s", gotJSON)
	}
}
