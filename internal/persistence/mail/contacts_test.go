package mail_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

func contact(t *testing.T, id, name string, addresses ...string) domainmail.Contact {
	t.Helper()
	list := make([]domainmail.Recipient, 0, len(addresses))
	for _, address := range addresses {
		recipient, err := domainmail.ParseRecipient(address)
		if err != nil {
			t.Fatalf("synthetic address %q: %v", address, err)
		}
		list = append(list, recipient)
	}
	value, err := domainmail.NewContact(id, name, list)
	if err != nil {
		t.Fatalf("synthetic contact %q: %v", id, err)
	}
	return value
}

func describeContacts(contacts []domainmail.Contact) string {
	parts := make([]string, 0, len(contacts))
	for _, c := range contacts {
		addresses := make([]string, 0, len(c.Addresses()))
		for _, address := range c.Addresses() {
			addresses = append(addresses, address.Value())
		}
		parts = append(parts, fmt.Sprintf("%s:%s:%s", c.ID(), c.DisplayName(), strings.Join(addresses, ",")))
	}
	return strings.Join(parts, "|")
}

func TestContactsRoundTripInProviderOrderAndReplaceWholesale(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if got, err := env.cache.ListContacts(ctx, env.accountID); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("a new cache lists %v, %v; want an empty, non-nil list", got, err)
	}

	first := []domainmail.Contact{
		contact(t, "id-z", "Zulu Example", "zulu@example.test"),
		contact(t, "id-a", "", "alpha@example.test", "alpha.alt@example.test"),
		contact(t, "id-m", "Mike Example", "mike@example.test"),
	}
	if err := env.cache.ReplaceContacts(ctx, env.accountID, first); err != nil {
		t.Fatalf("ReplaceContacts failed: %v", err)
	}
	want := "id-z:Zulu Example:zulu@example.test|id-a::alpha@example.test,alpha.alt@example.test|id-m:Mike Example:mike@example.test"
	check := func(label, want string) {
		t.Helper()
		got, err := env.cache.ListContacts(ctx, env.accountID)
		if err != nil || describeContacts(got) != want {
			t.Fatalf("%s: contacts = %q, %v; want %q", label, describeContacts(got), err, want)
		}
	}
	check("after the first replace", want)

	env.reopen(t)
	check("after reopening the encrypted cache", want)

	second := []domainmail.Contact{
		contact(t, "id-a", "Alpha Renamed", "alpha@example.test"),
		contact(t, "id-n", "November Example", "november@example.test"),
	}
	if err := env.cache.ReplaceContacts(ctx, env.accountID, second); err != nil {
		t.Fatalf("second ReplaceContacts failed: %v", err)
	}
	check("after the second replace", "id-a:Alpha Renamed:alpha@example.test|id-n:November Example:november@example.test")

	if err := env.cache.ReplaceContacts(ctx, env.accountID, nil); err != nil {
		t.Fatalf("clearing ReplaceContacts failed: %v", err)
	}
	check("after clearing the contacts", "")
}

func TestContactsStoreTheBoundsExactly(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	atBound := make([]domainmail.Contact, 0, domainmail.MaxContacts)
	for i := 0; i < domainmail.MaxContacts; i++ {
		atBound = append(atBound, contact(t, fmt.Sprintf("id-%d", i), "", fmt.Sprintf("c%d@example.test", i)))
	}
	if err := env.cache.ReplaceContacts(ctx, env.accountID, atBound); err != nil {
		t.Fatalf("ReplaceContacts at the bound failed: %v", err)
	}
	if got, err := env.cache.ListContacts(ctx, env.accountID); err != nil || len(got) != domainmail.MaxContacts {
		t.Fatalf("listed %d contacts, %v; want %d", len(got), err, domainmail.MaxContacts)
	}
}

func TestReplaceContactsRefusesWhatItCannotStoreAndKeepsTheOldSnapshot(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	keep := []domainmail.Contact{contact(t, "id-keep", "Keep Example", "keep@example.test")}
	if err := env.cache.ReplaceContacts(ctx, env.accountID, keep); err != nil {
		t.Fatal(err)
	}

	tooMany := make([]domainmail.Contact, 0, domainmail.MaxContacts+1)
	for i := 0; i <= domainmail.MaxContacts; i++ {
		tooMany = append(tooMany, contact(t, fmt.Sprintf("id-%d", i), "", fmt.Sprintf("c%d@example.test", i)))
	}
	for name, input := range map[string][]domainmail.Contact{
		"duplicate id": {
			contact(t, "id-dup", "One", "one@example.test"),
			contact(t, "id-dup", "Two", "two@example.test"),
		},
		"zero value":      {{}},
		"over the bound":  tooMany,
		"valid then zero": {contact(t, "id-ok", "Ok", "ok@example.test"), {}},
	} {
		if err := env.cache.ReplaceContacts(ctx, env.accountID, input); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: error = %v, want invalid cache data", name, err)
		}
	}
	got, err := env.cache.ListContacts(ctx, env.accountID)
	if err != nil || describeContacts(got) != "id-keep:Keep Example:keep@example.test" {
		t.Fatalf("a refused replace changed the snapshot to %q, %v", describeContacts(got), err)
	}
}

func TestContactsRejectAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if _, err := env.cache.ListContacts(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ListContacts(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	err := env.cache.ReplaceContacts(ctx, env.otherID, []domainmail.Contact{contact(t, "id", "Name", "name@example.test")})
	if !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ReplaceContacts(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	if got, err := env.cache.ListContacts(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("a refused replace stored %v, %v", got, err)
	}
}

func TestDamagedContactRowsAreInvalidCacheData(t *testing.T) {
	t.Parallel()

	for name, damage := range map[string]string{
		"padded contact id":       `UPDATE mail_contacts SET contact_id = ' id-1 '`,
		"blank contact id":        `UPDATE mail_contacts SET contact_id = '   '`,
		"control in contact id":   `UPDATE mail_contacts SET contact_id = 'a' || char(10) || 'b'`,
		"too long contact id":     `UPDATE mail_contacts SET contact_id = replace(hex(zeroblob(300)), '0', 'a')`,
		"padded display name":     `UPDATE mail_contacts SET display_name = ' Synthetic '`,
		"control in display name": `UPDATE mail_contacts SET display_name = 'a' || char(7) || 'b'`,
		"bidi in display name":    `UPDATE mail_contacts SET display_name = 'a' || char(8238) || 'b'`,
		"doubled space in name":   `UPDATE mail_contacts SET display_name = 'a  b'`,
		"too long display name":   `UPDATE mail_contacts SET display_name = replace(hex(zeroblob(150)), '0', 'ab')`,
		"not json":                `UPDATE mail_contacts SET email_addresses_json = 'one@example.test'`,
		"json null":               `UPDATE mail_contacts SET email_addresses_json = 'null'`,
		"empty list":              `UPDATE mail_contacts SET email_addresses_json = '[]'`,
		"json object":             `UPDATE mail_contacts SET email_addresses_json = '{"a":"one@example.test"}'`,
		"non string element":      `UPDATE mail_contacts SET email_addresses_json = '[1]'`,
		"invalid address":         `UPDATE mail_contacts SET email_addresses_json = '["not an address"]'`,
		"display name in address": `UPDATE mail_contacts SET email_addresses_json = '["One <one@example.test>"]'`,
		"padded address":          `UPDATE mail_contacts SET email_addresses_json = '[" one@example.test"]'`,
		"duplicate address":       `UPDATE mail_contacts SET email_addresses_json = '["one@example.test","ONE@example.test"]'`,
		"whitespace in json":      `UPDATE mail_contacts SET email_addresses_json = '[ "one@example.test" ]'`,
		"escaped but equal json":  `UPDATE mail_contacts SET email_addresses_json = '["' || char(92) || 'u006fne@example.test"]'`,
		"trailing json":           `UPDATE mail_contacts SET email_addresses_json = '["one@example.test"] x'`,
		"too many addresses":      `UPDATE mail_contacts SET email_addresses_json = '["a1@example.test","a2@example.test","a3@example.test","a4@example.test","a5@example.test","a6@example.test","a7@example.test","a8@example.test","a9@example.test","a10@example.test","a11@example.test","a12@example.test","a13@example.test","a14@example.test","a15@example.test","a16@example.test","a17@example.test"]'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			ctx := context.Background()
			if err := env.cache.ReplaceContacts(ctx, env.accountID, []domainmail.Contact{contact(t, "id-1", "Synthetic", "one@example.test")}); err != nil {
				t.Fatal(err)
			}
			if _, err := env.accountDB.DB().ExecContext(ctx, damage); err != nil {
				t.Fatalf("damage the cache: %v", err)
			}
			if _, err := env.cache.ListContacts(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ListContacts error = %v, want invalid cache data", err)
			}
		})
	}
}

func TestListContactsRefusesMoreRowsThanTheBound(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if _, err := env.accountDB.DB().ExecContext(ctx, fmt.Sprintf(`
		WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < %d)
		INSERT INTO mail_contacts (account_id, contact_id, display_name, email_addresses_json, sort_order)
		SELECT ?1, 'id-' || i, '', '["c' || i || '@example.test"]', i FROM n`, domainmail.MaxContacts), env.accountID.Value()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.cache.ListContacts(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("ListContacts error = %v, want invalid cache data past the bound", err)
	}
}

func TestContactsAreInvisibleToAnAccountsOtherRows(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceContacts(ctx, env.accountID, []domainmail.Contact{contact(t, "id", "Mine", "mine@example.test")}); err != nil {
		t.Fatal(err)
	}
	// A row another account id left in the same file never reaches this account.
	if _, err := env.accountDB.DB().ExecContext(ctx, `
		INSERT INTO mail_contacts (account_id, contact_id, display_name, email_addresses_json, sort_order)
		VALUES ('someone-else', 'id-2', 'Theirs', '["theirs@example.test"]', 0)`); err != nil {
		t.Fatal(err)
	}
	got, err := env.cache.ListContacts(ctx, env.accountID)
	if err != nil || describeContacts(got) != "id:Mine:mine@example.test" {
		t.Fatalf("contacts = %q, %v; want only this account's entries", describeContacts(got), err)
	}
	if err := env.cache.ReplaceContacts(ctx, env.accountID, nil); err != nil {
		t.Fatal(err)
	}
	var theirs int
	if err := env.accountDB.DB().QueryRowContext(ctx, `SELECT count(*) FROM mail_contacts WHERE account_id = 'someone-else'`).Scan(&theirs); err != nil || theirs != 1 {
		t.Fatalf("replacing this account's contacts touched another account's rows: %d, %v", theirs, err)
	}
}

func TestContactsAreEncryptedOnDisk(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	const nameMarker = "SYNTHETIC_CONTACT_NAME_MARKER_7e41c0aa"
	const addressMarker = "synthetic.contact.marker.9b2d@example.test"
	const idMarker = "SYNTHETIC_CONTACT_ID_MARKER_41f5d8e3"
	if err := env.cache.ReplaceContacts(ctx, env.accountID, []domainmail.Contact{contact(t, idMarker, nameMarker, addressMarker)}); err != nil {
		t.Fatal(err)
	}

	paths := env.accountDB.Paths()
	scan := func(label string) {
		t.Helper()
		for _, file := range []string{paths.DatabasePath, paths.DatabasePath + "-wal", paths.DatabasePath + "-shm"} {
			raw, err := os.ReadFile(file)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatalf("ReadFile(%s) failed: %v", file, err)
			}
			for _, marker := range []string{nameMarker, addressMarker, idMarker, "@example.test"} {
				if bytes.Contains(raw, []byte(marker)) {
					t.Fatalf("%s %s leaked contact data in plaintext", label, file)
				}
			}
		}
	}
	scan("while open,")
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	scan("after close,")
}
