package contacts

import (
	"slices"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
)

func labelsOf(contacts []domainmail.Contact) []string {
	labels := make([]string, len(contacts))
	for i, c := range contacts {
		labels[i] = label(c)
	}
	return labels
}

func TestSortContactsIgnoresCaseFallsBackToTheAddressAndPutsOtherLast(t *testing.T) {
	got := labelsOf(sortContacts(sampleContacts(t)))
	want := []string{
		"adam Example", "bob@example.test", "Claire Example", "Elena Example", "zed@example.test", "1Password Team",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sorted = %q, want %q", got, want)
	}
}

func TestSortContactsBreaksTiesByAddressThenID(t *testing.T) {
	contacts := []domainmail.Contact{
		contact(t, "c", "Sam Example", "same@example.test"),
		contact(t, "b", "Sam Example", "same@example.test"),
		contact(t, "z", "sam example", "other@example.test"),
	}
	var ids []string
	for _, c := range sortContacts(contacts) {
		ids = append(ids, c.ID())
	}
	if want := []string{"z", "b", "c"}; !slices.Equal(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
}

func TestSortContactsDoesNotChangeItsInput(t *testing.T) {
	in := sampleContacts(t)
	first := in[0].ID()
	sortContacts(in)
	if in[0].ID() != first {
		t.Fatal("sortContacts reordered its argument")
	}
}

func TestGroupEntriesHeadsEachLetterOnce(t *testing.T) {
	entries := groupEntries(sortContacts(sampleContacts(t)))
	var headers []string
	for _, e := range entries {
		if e.kind == headerEntry {
			headers = append(headers, e.letter)
		}
	}
	if want := []string{"A", "B", "C", "E", "Z", "#"}; !slices.Equal(headers, want) {
		t.Fatalf("headers = %q, want %q", headers, want)
	}
	if len(entries) != len(headers)+6 {
		t.Fatalf("%d entries, want a header per letter and a row per contact", len(entries))
	}
}

func TestLabelAndSubtitleOfANamelessContact(t *testing.T) {
	nameless := contact(t, "n", "", "first@example.test", "second@example.test")
	if got := label(nameless); got != "first@example.test" {
		t.Errorf("label = %q, want the primary address", got)
	}
	if got := subtitle(nameless); got != "No display name" {
		t.Errorf("subtitle = %q", got)
	}
	named := contact(t, "m", "Maya Example", "maya@example.test")
	if got := subtitle(named); got != "maya@example.test" {
		t.Errorf("named subtitle = %q, want the primary address", got)
	}
}

func TestFilterContactsMatchesNameOrAnyAddressIgnoringCase(t *testing.T) {
	contacts := sortContacts(sampleContacts(t))
	for query, want := range map[string][]string{
		"":             labelsOf(contacts),
		"   ":          labelsOf(contacts),
		"CLAIRE":       {"Claire Example"},
		"PASSWORD":     {"1Password Team"},
		"elena.alt":    {"Elena Example"},
		"ALT@EXAMPLE":  {"Elena Example"},
		"example.test": labelsOf(contacts),
		"nobody":       nil,
	} {
		if got := labelsOf(filterContacts(contacts, query)); !slices.Equal(got, want) {
			t.Errorf("filter %q = %q, want %q", query, got, want)
		}
	}
}

func TestFilterContactsMatchesAnAddressWrittenInUpperCase(t *testing.T) {
	contacts := []domainmail.Contact{contact(t, "mixed", "Mixed Case", "Mixed.Case@Example.Test")}
	for _, query := range []string{"mixed.case@example", "MIXED.CASE", "case@example.test"} {
		if got := filterContacts(contacts, query); len(got) != 1 {
			t.Errorf("filter %q kept %d contacts, want the one with that address", query, len(got))
		}
	}
}
