package mail_test

import (
	"errors"
	"strings"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestParseSearchQueryKeepsTheUsersTextVerbatim(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "quarterly report", "quarterly report"},
		{"edges trimmed", "  \t quarterly report \n", "quarterly report"},
		{"inner whitespace collapses", "quarterly \t\n  report", "quarterly report"},
		{"no-break space is whitespace", "quarterly  report", "quarterly report"},
		{"quotes and backslashes stay for the provider encoder", `a" OR from:x\`, `a" OR from:x\`},
		{"operators are text", `AND OR NOT subject:(a b) * ..`, `AND OR NOT subject:(a b) * ..`},
		{"non-ASCII", "Größe café 日本語 😀", "Größe café 日本語 😀"},
		{"percent and ampersand", "50% & more #1 +x", "50% & more #1 +x"},
		{"single character", "a", "a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, err := domainmail.ParseSearchQuery(tc.raw)
			if err != nil {
				t.Fatalf("ParseSearchQuery(%q) failed: %v", tc.raw, err)
			}
			if q.Text() != tc.want {
				t.Fatalf("Text() = %q, want %q", q.Text(), tc.want)
			}
		})
	}
}

func TestParseSearchQueryRejectsEmptyInvalidAndOversizedText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want error
	}{
		{"empty", "", domainmail.ErrSearchQueryEmpty},
		{"blank", " \t\r\n  ", domainmail.ErrSearchQueryEmpty},
		{"invalid utf-8", "bad\xffbytes", domainmail.ErrSearchQueryInvalid},
		{"nul", "a\x00b", domainmail.ErrSearchQueryInvalid},
		{"escape", "a\x1bb", domainmail.ErrSearchQueryInvalid},
		{"delete", "a\x7fb", domainmail.ErrSearchQueryInvalid},
		{"bidi override", "a‮b", domainmail.ErrSearchQueryInvalid},
		{"bidi isolate", "a⁧b", domainmail.ErrSearchQueryInvalid},
		{"line separator", "a b", domainmail.ErrSearchQueryInvalid},
		{"one over the limit", strings.Repeat("a", domainmail.MaxSearchQueryRunes+1), domainmail.ErrSearchQueryTooLong},
		{"multi-byte over the limit", strings.Repeat("日", domainmail.MaxSearchQueryRunes+1), domainmail.ErrSearchQueryTooLong},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := domainmail.ParseSearchQuery(tc.raw); !errors.Is(err, tc.want) {
				t.Fatalf("ParseSearchQuery error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestParseSearchQueryLimitCountsCharactersAfterNormalizing(t *testing.T) {
	t.Parallel()

	atLimit := strings.Repeat("日", domainmail.MaxSearchQueryRunes)
	if _, err := domainmail.ParseSearchQuery(atLimit); err != nil {
		t.Fatalf("a query of exactly %d characters failed: %v", domainmail.MaxSearchQueryRunes, err)
	}
	padded := "   " + atLimit + "   " + "\n"
	if _, err := domainmail.ParseSearchQuery(padded); err != nil {
		t.Fatalf("edge whitespace counted towards the limit: %v", err)
	}
	if domainmail.MaxSearchQueryRunes != 128 {
		t.Fatalf("MaxSearchQueryRunes = %d, want 128 (docs/architecture.md Message Search)", domainmail.MaxSearchQueryRunes)
	}
}

func TestSearchQueryErrorsNeverEchoTheText(t *testing.T) {
	t.Parallel()

	const marker = "query-marker-text"
	for _, raw := range []string{marker + "\x00", marker + strings.Repeat("x", domainmail.MaxSearchQueryRunes)} {
		_, err := domainmail.ParseSearchQuery(raw)
		if err == nil {
			t.Fatalf("ParseSearchQuery(%q) succeeded, want an error", raw)
		}
		if strings.Contains(err.Error(), marker) {
			t.Fatalf("error %q echoes the query text", err)
		}
	}
}

func TestSearchQueryHidesTextWhenFormatted(t *testing.T) {
	t.Parallel()

	q, err := domainmail.ParseSearchQuery("query-marker-text")
	if err != nil {
		t.Fatalf("ParseSearchQuery failed: %v", err)
	}
	redacttest.AssertHides(t, q, "query-marker-text")
	redacttest.AssertHides(t, &q, "query-marker-text")
	redacttest.AssertHides(t, []domainmail.SearchQuery{q}, "query-marker-text")
}

func TestZeroSearchQueryIsEmpty(t *testing.T) {
	t.Parallel()

	var q domainmail.SearchQuery
	if !q.IsZero() || q.Text() != "" {
		t.Fatalf("zero SearchQuery = %q, IsZero %v, want empty", q.Text(), q.IsZero())
	}
	parsed, _ := domainmail.ParseSearchQuery("x")
	if parsed.IsZero() {
		t.Fatal("a parsed query reports IsZero")
	}
}
