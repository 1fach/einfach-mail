package wire

import (
	"context"
	"encoding/json"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// MaxContactPages bounds the pages read for the contacts. A page holds up to
// 100 contacts and a contact with no usable mail address is dropped, so this is
// room for mail.MaxContacts usable contacts among many that are not. A longer
// chain is a misbehaving server.
const MaxContactPages = 50

// wireContact keeps every field raw so one malformed entry can be skipped
// without failing the whole read.
type wireContact struct {
	ID             json.RawMessage `json:"id"`
	DisplayName    json.RawMessage `json:"displayName"`
	EmailAddresses json.RawMessage `json:"emailAddresses"`
}

type wireContactAddress struct {
	Address *string `json:"address"`
}

// ListContacts reads GET /v1.0/me/contacts.
//
// A contact with no usable id, or with no valid mail address, is skipped, an
// address that is not a bare mail address is dropped, and a repeated contact id
// keeps its first entry. The read stops once mail.MaxContacts contacts are
// kept, in the provider's order, without requesting another page. It returns
// transport.ErrPaginationLimitExceeded when the chain has more than
// MaxContactPages pages and transport.ErrUnsafeLink for a link that repeats or
// leaves the Graph origin.
func (a *API) ListContacts(ctx context.Context, token *auth.AccessToken) ([]mail.Contact, error) {
	next, err := a.authority.ContactsURL()
	if err != nil {
		return nil, err
	}
	traversal := newPageTraversal(a, transport.ReadContacts, token)
	traversal.budget.maxPages = MaxContactPages
	seenLinks := map[string]struct{}{}
	seenIDs := map[string]struct{}{}
	contacts := []mail.Contact{}
	for {
		if _, dup := seenLinks[next.Raw()]; dup {
			return nil, transport.ErrUnsafeLink
		}
		seenLinks[next.Raw()] = struct{}{}

		page, err := loadPage[wireContact](ctx, traversal, next)
		if err != nil {
			return nil, err
		}
		for _, entry := range page.Value {
			contact, ok := entry.toDomain()
			if !ok {
				continue
			}
			if _, dup := seenIDs[contact.ID()]; dup {
				continue
			}
			seenIDs[contact.ID()] = struct{}{}
			contacts = append(contacts, contact)
			if len(contacts) == mail.MaxContacts {
				return contacts, nil
			}
		}
		if page.NextLink == nil {
			return contacts, nil
		}
		if next, err = a.authority.OpaqueLink(*page.NextLink); err != nil {
			return nil, err
		}
	}
}

func (w wireContact) toDomain() (mail.Contact, bool) {
	var id string
	if json.Unmarshal(w.ID, &id) != nil {
		return mail.Contact{}, false
	}
	var displayName string
	_ = json.Unmarshal(w.DisplayName, &displayName) // a missing or null name is no name

	var entries []wireContactAddress
	if json.Unmarshal(w.EmailAddresses, &entries) != nil {
		return mail.Contact{}, false
	}
	addresses := make([]mail.Recipient, 0, len(entries))
	for _, entry := range entries {
		if entry.Address == nil {
			continue
		}
		if address, err := mail.ParseRecipient(*entry.Address); err == nil {
			addresses = append(addresses, address)
		}
	}
	contact, err := mail.NewContact(id, displayName, addresses)
	return contact, err == nil
}
