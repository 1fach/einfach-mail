package mail

import (
	"strings"
	"unicode/utf8"
)

// MaxDisplayNameRunes bounds a sanitized display name.
const MaxDisplayNameRunes = 256

// SanitizeDisplayName cleans a display name that a server echoed, which is
// untrusted. It never rejects a name and the result may be empty. Control, line
// and paragraph separator, and bidirectional characters and invalid UTF-8
// become spaces, spaces collapse and are trimmed, and the result is cut to
// MaxDisplayNameRunes runes. Sanitizing twice changes nothing more.
func SanitizeDisplayName(raw string) string {
	spaced := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || isForbiddenTextRune(r) {
			return ' '
		}
		return r
	}, raw)
	name := strings.Join(strings.Fields(spaced), " ")
	if utf8.RuneCountInString(name) > MaxDisplayNameRunes {
		name = string([]rune(name)[:MaxDisplayNameRunes])
	}
	return strings.TrimSpace(name)
}
