package mail_test

import (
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
		// The HTML part is the tighter one: its blockquote takes 25 bytes of the budget.
		{"text that just fits the html part", syntheticQuote(t, strings.Repeat("a", mail.MaxReplyQuoteBytes-25), ""), false},
		{"text one byte over the html part", syntheticQuote(t, strings.Repeat("a", mail.MaxReplyQuoteBytes-24), ""), true},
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
