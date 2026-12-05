package mail

import (
	"context"
	"fmt"
	"slices"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	// MaxSearchHits is the most hits one search shows, cached and server
	// results together.
	MaxSearchHits = 200
	// SearchPageSize is the most hits one provider request returns.
	SearchPageSize = 50
)

// SearchHit is one message a search found.
//
// It is a separate type from a delta change on purpose: a hit never reaches
// the cache, so a server-only hit cannot disturb synchronization state.
type SearchHit struct {
	Message domainmail.Message
	Folder  domainmail.FolderReference
	// Cached is whether the local cache holds the message. A hit the server
	// found and the cache lacks is not cached.
	Cached bool
}

// SearchCursor is a provider's opaque position in a result set. It can carry
// the query text, so it prints as redacted for every verb.
type SearchCursor struct{ value string }

// NewSearchCursor wraps a provider-issued position.
func NewSearchCursor(value string) SearchCursor { return SearchCursor{value: value} }

// Value returns the provider-issued position.
func (c SearchCursor) Value() string { return c.value }

func (SearchCursor) String() string { return "SearchCursor(" + domainshared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (c SearchCursor) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, c.String()) }

// SearchPage is one provider page of hits and the cursor of the next page, if any.
type SearchPage struct {
	Hits []SearchHit
	Next domainshared.Option[SearchCursor]
}

// Format prints the redacted form for every verb.
func (p SearchPage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("SearchPage{hits: %d}", len(p.Hits)))
}

// SearchCached searches the cached messages of folder, newest first, up to
// MaxSearchHits. It is a read: it takes no reservation and writes nothing.
func (w *MailWorkflow) SearchCached(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
) ([]SearchHit, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return nil, err
	}
	messages, err := w.cache.SearchMessages(ctx, folder, query, MaxSearchHits)
	if err != nil {
		return nil, fmt.Errorf("search cached messages: %w", err)
	}
	hits := make([]SearchHit, 0, len(messages))
	for _, message := range messages {
		hits = append(hits, SearchHit{Message: message, Folder: folder, Cached: true})
	}
	return hits, nil
}

// SearchServer asks the provider for one page of hits in folder. cursor is None
// for the first page. Every hit is labelled not cached: MergeSearchHits decides
// which ones the cache already holds.
//
// It returns appshared.ErrUnsupportedOperation when the account does not
// declare domainaccount.MailActionSearchServer. It is a read: it takes no
// reservation, writes nothing, and does not block mail writes.
func (w *MailWorkflow) SearchServer(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	cursor domainshared.Option[SearchCursor],
) (SearchPage, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return SearchPage{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSearchServer); err != nil {
		return SearchPage{}, err
	}
	page, err := w.provider.SearchMessages(ctx, folder, query, cursor)
	if err != nil {
		return SearchPage{}, fmt.Errorf("search server: %w", err)
	}
	if len(page.Hits) > SearchPageSize {
		return SearchPage{}, appshared.ErrInvalidResponse
	}
	for i := range page.Hits {
		hit := &page.Hits[i]
		if hit.Folder != folder || hit.Message.Folder() != folder {
			return SearchPage{}, appshared.ErrInvalidResponse
		}
		hit.Cached = false
	}
	return page, nil
}

// MergeSearchHits joins cached and server hits into one list, newest first and
// at most MaxSearchHits long. A message found by both stays cached.
func MergeSearchHits(cached, server []SearchHit) []SearchHit {
	merged := make([]SearchHit, 0, len(cached)+len(server))
	seen := make(map[domainshared.MessageID]bool, len(cached)+len(server))
	for _, hit := range slices.Concat(cached, server) {
		id := hit.Message.ID()
		if seen[id] {
			continue
		}
		seen[id] = true
		merged = append(merged, hit)
	}
	slices.SortStableFunc(merged, func(a, b SearchHit) int {
		return b.Message.Metadata().ReceivedAt().Compare(a.Message.Metadata().ReceivedAt())
	})
	if len(merged) > MaxSearchHits {
		merged = merged[:MaxSearchHits]
	}
	return merged
}
