package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxSearchQueryRunes is counted after whitespace is normalized.
const MaxSearchQueryRunes = 128

var (
	ErrSearchQueryEmpty   = errors.New("search text is empty")
	ErrSearchQueryInvalid = errors.New("search text contains characters that cannot be used")
	ErrSearchQueryTooLong = errors.New("search text is too long")
)

// SearchQuery is the user's search text. It is private: it prints as redacted,
// is never persisted, and no error carries it.
//
// The text stays verbatim. Quotes, backslashes, and words such as AND or from:
// are ordinary characters, and each provider encoder turns the whole text into
// one phrase of its query language. The zero value is no query.
type SearchQuery struct{ text string }

// ParseSearchQuery trims raw and collapses each run of whitespace to one space.
func ParseSearchQuery(raw string) (SearchQuery, error) {
	if !utf8.ValidString(raw) {
		return SearchQuery{}, ErrSearchQueryInvalid
	}
	for _, r := range raw {
		if !searchRuneAllowed(r) {
			return SearchQuery{}, ErrSearchQueryInvalid
		}
	}
	text := strings.Join(strings.Fields(raw), " ")
	if text == "" {
		return SearchQuery{}, ErrSearchQueryEmpty
	}
	if utf8.RuneCountInString(text) > MaxSearchQueryRunes {
		return SearchQuery{}, ErrSearchQueryTooLong
	}
	return SearchQuery{text: text}, nil
}

// searchRuneAllowed rejects the line separators, bidirectional controls, and
// non-whitespace control characters, which can reorder or hide text.
func searchRuneAllowed(r rune) bool {
	switch {
	case unicode.IsControl(r):
		return unicode.IsSpace(r)
	case r == '\u2028' || r == '\u2029':
		return false
	case r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069':
		return false
	}
	return true
}

// FoldSearchText returns the form search compares: lower case by Unicode simple
// case folding. ß and ẞ also fold to "ss", as German speakers expect STRASSE to
// match Straße. There is no Unicode normalization, so a letter with a combining
// mark does not match its precomposed form.
//
// Cache search, the preview, and test fakes all use this function, so they
// agree. LIKE's ASCII-only case folding is harmless on top of it, and the
// characters LIKE treats as patterns are kept.
func FoldSearchText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r == 'ß' || r == 'ẞ' {
			b.WriteString("ss")
			continue
		}
		b.WriteRune(foldSearchRune(r))
	}
	return b.String()
}

// foldSearchRune maps every rune of one folding orbit, such as K, k, and the
// Kelvin sign, to the same rune.
func foldSearchRune(r rune) rune {
	smallest := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		smallest = min(smallest, f)
	}
	return unicode.ToLower(smallest)
}

func (q SearchQuery) Text() string { return q.text }

func (q SearchQuery) IsZero() bool { return q.text == "" }

func (SearchQuery) String() string { return "SearchQuery(" + shared.Redacted + ")" }

func (q SearchQuery) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, q.String()) }
