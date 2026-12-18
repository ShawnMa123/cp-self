package clipboard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
)

// EncodeUTF16Null converts a UTF-8 Go string into a NUL-terminated UTF-16LE byte slice
// suitable for Windows CF_UNICODETEXT.
func EncodeUTF16Null(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, (len(u16)+1)*2)
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], v)
	}
	// Last 2 bytes remain 0x0000 (NUL terminator).
	return out
}

// DecodeUTF16Null converts a Windows CF_UNICODETEXT UTF-16LE buffer into a UTF-8 Go string,
// stopping at the first NUL code unit.
func DecodeUTF16Null(raw []byte) string {
	n := len(raw) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	return string(utf16.Decode(u16))
}

// ParseHDROP extracts file paths from a raw Windows DROPFILES (CF_HDROP) byte buffer.
func ParseHDROP(raw []byte) ([]string, error) {
	if len(raw) < 20 {
		return nil, fmt.Errorf("hdrop buffer too small: %d bytes", len(raw))
	}
	pFiles := binary.LittleEndian.Uint32(raw[0:4])
	fWide := binary.LittleEndian.Uint32(raw[16:20])
	if int(pFiles) < 20 || int(pFiles) >= len(raw) {
		return nil, fmt.Errorf("invalid hdrop pFiles offset: %d", pFiles)
	}

	payload := raw[pFiles:]
	var paths []string

	if fWide != 0 {
		// Double-NUL terminated UTF-16LE strings.
		n := len(payload) / 2
		i := 0
		for i < n {
			start := i
			for i < n && binary.LittleEndian.Uint16(payload[i*2:i*2+2]) != 0 {
				i++
			}
			if i == start {
				break // Double NUL reached.
			}
			u16 := make([]uint16, i-start)
			for j := start; j < i; j++ {
				u16[j-start] = binary.LittleEndian.Uint16(payload[j*2 : j*2+2])
			}
			paths = append(paths, string(utf16.Decode(u16)))
			i++ // skip NUL terminator
		}
	} else {
		// Double-NUL terminated single-byte strings.
		i := 0
		for i < len(payload) {
			start := i
			for i < len(payload) && payload[i] != 0 {
				i++
			}
			if i == start {
				break
			}
			paths = append(paths, string(payload[start:i]))
			i++
		}
	}

	if len(paths) == 0 {
		return nil, errors.New("hdrop contains no file paths")
	}
	return paths, nil
}

// BuildHDROP constructs a Unicode DROPFILES (CF_HDROP) buffer from file paths.
func BuildHDROP(paths []string) []byte {
	var body []byte
	for _, p := range paths {
		body = append(body, EncodeUTF16Null(p)...)
	}
	body = append(body, 0, 0) // final double NUL

	out := make([]byte, 20+len(body))
	binary.LittleEndian.PutUint32(out[0:4], 20)  // pFiles
	binary.LittleEndian.PutUint32(out[16:20], 1) // fWide = TRUE
	copy(out[20:], body)
	return out
}
