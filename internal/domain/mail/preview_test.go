package mail_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/mail"
)

func previewText(input string) (string, bool) {
	value, ok := mail.PreviewFromUntrusted(input)
	return value.Value(), ok
}

func assertPreview(t *testing.T, input, want string) {
	t.Helper()
	got, ok := previewText(input)
	if !ok || got != want {
		t.Errorf("PreviewFromUntrusted(%q) = %q, %v; want %q", input, got, ok, want)
	}
}

func TestPreviewNormalization(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, input, want string
	}{
		{"plain text is kept", "Synthetic opening line", "Synthetic opening line"},
		{
			"control characters become a space",
			"one\ttwo\nthree\r\nfour\x00five\x7fsix\u0085seven",
			"one two three four five six seven",
		},
		{"line and paragraph separators become a space", "one\u2028two\u2029three", "one two three"},
		{
			"unicode whitespace becomes a space",
			"one\u00A0two\u2003three\u3000four\u202Ffive",
			"one two three four five",
		},
		{
			"dropped characters between spaces do not split a space run",
			"one \u200B\uFEFF \u202E two",
			"one two",
		},
		{
			"whitespace runs collapse and the result is trimmed",
			" \t\n one   two \u00A0\u00A0 three \n\n",
			"one two three",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertPreview(t, tc.input, tc.want)
		})
	}
}

func TestPreviewDropsBidirectionalControls(t *testing.T) {
	t.Parallel()
	controls := []rune{
		'\u061C', '\u200E', '\u200F', '\u202A', '\u202B', '\u202C', '\u202D',
		'\u202E', '\u2066', '\u2067', '\u2068', '\u2069',
	}
	for _, control := range controls {
		assertPreview(t, fmt.Sprintf("ab%ccd", control), "abcd")
	}
}

func TestPreviewDropsInvisiblePadding(t *testing.T) {
	t.Parallel()
	for _, padding := range []rune{'\u00AD', '\u034F', '\u200B', '\u200C', '\u2060', '\uFEFF'} {
		assertPreview(t, fmt.Sprintf("ab%ccd", padding), "abcd")
	}
}

func TestPreviewRejectsInputWithoutPrintableCharacters(t *testing.T) {
	t.Parallel()
	inputs := []string{
		"",
		" \t\r\n",
		"\u00A0\u2003\u3000",
		"\u200B\uFEFF\u202E\u00AD",
		" \u200B \x00 ",
	}
	for _, input := range inputs {
		if got, ok := previewText(input); ok {
			t.Errorf("PreviewFromUntrusted(%q) = %q, want no preview", input, got)
		}
	}
}

func TestPreviewCap(t *testing.T) {
	t.Parallel()
	atCap := strings.Repeat("a", mail.MaxPreviewChars)
	assertPreview(t, atCap, atCap)
	assertPreview(t, strings.Repeat("a", mail.MaxPreviewChars+50), atCap)

	accented, _ := previewText(strings.Repeat("é", mail.MaxPreviewChars+1))
	if count := utf8.RuneCountInString(accented); count != mail.MaxPreviewChars {
		t.Errorf("cap counted bytes: %d characters", count)
	}

	assertPreview(t, strings.Repeat("\u200B", 1_000)+strings.Repeat("a", 10), strings.Repeat("a", 10))

	beforeCut := strings.Repeat("a", mail.MaxPreviewChars-1)
	assertPreview(t, beforeCut+" tail", beforeCut)

	threeShort := strings.Repeat("a", mail.MaxPreviewChars-3)
	got, _ := previewText(threeShort + " b tail")
	if got != threeShort+" b" || utf8.RuneCountInString(got) != mail.MaxPreviewChars-1 {
		t.Errorf("cut after a word = %q", got)
	}
}

func TestPreviewNormalizationIsStable(t *testing.T) {
	t.Parallel()
	samples := []string{
		"",
		"plain",
		"  padded  ",
		"a\tb\nc",
		"one\u2028two\u2029three",
		"\u202Ereversed\u202C",
		"pre\u200B\uFEFFheader \u034F\u00AD text",
		"\u00A0\u3000only spaces",
		"emoji \U0001F600 and é and 日本語",
		strings.Repeat("word ", 200),
		strings.Repeat("a", mail.MaxPreviewChars+20),
		strings.Repeat("a", mail.MaxPreviewChars-3) + " b tail",
		strings.Repeat("a", mail.MaxPreviewChars-1) + " tail",
		strings.Repeat("a", mail.MaxPreviewChars-2) + "\u200B x",
	}
	for _, sample := range samples {
		first, ok := mail.PreviewFromUntrusted(sample)
		if !ok {
			continue
		}
		second, ok := mail.PreviewFromUntrusted(first.Value())
		if !ok || second != first {
			t.Errorf("%q was not stable: %q then %q", sample, first.Value(), second.Value())
		}
	}
}

func TestEveryPreviewStaysWithinItsInvariants(t *testing.T) {
	t.Parallel()
	samples := []string{
		"plain",
		"\u202Ea\u200B \t b\u2028",
		strings.Repeat("x y ", 300),
		strings.Repeat("\u00A0a", 300),
	}
	for _, sample := range samples {
		got, ok := previewText(sample)
		if !ok {
			t.Fatalf("%q has printable characters", sample)
		}
		if utf8.RuneCountInString(got) > mail.MaxPreviewChars {
			t.Errorf("%q exceeds the cap", got)
		}
		if strings.HasPrefix(got, " ") || strings.HasSuffix(got, " ") || strings.Contains(got, "  ") {
			t.Errorf("%q has untrimmed or doubled spaces", got)
		}
		for _, character := range got {
			if character != ' ' && (unicode.IsControl(character) || unicode.Is(unicode.White_Space, character)) {
				t.Errorf("%q kept %U", got, character)
			}
		}
	}
}

func TestPreviewFormattingRedactsTheText(t *testing.T) {
	t.Parallel()
	value, _ := mail.PreviewFromUntrusted("preview-text-marker")
	if got := fmt.Sprintf("%v", value); got != "Preview(<redacted>)" {
		t.Errorf("%%v = %q", got)
	}
	if got := fmt.Sprintf("%#v|%s|%q|%x", value, value, value, value); strings.Contains(got, "preview-text-marker") {
		t.Errorf("formatting leaked the text: %s", got)
	}
}
