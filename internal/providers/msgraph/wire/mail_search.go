package wire

import (
	"context"
	"encoding/json"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// MessageSearchPage is one validated page of a folder message search.
type MessageSearchPage struct {
	Hits []mail.Message
	// Next is the validated @odata.nextLink, or None on the last page.
	Next shared.Option[string]
}

// SearchMessages fetches one page of the message search of folder.
//
// The first page is the $search URL built from query. Later pages are the
// opaque link a previous page returned, passed back as cursor, and nothing is
// added to it. Both are checked by the Authority, so a link that leaves the
// configured Graph origin is refused before any request is sent.
func (a *API) SearchMessages(
	ctx context.Context,
	folder mail.FolderReference,
	query mail.SearchQuery,
	cursor shared.Option[string],
	token *auth.AccessToken,
) (MessageSearchPage, error) {
	var target transport.URL
	var err error
	if link, ok := cursor.Get(); ok {
		target, err = a.authority.OpaqueLink(link)
	} else {
		target, err = a.authority.FolderSearchMessagesURL(folder.FolderID().Value(), query)
	}
	if err != nil {
		return MessageSearchPage{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadSearchMessages, target, token)
	if err != nil {
		return MessageSearchPage{}, err
	}
	return a.DecodeMessageSearchPage(folder, body)
}

// DecodeMessageSearchPage decodes a Graph message search page through the same
// record decoder as message delta, so a missing or invalid field means unknown
// exactly as in sync. A record that cannot form a message is dropped, as sync
// drops it, and a removal marker is not a hit.
func (a *API) DecodeMessageSearchPage(folder mail.FolderReference, raw []byte) (MessageSearchPage, error) {
	var envelope PageEnvelope[WireMessageChange]
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Value == nil {
		return MessageSearchPage{}, transport.ErrInvalidResponse
	}
	next := shared.None[string]()
	if envelope.NextLink != nil {
		link, err := a.authority.OpaqueLink(*envelope.NextLink)
		if err != nil {
			return MessageSearchPage{}, err
		}
		next = shared.Some(link.Raw())
	}
	hits := make([]mail.Message, 0, len(envelope.Value))
	for _, rec := range envelope.Value {
		change, err := rec.ToDomain()
		if err != nil {
			return MessageSearchPage{}, err
		}
		patch, upsert := change.Upsert()
		if !upsert {
			continue
		}
		if message, complete := patch.CompleteMessage(folder, change.ID()); complete {
			hits = append(hits, message)
		}
	}
	return MessageSearchPage{Hits: hits, Next: next}, nil
}
