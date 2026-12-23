package app

import (
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestHTMLOuterBackgroundIsThePaneColor(t *testing.T) {
	for _, tc := range []struct {
		dark bool
		want string
	}{
		{false, "#FFFFFF"},
		{true, "#1F2125"},
	} {
		if got := htmlOuterBackgroundHex(tc.dark); got != tc.want {
			t.Errorf("htmlOuterBackgroundHex(%v) = %s, want %s", tc.dark, got, tc.want)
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
