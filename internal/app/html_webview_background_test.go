package app

import (
	"fmt"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/theme"
)

func TestHTMLOuterBackgroundIsTheCardColorOfEachAppearance(t *testing.T) {
	for _, dark := range []bool{false, true} {
		card := theme.For(dark).Card
		if got, want := htmlOuterBackgroundHex(dark), fmt.Sprintf("#%02X%02X%02X", card.R, card.G, card.B); got != want {
			t.Errorf("dark=%v: the web view background is %s, want the card color %s", dark, got, want)
		}
	}
}

func TestRichHTMLDocumentOuterBackgroundMatchesTheWebViewBackground(t *testing.T) {
	rich, ok := appmail.PrepareMessageHTMLForDisplay(domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>synthetic body</p>")).HTML()
	if !ok {
		t.Fatal("synthetic HTML body did not sanitize")
	}
	for _, tc := range []struct {
		dark       bool
		appearance appmail.RichHTMLAppearance
	}{
		{false, appmail.RichHTMLLight},
		{true, appmail.RichHTMLDark},
	} {
		want := "html, body { margin: 0; padding: 0; background: " + htmlOuterBackgroundHex(tc.dark) + "; }"
		if doc := rich.Document(tc.appearance); !strings.Contains(doc, want) {
			t.Errorf("Document(%v) lacks the web view's outer background %q", tc.appearance, want)
		}
	}
}
