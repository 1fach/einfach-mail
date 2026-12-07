package mail

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListContacts returns the account's cached contacts in the order the provider
// returned them. Stored rows are untrusted: one that no longer parses, or a
// snapshot longer than domainmail.MaxContacts, is appshared.ErrCacheInvalidData
// and never reaches the interface.
func (c *Cache) ListContacts(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.Contact, error) {
	if err := c.checkAccount(accountID); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(
		ctx,
		`SELECT contact_id, display_name, email_addresses_json
		 FROM mail_contacts
		 WHERE account_id = ?1
		 ORDER BY sort_order ASC, contact_id ASC`,
		accountID.Value(),
	)
	if err != nil {
		return nil, mapStorageError("list contacts", err)
	}
	defer func() { _ = rows.Close() }()

	contacts := []domainmail.Contact{}
	for rows.Next() {
		if len(contacts) == domainmail.MaxContacts {
			return nil, fmt.Errorf("too many cached contacts: %w", appshared.ErrCacheInvalidData)
		}
		var id, displayName, addresses string
		if err := rows.Scan(&id, &displayName, &addresses); err != nil {
			return nil, mapStorageError("scan contact", err)
		}
		contact, err := decodeContact(id, displayName, addresses)
		if err != nil {
			return nil, err
		}
		contacts = append(contacts, contact)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate contacts", err)
	}
	return contacts, nil
}

// ReplaceContacts replaces the account's contact snapshot in one transaction,
// keeping the order of contacts. A list that repeats an identifier, holds a zero
// value, or is longer than domainmail.MaxContacts is appshared.ErrCacheInvalidData
// and leaves the stored snapshot alone.
func (c *Cache) ReplaceContacts(ctx context.Context, accountID domainshared.AccountID, contacts []domainmail.Contact) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	encoded, err := encodeContacts(contacts)
	if err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mail_contacts WHERE account_id = ?1`, accountID.Value()); err != nil {
			return mapStorageError("clear contacts", err)
		}
		for order, contact := range contacts {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO mail_contacts (account_id, contact_id, display_name, email_addresses_json, sort_order)
				 VALUES (?1, ?2, ?3, ?4, ?5)`,
				accountID.Value(),
				contact.ID(),
				contact.DisplayName(),
				encoded[order],
				order,
			); err != nil {
				return mapStorageError("store contact", err)
			}
		}
		return nil
	})
}

// encodeContacts validates the snapshot and returns each contact's address
// column. The cache never stores what decodeContact would refuse to read.
func encodeContacts(contacts []domainmail.Contact) ([]string, error) {
	if len(contacts) > domainmail.MaxContacts {
		return nil, appshared.ErrCacheInvalidData
	}
	seen := make(map[string]struct{}, len(contacts))
	encoded := make([]string, 0, len(contacts))
	for _, contact := range contacts {
		if _, duplicate := seen[contact.ID()]; duplicate {
			return nil, appshared.ErrCacheInvalidData
		}
		seen[contact.ID()] = struct{}{}
		if _, err := domainmail.NewContact(contact.ID(), contact.DisplayName(), contact.Addresses()); err != nil {
			return nil, appshared.ErrCacheInvalidData
		}
		column, err := marshalAddresses(contact.Addresses())
		if err != nil {
			return nil, err
		}
		encoded = append(encoded, column)
	}
	return encoded, nil
}

func marshalAddresses(addresses []domainmail.Recipient) (string, error) {
	values := make([]string, 0, len(addresses))
	for _, address := range addresses {
		values = append(values, address.Value())
	}
	column, err := json.Marshal(values)
	if err != nil {
		return "", appshared.ErrCacheInvalidData
	}
	return string(column), nil
}

// decodeContact rebuilds a contact from stored text. Every value must already
// be in the form this package wrote, so a row another writer padded, recased,
// reformatted or damaged is refused rather than repaired.
func decodeContact(id, displayName, addresses string) (domainmail.Contact, error) {
	var stored []string
	if err := json.Unmarshal([]byte(addresses), &stored); err != nil || stored == nil {
		return domainmail.Contact{}, fmt.Errorf("invalid cached contact addresses: %w", appshared.ErrCacheInvalidData)
	}
	parsed := make([]domainmail.Recipient, 0, len(stored))
	for _, raw := range stored {
		address, err := domainmail.ParseRecipient(raw)
		if err != nil || address.Value() != raw {
			return domainmail.Contact{}, fmt.Errorf("invalid cached contact address: %w", appshared.ErrCacheInvalidData)
		}
		parsed = append(parsed, address)
	}
	contact, err := domainmail.NewContact(id, displayName, parsed)
	if err != nil || contact.DisplayName() != displayName || len(contact.Addresses()) != len(stored) {
		return domainmail.Contact{}, fmt.Errorf("invalid cached contact: %w", appshared.ErrCacheInvalidData)
	}
	canonical, err := marshalAddresses(contact.Addresses())
	if err != nil || !bytes.Equal([]byte(canonical), []byte(addresses)) {
		return domainmail.Contact{}, fmt.Errorf("non-canonical cached contact addresses: %w", appshared.ErrCacheInvalidData)
	}
	return contact, nil
}
