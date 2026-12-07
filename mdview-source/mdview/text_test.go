package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestUTF16RoundTrip(t *testing.T) {
	const text = "# 日本😀\r\n"
	units := []uint16{0x0023, 0x0020, 0x65e5, 0x672c, 0xd83d, 0xde00, 0x000d, 0x000a}
	for _, tc := range []struct {
		encoding string
		order    binary.ByteOrder
	}{
		{encUTF16LE, binary.LittleEndian},
		{encUTF16BE, binary.BigEndian},
	} {
		for _, bom := range []bool{true, false} {
			name := tc.encoding + "-no-bom"
			input := units
			if bom {
				name = tc.encoding + "-bom"
				input = append([]uint16{0xfeff}, units...)
			}
			t.Run(name, func(t *testing.T) {
				data := make([]byte, 2*len(input))
				for i, unit := range input {
					tc.order.PutUint16(data[2*i:], unit)
				}
				decoded, format, err := decodeText(data)
				wantFormat := fileFormat{Encoding: tc.encoding, BOM: bom, CRLF: true}
				if err != nil || decoded != text || format != wantFormat {
					t.Fatalf("decoded %q with %+v, error %v", decoded, format, err)
				}
				saved, _ := encodeText("# 日本😀\n", format)
				if !bytes.Equal(saved, data) {
					t.Fatalf("saved %x, want %x", saved, data)
				}
			})
		}
	}
}

func TestMalformedUTF16IsRejected(t *testing.T) {
	for _, data := range [][]byte{
		{0xff, 0xfe, 0x61},
		{0xff, 0xfe, 0x00, 0xd8},
		{0xfe, 0xff, 0xdc, 0x00},
	} {
		if _, _, err := decodeText(data); err == nil {
			t.Fatalf("malformed UTF-16 %x was accepted", data)
		}
	}
}

func TestUTF32BOMIsRejected(t *testing.T) {
	for _, data := range [][]byte{
		{0xff, 0xfe, 0x00, 0x00, 0x23, 0x00, 0x00, 0x00},
		{0x00, 0x00, 0xfe, 0xff, 0x00, 0x00, 0x00, 0x23},
	} {
		if _, _, err := decodeText(data); err == nil {
			t.Fatalf("UTF-32 %x was accepted", data)
		}
	}
}
