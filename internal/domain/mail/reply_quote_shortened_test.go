package mail_test

import (
	"sort"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
)

func TestReplyQuoteShortenedFollowsTheCutOfTheSentBody(t *testing.T) {
	t.Parallel()
	const kilobyte = 1024
	longLines := strings.Repeat("a line of the original\n", mail.MaxReplyQuoteBytes/10)
	// Escaping grows each "&" to five bytes in the HTML part, so this fits the
	// plain part and is cut in the HTML one.
	denseText := strings.Repeat("&", mail.MaxReplyQuoteBytes-kilobyte)
	// Each line costs "> a\n" in the plain part and "a\n" in a pre block, so the
	// HTML part fits where the plain part is cut.
	shortLines := strings.Repeat("a\n", mail.MaxReplyQuoteBytes/3)
	for _, tc := range []struct {
		name  string
		quote mail.ReplyQuote
		want  bool
	}{
		{"short text", syntheticQuote(t, "short", ""), false},
		{"short html", syntheticQuote(t, "short", "<p>short</p>"), false},
		{"no body", syntheticQuote(t, "", ""), false},
		{"cut by the application", syntheticQuote(t, "short", "").WithCutOriginal(), true},
		{"text over the budget", syntheticQuote(t, longLines, ""), true},
		{"text that only the html part cuts", syntheticQuote(t, denseText, ""), true},
		{"markup that only the plain part cuts", syntheticQuote(t, shortLines, "<pre>"+shortLines+"</pre>"), true},
		{"markup that fits both parts", syntheticQuote(t, shortLines[:len(shortLines)/4], "<pre>"+shortLines[:len(shortLines)/4]+"</pre>"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.quote.Shortened(); got != tc.want {
				t.Errorf("Shortened() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Shortened agrees with the body Compose builds when nothing is typed.
func TestReplyQuoteShortenedAgreesWithCompose(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"short", strings.Repeat("a line of the original\n", mail.MaxReplyQuoteBytes/10)} {
		quote := syntheticQuote(t, text, "")
		body, err := quote.Compose(mail.NewPlainOutgoingBody(""))
		if err != nil {
			t.Fatal(err)
		}
		if cut := strings.HasSuffix(body.PlainText(), "[…]"); cut != quote.Shortened() {
			t.Errorf("body cut = %v, Shortened() = %v", cut, quote.Shortened())
		}
	}
}

// The first text that is cut sits just under the quote budget, the HTML part's
// blockquote being what takes the difference.
func TestReplyQuoteShortenedChangesOnceAtTheBudget(t *testing.T) {
	t.Parallel()
	const wrapperRoom = 64
	cut := func(size int) bool { return syntheticQuote(t, strings.Repeat("a", size), "").Shortened() }
	first := sort.Search(wrapperRoom, func(i int) bool { return cut(mail.MaxReplyQuoteBytes - wrapperRoom + i) })
	if first == 0 || first == wrapperRoom {
		t.Fatalf("the first cut text is %d bytes under the budget, want within %d", wrapperRoom-first, wrapperRoom)
	}
	if size := mail.MaxReplyQuoteBytes - wrapperRoom + first; cut(size-1) || !cut(size) {
		t.Errorf("Shortened() does not change at %d bytes", size)
	}
}
