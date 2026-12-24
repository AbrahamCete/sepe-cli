package sepe

import (
	"strings"
	"unicode/utf8"
)

// cp1252Table maps bytes 0x80..0x9F to Unicode code points. Undefined positions keep
// their C1 code point so they can be detected and stripped as control characters.
var cp1252Table = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

// DecodeText converts a SEPE CSV payload to UTF-8.
//
// SEPE's server declares `text/csv;charset=UTF-8` while the bytes are actually Latin-1
// (ISO-8859-1) with occasional Windows-1252 positions in the 0x80..0x9F range. Valid
// UTF-8 payloads are returned as-is; anything else is decoded with the Windows-1252
// mapping, which is identical to Latin-1 outside 0x80..0x9F. A leading UTF-8 BOM is
// removed. Invalid UTF-8 never survives decoding because every byte maps to a rune.
func DecodeText(data []byte) string {
	data = stripUTF8BOM(data)
	return decodeLine(data, utf8.Valid(data))
}

// decodeLine decodes a fragment of a payload whose encoding was already detected on the
// whole body.
func decodeLine(data []byte, isUTF8 bool) string {
	if isUTF8 {
		return string(data)
	}
	var b strings.Builder
	b.Grow(len(data) + len(data)/8)
	for _, c := range data {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xA0:
			b.WriteRune(cp1252Table[c-0x80])
		default:
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

func stripUTF8BOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	return data
}
