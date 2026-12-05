package provider

import (
	"context"
	"encoding/json"
	"strings"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	searchCursorVersion = 1
	// maxSearchOffset bounds the offset a cursor may carry. It is the ceiling
	// the Graph search documents, far above the hits a list ever shows.
	maxSearchOffset = 1000
)

// ewsSearchCursor is the position of the next search page. It holds the next
// offset and the folder it belongs to, and no query text: the caller repeats
// the query with the cursor.
type ewsSearchCursor struct {
	Version  int    `json:"version"`
	FolderID string `json:"folder_id"`
	Offset   int    `json:"offset"`
}

// SearchMessages implements [appmail.MailProvider]. It runs one FindItem with an
// Advanced Query Syntax QueryString over the folder, which returns ids and the
// next offset, then reads the hits' metadata with the same chunked GetItem and
// the same mapper sync uses. The ids are the ids sync stores, and nothing is
// remembered or stored.
//
// A server older than Exchange 2013 refuses the request before it is sent, as
// ErrUnsupportedOperation. Failures are categories, never the server's text.
func (p *Provider) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	cursor domainshared.Option[appmail.SearchCursor],
) (appmail.SearchPage, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return appmail.SearchPage{}, err
	}
	offset := 0
	if c, ok := cursor.Get(); ok {
		if offset, err = decodeSearchCursor(c, folder.FolderID().Value()); err != nil {
			return appmail.SearchPage{}, err
		}
	}
	phrase, ok := wire.AQSPhrase(query.Text())
	if !ok {
		return appmail.SearchPage{}, nil
	}
	page, err := p.searchPage(ctx, session, folder, phrase, offset)
	if err != nil {
		// The transport reports an aborted request as a transport failure. A
		// cancelled search is the caller's choice, not an outage.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return appmail.SearchPage{}, ctxErr
		}
		return appmail.SearchPage{}, err
	}
	return page, nil
}

func (p *Provider) searchPage(
	ctx context.Context,
	session *accountSession,
	folder domainmail.FolderReference,
	phrase string,
	offset int,
) (appmail.SearchPage, error) {
	resp, err := ews.Call[wire.FindItemResponse](ctx, session.ews, wire.FindItem{
		Folders:     wire.FolderIDs{wire.FolderID{ID: folder.FolderID().Value()}},
		Shape:       wire.ItemShape{BaseShape: wire.ShapeIDOnly},
		IndexedPage: &wire.IndexedPageItemView{MaxEntries: appmail.SearchPageSize, Offset: offset},
		Sort:        &wire.FieldOrder{Path: wire.FieldURI{FieldURI: "item:DateTimeReceived"}, Descending: true},
		QueryString: phrase,
	})
	if err != nil {
		return appmail.SearchPage{}, mapSearchError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.SearchPage{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return appmail.SearchPage{}, mapSearchError(msgErr)
	}
	root := msg.RootFolder
	if len(root.Items.Items) > appmail.SearchPageSize {
		return appmail.SearchPage{}, appshared.ErrInvalidResponse
	}
	next, err := nextSearchCursor(root, folder.FolderID().Value(), offset)
	if err != nil {
		return appmail.SearchPage{}, err
	}

	ids := make([]wire.ItemID, 0, len(root.Items.Items))
	seen := make(map[string]bool, len(root.Items.Items))
	for _, it := range root.Items.Items {
		if isMailSyncItem(it) && it.ItemID.ID != "" && !seen[it.ItemID.ID] {
			seen[it.ItemID.ID] = true
			ids = append(ids, wire.ItemID{ID: it.ItemID.ID})
		}
	}
	hits, err := p.searchHits(ctx, session, folder, ids)
	if err != nil {
		return appmail.SearchPage{}, err
	}
	return appmail.SearchPage{Hits: hits, Next: next}, nil
}

// searchHits reads the metadata of ids. A hit that vanished since the search,
// or that cannot form a message, is dropped, as sync drops it.
func (p *Provider) searchHits(
	ctx context.Context,
	session *accountSession,
	folder domainmail.FolderReference,
	ids []wire.ItemID,
) ([]appmail.SearchHit, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	changes, _, err := p.fetchSyncItemMetadata(ctx, session, nil, ids, 0, false)
	if err != nil {
		return nil, err
	}
	hits := make([]appmail.SearchHit, 0, len(changes))
	for _, change := range changes {
		patch, ok := change.Upsert()
		if !ok {
			continue
		}
		if message, complete := patch.CompleteMessage(folder, change.ID()); complete {
			hits = append(hits, appmail.SearchHit{Message: message, Folder: folder})
		}
	}
	return hits, nil
}

// nextSearchCursor is None on the last page. Otherwise the server's
// IndexedPagingOffset must move forward and stay in bounds, or a page that
// repeats would loop the caller.
func nextSearchCursor(root wire.FindItemRoot, folderID string, offset int) (domainshared.Option[appmail.SearchCursor], error) {
	none := domainshared.None[appmail.SearchCursor]()
	if root.Complete() {
		return none, nil
	}
	if root.IndexedPagingOffset <= offset || root.IndexedPagingOffset > maxSearchOffset {
		return none, appshared.ErrInvalidResponse
	}
	encoded, err := json.Marshal(ewsSearchCursor{Version: searchCursorVersion, FolderID: folderID, Offset: root.IndexedPagingOffset})
	if err != nil {
		return none, appshared.ErrInvalidResponse
	}
	return domainshared.Some(appmail.NewSearchCursor(string(encoded))), nil
}

func decodeSearchCursor(cursor appmail.SearchCursor, expectedFolderID string) (int, error) {
	raw := cursor.Value()
	if len(raw) > maxCursorBytes {
		return 0, appshared.ErrResourceLimitExceeded
	}
	var decoded ewsSearchCursor
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return 0, appshared.ErrInvalidResponse
	}
	if decoded.Version != searchCursorVersion || decoded.FolderID != expectedFolderID ||
		decoded.Offset <= 0 || decoded.Offset > maxSearchOffset {
		return 0, appshared.ErrInvalidResponse
	}
	return decoded.Offset, nil
}

// mapSearchError maps a search failure to its category. A query or paging the
// server rejects means it cannot run this search, like a Graph 400.
func mapSearchError(err error) error {
	switch {
	case wire.HasCode(err, wire.CodeQueryFilterTooLong, wire.CodeInvalidIndexedPagingParams, wire.CodeSchemaValidation):
		return appshared.ErrUnsupportedOperation
	case wire.HasCode(err, wire.CodeFolderNotFound):
		return appmail.ErrFolderNotFound
	}
	return mapSessionReadError(err)
}
