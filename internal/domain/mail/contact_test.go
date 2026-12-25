package mail_test

import (
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func newContact(t *testing.T, id, name string, addresses ...string) mail.Contact {
	t.Helper()
	list := make([]mail.Recipient, 0, len(addresses))
	for _, address := range addresses {
		list = append(list, recipient(t, address))
	}
	contact, err := mail.NewContact(id, name, list)
	if err != nil {
		t.Fatalf("synthetic contact %q: %v", id, err)
	}
	return contact
}

func TestNewContactKeepsIdentityNameAndAddressesInOrder(t *testing.T) {
	t.Parallel()
	contact := newContact(t, "contact-1", "Claire Example", "claire@example.test", "claire.alt@example.test")
	if contact.ID() != "contact-1" || contact.DisplayName() != "Claire Example" {
		t.Fatalf("contact = %q %q", contact.ID(), contact.DisplayName())
	}
	got := contact.Addresses()
	if len(got) != 2 || got[0].Value() != "claire@example.test" || got[1].Value() != "claire.alt@example.test" {
		t.Fatalf("addresses = %v", got)
	}
}

func TestContactAddressesReturnsACopy(t *testing.T) {
	t.Parallel()
	contact := newContact(t, "contact-1", "Claire Example", "claire@example.test")
	contact.Addresses()[0] = recipient(t, "other@example.test")
	if contact.Addresses()[0].Value() != "claire@example.test" {
		t.Fatal("mutating the returned addresses changed the contact")
	}
}

func TestNewContactDoesNotAliasTheCallersSlice(t *testing.T) {
	t.Parallel()
	list := []mail.Recipient{recipient(t, "claire@example.test")}
	contact, err := mail.NewContact("contact-1", "Claire Example", list)
	if err != nil {
		t.Fatalf("NewContact: %v", err)
	}
	list[0] = recipient(t, "other@example.test")
	if contact.Addresses()[0].Value() != "claire@example.test" {
		t.Fatal("the contact aliases the caller's slice")
	}
}

func TestNewContactRejectsBadIdentifiers(t *testing.T) {
	t.Parallel()
	addresses := []mail.Recipient{recipient(t, "claire@example.test")}
	for label, id := range map[string]string{
		"empty":        "",
		"blank":        "   ",
		"padded":       " a ",
		"control":      "a\x00b",
		"newline":      "a\nb",
		"invalid utf8": "a\xffb",
		"too long":     strings.Repeat("a", mail.MaxContactIDBytes+1),
	} {
		if _, err := mail.NewContact(id, "Claire Example", addresses); !errors.Is(err, mail.ErrInvalidContact) {
			t.Errorf("%s id: err = %v, want ErrInvalidContact", label, err)
		}
	}
	if _, err := mail.NewContact(strings.Repeat("a", mail.MaxContactIDBytes), "Claire Example", addresses); err != nil {
		t.Fatalf("an id of exactly the limit must be accepted: %v", err)
	}
}

func TestNewContactSanitizesTheDisplayName(t *testing.T) {
	t.Parallel()
	addresses := []mail.Recipient{recipient(t, "claire@example.test")}
	cases := map[string]string{
		"  Claire   Example  ":             "Claire Example",
		"Claire\x00Example":                "Claire Example",
		"Claire\r\nExample":                "Claire Example",
		"Claire‮Example":                   "Claire Example",
		"Claire Example Team":              "Claire Example Team",
		"Claire\x7fExample\u0085Team":      "Claire Example Team",
		"Claire\xffExample":                "Claire Example",
		"":                                 "",
		"\x00\n\t":                         "",
		strings.Repeat("é", 300):           strings.Repeat("é", mail.MaxDisplayNameRunes),
		"ab " + strings.Repeat("c", 400):   "ab " + strings.Repeat("c", mail.MaxDisplayNameRunes-3),
		strings.Repeat("a", 255) + " bcde": strings.Repeat("a", 255),
	}
	for raw, want := range cases {
		contact, err := mail.NewContact("contact-1", raw, addresses)
		if err != nil {
			t.Errorf("NewContact(%q): %v", raw, err)
			continue
		}
		if contact.DisplayName() != want {
			t.Errorf("DisplayName for %q = %q, want %q", raw, contact.DisplayName(), want)
		}
		again, err := mail.NewContact("contact-1", contact.DisplayName(), addresses)
		if err != nil || again.DisplayName() != contact.DisplayName() {
			t.Errorf("sanitizing %q is not idempotent: %q then %q (%v)", raw, contact.DisplayName(), again.DisplayName(), err)
		}
	}
}

func TestNewContactNormalizesAddresses(t *testing.T) {
	t.Parallel()
	contact, err := mail.NewContact("contact-1", "Claire Example", []mail.Recipient{
		{},
		recipient(t, "Claire@Example.test"),
		recipient(t, "claire@example.TEST"),
		recipient(t, "second@example.test"),
	})
	if err != nil {
		t.Fatalf("NewContact: %v", err)
	}
	got := contact.Addresses()
	if len(got) != 2 || got[0].Value() != "Claire@Example.test" || got[1].Value() != "second@example.test" {
		t.Fatalf("addresses = %v, want the empty value and the case-insensitive duplicate dropped in order", got)
	}
}

func TestNewContactBoundsAddresses(t *testing.T) {
	t.Parallel()
	if _, err := mail.NewContact("contact-1", "Claire Example", nil); !errors.Is(err, mail.ErrInvalidContact) {
		t.Fatalf("no addresses: err = %v", err)
	}
	if _, err := mail.NewContact("contact-1", "Claire Example", []mail.Recipient{{}}); !errors.Is(err, mail.ErrInvalidContact) {
		t.Fatalf("only the zero recipient: err = %v", err)
	}
	var many []mail.Recipient
	for i := 0; i < mail.MaxContactAddresses+1; i++ {
		many = append(many, recipient(t, "a"+string(rune('a'+i))+"@example.test"))
	}
	if _, err := mail.NewContact("contact-1", "Claire Example", many[:mail.MaxContactAddresses]); err != nil {
		t.Fatalf("exactly the limit must be accepted: %v", err)
	}
	if _, err := mail.NewContact("contact-1", "Claire Example", many); !errors.Is(err, mail.ErrInvalidContact) {
		t.Fatalf("one past the limit: err = %v", err)
	}
}

func TestContactStaysRedacted(t *testing.T) {
	t.Parallel()
	contact := newContact(t, "synthetic-contact-id", "Claire Example", "claire@example.test")
	redacttest.AssertHides(t, contact, "synthetic-contact-id", "Claire", "example.test")
	redacttest.AssertHides(t, []mail.Contact{contact}, "synthetic-contact-id", "Claire", "example.test")
	if contact.String() != "Contact(<redacted>)" {
		t.Fatalf("String() = %q", contact.String())
	}
	if contact.GoString() != "Contact(<redacted>)" {
		t.Fatalf("GoString() = %q", contact.GoString())
	}
	var zero mail.Contact
	if zero.ID() != "" || zero.DisplayName() != "" || len(zero.Addresses()) != 0 {
		t.Fatal("the zero Contact is empty")
	}
}

func TestContactSuggestionsFlattenInOrderAndDeduplicateByAddress(t *testing.T) {
	t.Parallel()
	got := mail.ContactSuggestions([]mail.Contact{
		newContact(t, "c1", "Elena Example", "elena@example.test", "elena.alt@example.test"),
		newContact(t, "c2", "Elena Duplicate", "ELENA@example.test"),
		newContact(t, "c3", "", "plain@example.test"),
	})
	want := []mail.ContactSuggestion{
		{DisplayName: "Elena Example", Address: "elena@example.test"},
		{DisplayName: "Elena Example", Address: "elena.alt@example.test"},
		{DisplayName: "", Address: "plain@example.test"},
	}
	if len(got) != len(want) {
		t.Fatalf("suggestions = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("suggestion %d differs from the expected value", i)
		}
	}
	if len(mail.ContactSuggestions(nil)) != 0 {
		t.Fatal("no contacts must give no suggestions")
	}
}

func TestContactSuggestionStaysRedacted(t *testing.T) {
	t.Parallel()
	suggestion := mail.ContactSuggestion{DisplayName: "Claire Example", Address: "claire@example.test"}
	redacttest.AssertHides(t, suggestion, "Claire", "example.test")
	redacttest.AssertHides(t, []mail.ContactSuggestion{suggestion}, "Claire", "example.test")
	if suggestion.String() != "ContactSuggestion(<redacted>)" {
		t.Fatalf("String() = %q", suggestion.String())
	}
	if suggestion.GoString() != "ContactSuggestion(<redacted>)" {
		t.Fatalf("GoString() = %q", suggestion.GoString())
	}
}

func TestNewContactKeepsInvisibleCharactersInTheDisplayName(t *testing.T) {
	t.Parallel()
	addresses := []mail.Recipient{recipient(t, "claire@example.test")}
	for _, raw := range []string{"A\u200bB", "\u200b", "\u3164", "A\u200dB"} {
		contact, err := mail.NewContact("contact-1", raw, addresses)
		if err != nil || contact.DisplayName() != raw {
			t.Errorf("NewContact(%q) display name = %q, %v, want it unchanged", raw, contact.DisplayName(), err)
		}
	}
}
