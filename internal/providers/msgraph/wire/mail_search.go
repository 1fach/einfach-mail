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
		target, err = a.authority.SearchOpaqueLink(link)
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
	page, err := a.DecodeMessageSearchPage(folder, body)
	if err != nil || len(page.Hits) == 0 {
		return page, err
	}
	// The id translation is bounded by the page the request asked for. Only the
	// response size cap limits what a server sends, and the workflow refuses a
	// page of more hits anyway, so no id of an oversized page is sent.
	if len(page.Hits) > transport.SearchPageSize {
		return MessageSearchPage{}, transport.ErrInvalidResponse
	}
	page.Hits, err = a.immutableSearchHits(ctx, folder, page.Hits, token)
	if err != nil {
		return MessageSearchPage{}, err
	}
	return page, nil
}

// immutableSearchHits gives each hit the immutable id sync stores for the same
// message. Graph answers $search with REST ids whatever Prefer says, and a hit
// whose id differs from the cached one would show twice, so one
// translateExchangeIds request converts the whole page. The request carries
// ids only, never the query. Any answer that is not exactly one target per
// requested id fails the page: a guessed id would merge the wrong message.
func (a *API) immutableSearchHits(
	ctx context.Context,
	folder mail.FolderReference,
	hits []mail.Message,
	token *auth.AccessToken,
) ([]mail.Message, error) {
	ids := make([]string, 0, len(hits))
	requested := make(map[string]bool, len(hits))
	for _, hit := range hits {
		if id := hit.ID().Value(); !requested[id] {
			requested[id] = true
			ids = append(ids, id)
		}
	}
	target, err := a.authority.TranslateExchangeIDsURL()
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(translateExchangeIDsRequest{
		InputIDs: ids, SourceIDType: "restId", TargetIDType: "restImmutableEntryId",
	})
	if err != nil {
		return nil, transport.ErrInvalidResponse
	}
	raw, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostTranslateExchangeIDs, URL: target, Body: payload,
	}, token)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Value []struct {
			SourceID string `json:"sourceId"`
			TargetID string `json:"targetId"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || len(answer.Value) != len(ids) {
		return nil, transport.ErrInvalidResponse
	}
	immutable := make(map[string]shared.MessageID, len(ids))
	for _, item := range answer.Value {
		id, err := shared.NewMessageID(item.TargetID)
		_, repeated := immutable[item.SourceID]
		if err != nil || !requested[item.SourceID] || repeated {
			return nil, transport.ErrInvalidResponse
		}
		immutable[item.SourceID] = id
	}
	translated := make([]mail.Message, len(hits))
	for i, hit := range hits {
		translated[i] = mail.NewMessage(folder, immutable[hit.ID().Value()], hit.Metadata())
	}
	return translated, nil
}

type translateExchangeIDsRequest struct {
	InputIDs     []string `json:"inputIds"`
	SourceIDType string   `json:"sourceIdType"`
	TargetIDType string   `json:"targetIdType"`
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
		link, err := a.authority.SearchOpaqueLink(*envelope.NextLink)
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
