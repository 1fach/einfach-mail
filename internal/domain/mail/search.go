package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxSearchQueryRunes is the longest search query, counted in characters after
// whitespace is normalized.
const MaxSearchQueryRunes = 128

var (
	// ErrSearchQueryEmpty reports a query with no text once whitespace is dropped.
	ErrSearchQueryEmpty = errors.New("search text is empty")
	// ErrSearchQueryInvalid reports text that is not valid UTF-8 or that holds
	// control characters, line separators or bidirectional overrides.
	ErrSearchQueryInvalid = errors.New("search text contains characters that cannot be used")
	// ErrSearchQueryTooLong reports a query over MaxSearchQueryRunes.
	ErrSearchQueryTooLong = errors.New("search text is too long")
)

// SearchQuery is the text a user searches for. It is private: it prints as
// redacted for every verb, is never persisted, and no error carries it.
//
// The text is user input and stays verbatim. Quotes, backslashes and words such
// as AND or from: are ordinary characters here, and each provider encoder turns
// the whole text into one phrase for its own query language. The zero value is
// no query.
type SearchQuery struct{ text string }

// ParseSearchQuery validates raw user text. Runs of whitespace become one space
// and whitespace around the text is dropped.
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

// searchRuneAllowed rejects control characters other than whitespace (tab and
// line breaks become spaces), and the line separators and bidirectional
// controls that can reorder or hide text.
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

// Text returns the normalized query text.
func (q SearchQuery) Text() string { return q.text }

// IsZero reports whether q is no query.
func (q SearchQuery) IsZero() bool { return q.text == "" }

func (SearchQuery) String() string { return "SearchQuery(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (q SearchQuery) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, q.String()) }
