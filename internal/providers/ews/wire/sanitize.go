package wire

import (
	"bytes"
	"regexp"
	"strconv"
	"unicode/utf8"
)

var charReference = regexp.MustCompile(`&#(?:[xX]([0-9A-Fa-f]{1,8})|([0-9]{1,10}));`)

// Sanitize removes what XML 1.0 forbids but Exchange emits in mailbox data:
// character references to illegal code points (&#x0;, &#0;, &#x1F;, ...),
// raw illegal control characters, and invalid UTF-8. Legal content is
// returned unchanged. It runs before encoding/xml decoding.
func Sanitize(data []byte) []byte {
	if !needsSanitizing(data) {
		return data
	}
	cleaned := charReference.ReplaceAllFunc(data, func(ref []byte) []byte {
		if isLegalReference(ref) {
			return ref
		}
		return nil
	})
	return bytes.Map(func(r rune) rune {
		if !isXMLChar(r) {
			return -1
		}
		return r
	}, bytes.ToValidUTF8(cleaned, nil))
}

func needsSanitizing(data []byte) bool {
	if !utf8.Valid(data) || bytes.Contains(data, []byte("&#")) {
		return true
	}
	return bytes.ContainsFunc(data, func(r rune) bool { return !isXMLChar(r) })
}

func isLegalReference(ref []byte) bool {
	m := charReference.FindSubmatch(ref)
	digits, base := m[2], 10
	if len(m[1]) > 0 {
		digits, base = m[1], 16
	}
	code, err := strconv.ParseUint(string(digits), base, 32)
	return err == nil && isXMLChar(rune(code))
}

// isXMLChar reports the XML 1.0 Char production.
func isXMLChar(r rune) bool {
	switch {
	case r == 0x9 || r == 0xA || r == 0xD:
		return true
	case r >= 0x20 && r <= 0xD7FF:
		return true
	case r >= 0xE000 && r <= 0xFFFD:
		return true
	default:
		return r >= 0x10000 && r <= 0x10FFFF
	}
}
