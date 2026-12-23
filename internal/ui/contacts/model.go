package contacts

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	domainmail "einfach-mail/internal/domain/mail"
)

// otherLetter groups every contact whose label does not start with A to Z.
const otherLetter = "#"

// letters are the jump targets in index order, with the other bucket last.
var letters = []string{
	"A", "B", "C", "D", "E", "F", "G",
	"H", "I", "J", "K", "L", "M", "N",
	"O", "P", "Q", "R", "S", "T", "U",
	"V", "W", "X", "Y", "Z", otherLetter,
}

// jumpRows lay the jump targets out as the sidebar draws them.
var jumpRows = [][]string{
	letters[0:7],
	letters[7:14],
	letters[14:21],
	letters[21:],
}

// primaryAddress is the first address, which the provider lists first. A
// contact always has one.
func primaryAddress(c domainmail.Contact) string {
	addresses := c.Addresses()
	if len(addresses) == 0 {
		return ""
	}
	return addresses[0].Value()
}

// label is what a row and the detail pane call the contact: the display name,
// or the primary address when the contact has none.
func label(c domainmail.Contact) string {
	if name := c.DisplayName(); name != "" {
		return name
	}
	return primaryAddress(c)
}

// subtitle is the row's second line.
func subtitle(c domainmail.Contact) string {
	if c.DisplayName() == "" {
		return noDisplayName
	}
	return primaryAddress(c)
}

// bucket is the letter group a contact sorts under.
func bucket(c domainmail.Contact) string {
	for _, r := range label(c) {
		r = unicode.ToUpper(r)
		if r >= 'A' && r <= 'Z' {
			return string(r)
		}
		return otherLetter
	}
	return otherLetter
}

// sortContacts orders contacts by letter group, A to Z and then the other
// bucket, and inside a group by label ignoring case, then by primary address,
// then by ID, so a refresh never reshuffles equal labels. It returns a new
// slice.
func sortContacts(contacts []domainmail.Contact) []domainmail.Contact {
	sorted := slices.Clone(contacts)
	slices.SortStableFunc(sorted, func(a, b domainmail.Contact) int {
		return cmp.Or(
			cmp.Compare(letterRank(bucket(a)), letterRank(bucket(b))),
			cmp.Compare(strings.ToLower(label(a)), strings.ToLower(label(b))),
			cmp.Compare(strings.ToLower(primaryAddress(a)), strings.ToLower(primaryAddress(b))),
			cmp.Compare(a.ID(), b.ID()),
		)
	})
	return sorted
}

// filterContacts keeps the contacts whose display name or any address holds
// query, ignoring case. A blank query keeps all of them.
func filterContacts(contacts []domainmail.Contact, query string) []domainmail.Contact {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return contacts
	}
	var kept []domainmail.Contact
	for _, c := range contacts {
		if matches(c, query) {
			kept = append(kept, c)
		}
	}
	return kept
}

func matches(c domainmail.Contact, query string) bool {
	if strings.Contains(strings.ToLower(c.DisplayName()), query) {
		return true
	}
	return slices.ContainsFunc(c.Addresses(), func(a domainmail.Recipient) bool {
		return strings.Contains(strings.ToLower(a.Value()), query)
	})
}

type entryKind int

const (
	headerEntry entryKind = iota
	contactEntry
)

// entry is one row of the list: a letter header or a contact. It is
// comparable, so the list keeps a row while the entries around it change.
type entry struct {
	kind entryKind
	// letter names a header. id names a contact.
	letter string
	id     string
}

// groupEntries puts a header before the first contact of each letter. The
// contacts must be sorted.
func groupEntries(contacts []domainmail.Contact) []entry {
	entries := make([]entry, 0, len(contacts)+len(letters))
	current := ""
	for _, c := range contacts {
		if letter := bucket(c); letter != current {
			entries = append(entries, entry{kind: headerEntry, letter: letter})
			current = letter
		}
		entries = append(entries, entry{kind: contactEntry, id: c.ID()})
	}
	return entries
}

func letterRank(letter string) int {
	if i := slices.Index(letters, letter); i >= 0 {
		return i
	}
	return len(letters)
}
