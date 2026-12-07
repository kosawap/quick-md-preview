package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	encUTF8    = "utf8"
	encUTF16LE = "utf16le"
	encUTF16BE = "utf16be"
	encCP932   = "cp932"
)

type fileFormat struct {
	Encoding string `json:"enc"`
	BOM      bool   `json:"bom"`
	CRLF     bool   `json:"crlf"`
}

var (
	bomUTF8    = []byte{0xEF, 0xBB, 0xBF}
	bomUTF16LE = []byte{0xFF, 0xFE}
	bomUTF16BE = []byte{0xFE, 0xFF}
)

func decodeText(data []byte) (string, fileFormat, error) {
	f := fileFormat{Encoding: encUTF8}
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE, 0x00, 0x00}),
		bytes.HasPrefix(data, []byte{0x00, 0x00, 0xFE, 0xFF}):
		return "", f, errors.New(appText("UTF-32 形式のファイルは開けません", "UTF-32 files are unsupported."))
	case bytes.HasPrefix(data, bomUTF8):
		f.BOM = true
		data = data[len(bomUTF8):]
	case bytes.HasPrefix(data, bomUTF16LE):
		f.Encoding, f.BOM = encUTF16LE, true
		data = data[len(bomUTF16LE):]
	case bytes.HasPrefix(data, bomUTF16BE):
		f.Encoding, f.BOM = encUTF16BE, true
		data = data[len(bomUTF16BE):]
	default:
		if guessed := guessUTF16(data); guessed != "" {
			f.Encoding = guessed
		}
	}

	var text string
	switch f.Encoding {
	case encUTF16LE, encUTF16BE:
		var err error
		text, err = decodeUTF16(data, utf16Order(f.Encoding))
		if err != nil {
			if f.BOM {
				return "", f, err
			}
			text, f.Encoding = decodeUTF8OrLegacy(data, false)
		}
	default:
		text, f.Encoding = decodeUTF8OrLegacy(data, f.BOM)
	}
	f.CRLF = strings.Contains(text, "\r\n")
	return text, f, nil
}

func decodeUTF8OrLegacy(data []byte, bom bool) (string, string) {
	if utf8.Valid(data) {
		return string(data), encUTF8
	}
	if !bom {
		if s, ok := decodeLegacy(data); ok {
			return s, encCP932
		}
	}
	return strings.ToValidUTF8(string(data), "�"), encUTF8
}

// BOM-less UTF-16 can be identified when ASCII Markdown has zero high bytes
// consistently on one side. Text without such a signal follows UTF-8/CP932.
func guessUTF16(data []byte) string {
	if len(data) < 4 || len(data)%2 != 0 || bytes.IndexByte(data, 0) < 0 {
		return ""
	}
	isASCII := func(c byte) bool { return c >= 0x20 && c <= 0x7e || c == '\r' || c == '\n' || c == '\t' }
	var little, big int
	for i := 0; i < len(data); i += 2 {
		a, b := data[i], data[i+1]
		if b == 0 && isASCII(a) {
			little++
		}
		if a == 0 && isASCII(b) {
			big++
		}
	}
	switch {
	case little >= 2 && little > 4*big:
		return encUTF16LE
	case big >= 2 && big > 4*little:
		return encUTF16BE
	default:
		return ""
	}
}

func utf16Order(enc string) binary.ByteOrder {
	if enc == encUTF16BE {
		return binary.BigEndian
	}
	return binary.LittleEndian
}

func decodeUTF16(data []byte, order binary.ByteOrder) (string, error) {
	if len(data)%2 != 0 {
		return "", errors.New(appText("UTF-16 のデータが途中で切れています", "The UTF-16 text ends mid-character."))
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}
	for i := 0; i < len(units); i++ {
		unit := units[i]
		if 0xd800 <= unit && unit <= 0xdbff {
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return "", errors.New(appText("UTF-16 に不正な文字が含まれています", "The file contains invalid UTF-16 text."))
			}
			i++
		} else if 0xdc00 <= unit && unit <= 0xdfff {
			return "", errors.New(appText("UTF-16 に不正な文字が含まれています", "The file contains invalid UTF-16 text."))
		}
	}
	return string(utf16.Decode(units)), nil
}

func encodeText(text string, f fileFormat) ([]byte, fileFormat) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if f.CRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	switch f.Encoding {
	case encUTF16LE, encUTF16BE:
		order := utf16Order(f.Encoding)
		units := utf16.Encode([]rune(text))
		offset := 0
		if f.BOM {
			offset = 2
		}
		out := make([]byte, offset+2*len(units))
		if f.BOM {
			order.PutUint16(out, 0xFEFF)
		}
		for i, unit := range units {
			order.PutUint16(out[offset+2*i:], unit)
		}
		return out, f
	case encCP932:
		if data, ok := encodeLegacy(text); ok {
			return data, f
		}
		f.BOM = false
	}
	f.Encoding = encUTF8
	if f.BOM {
		return append(append([]byte{}, bomUTF8...), text...), f
	}
	return []byte(text), f
}
