package mail

import (
	"fmt"
	"strings"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

const MaxPreviewChars = 256

// Preview is a message body's opening, normalized for a list row. It holds 1 to
// MaxPreviewChars characters, words separated by single spaces, with no space
// at either end and no control, bidirectional control, or invisible padding
// characters.
type Preview struct{ text string }

// PreviewFromUntrusted normalizes untrusted provider or cached text. Runs of
// control characters, line and paragraph separators, and whitespace become one
// space. Bidirectional controls and invisible padding are dropped. It stops at
// MaxPreviewChars and reports false when nothing printable remains. A preview's
// own text normalizes to an equal preview.
func PreviewFromUntrusted(text string) (Preview, bool) {
	var normalized strings.Builder
	length := 0
	pendingSpace := false
	for _, character := range text {
		switch classifyPreviewCharacter(character) {
		case previewDropped:
		case previewSpace:
			pendingSpace = length > 0
		case previewKept:
			needed := 1
			if pendingSpace {
				needed = 2
			}
			if length+needed > MaxPreviewChars {
				return previewOf(normalized.String())
			}
			if pendingSpace {
				normalized.WriteByte(' ')
				pendingSpace = false
			}
			normalized.WriteRune(character)
			length += needed
		}
	}
	return previewOf(normalized.String())
}

func previewOf(text string) (Preview, bool) {
	if text == "" {
		return Preview{}, false
	}
	return Preview{text: text}, true
}

func (p Preview) Value() string { return p.text }

func (Preview) String() string { return "Preview(" + shared.Redacted + ")" }

func (p Preview) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

type previewCharacterClass int

const (
	previewKept previewCharacterClass = iota
	previewSpace
	previewDropped
)

func classifyPreviewCharacter(character rune) previewCharacterClass {
	switch {
	case isBidirectionalControl(character), isInvisiblePadding(character):
		return previewDropped
	case unicode.IsControl(character), unicode.Is(unicode.White_Space, character):
		// White_Space includes the line and paragraph separators U+2028 and U+2029.
		return previewSpace
	default:
		return previewKept
	}
}

// isBidirectionalControl reports characters that could reorder the visible text of a row.
func isBidirectionalControl(character rune) bool {
	return character == '\u061C' ||
		(character >= '\u200E' && character <= '\u200F') ||
		(character >= '\u202A' && character <= '\u202E') ||
		(character >= '\u2066' && character <= '\u2069')
}

// isInvisiblePadding reports invisible characters that marketing mail adds to a preheader.
func isInvisiblePadding(character rune) bool {
	switch character {
	case '\u00AD', '\u034F', '\u200B', '\u200C', '\u2060', '\uFEFF':
		return true
	default:
		return false
	}
}
