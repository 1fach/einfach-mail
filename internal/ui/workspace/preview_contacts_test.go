package workspace

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestPreviewSeedsSyntheticContactsThatAreReadAndReplaced(t *testing.T) {
	account := applicationtest.AccountID("preview-contacts")
	folders, messages, bodies := previewSeedMail(account, time.Now())
	cache := newPreviewSessionCache(account, time.Now(), folders, messages, bodies)

	contacts, err := cache.ListContacts(context.Background(), account)
	if err != nil {
		t.Fatalf("ListContacts: %v", err)
	}
	var got []string
	for _, contact := range contacts {
		addresses := make([]string, 0, len(contact.Addresses()))
		for _, address := range contact.Addresses() {
			if !strings.HasSuffix(address.Value(), "@example.test") {
				t.Errorf("preview contact address %q is not synthetic", address.Value())
			}
			addresses = append(addresses, address.Value())
		}
		got = append(got, contact.DisplayName()+"="+strings.Join(addresses, ","))
	}
	want := []string{
		"Claire Example=claire@example.test",
		"David Example=david@example.test",
		"Elena Example=elena@example.test,elena.alt@example.test",
		"Finance Team=finance@example.test",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("preview contacts = %v, want %v", got, want)
	}

	if err := cache.ReplaceContacts(context.Background(), account, contacts[:1]); err != nil {
		t.Fatalf("ReplaceContacts: %v", err)
	}
	if replaced, err := cache.ListContacts(context.Background(), account); err != nil || len(replaced) != 1 {
		t.Fatalf("after ReplaceContacts = %d contacts, %v; want 1", len(replaced), err)
	}
	// The stored snapshot is a copy.
	contacts[0] = domainmail.Contact{}
	if kept, _ := cache.ListContacts(context.Background(), account); kept[0].ID() == "" {
		t.Fatal("the preview cache aliases the caller's slice")
	}
}

func TestPreviewProviderServesTheSeededContacts(t *testing.T) {
	account := applicationtest.AccountID("preview-contacts")
	contacts, err := (&previewProvider{}).ListContacts(context.Background(), account)
	if err != nil || len(contacts) != len(previewContacts()) || len(contacts) != 4 {
		t.Fatalf("ListContacts = %d contacts, %v; want the 4 seeded ones", len(contacts), err)
	}
}
