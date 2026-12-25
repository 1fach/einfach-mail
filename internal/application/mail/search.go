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
	// MaxSearchHits bounds cached and server results together.
	MaxSearchHits  = 200
	SearchPageSize = 50
)

// SearchHit is a separate type from a delta change on purpose: a hit never
// reaches the cache, so a server-only hit cannot disturb synchronization state.
type SearchHit struct {
	Message domainmail.Message
	Folder  domainmail.FolderReference
	Cached  bool
}

// SearchCursor is a provider's opaque position in a result set. It can carry
// the query text, so it prints as redacted for every verb.
type SearchCursor struct{ value string }

func NewSearchCursor(value string) SearchCursor { return SearchCursor{value: value} }

func (c SearchCursor) Value() string { return c.value }

func (SearchCursor) String() string { return "SearchCursor(" + domainshared.Redacted + ")" }

func (c SearchCursor) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, c.String()) }

type SearchPage struct {
	Hits []SearchHit
	Next domainshared.Option[SearchCursor]
}

func (p SearchPage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("SearchPage{hits: %d}", len(p.Hits)))
}

// SearchCached is a read: it takes no reservation and writes nothing.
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

// SearchServer labels every hit not cached. MergeSearchHits decides which ones
// the cache already holds. It is a read: it takes no reservation, writes
// nothing, and does not block mail writes.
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

// OpenSearchHit opens a hit the cache does not hold. It calls no cache method
// and takes no reservation. A hit the cache holds opens through OpenMessage.
func (w *MailWorkflow) OpenSearchHit(ctx context.Context, hit SearchHit) (OpenedMessage, error) {
	content, err := w.fetchSearchHitContent(ctx, hit)
	if err != nil {
		return OpenedMessage{}, err
	}
	return OpenedMessage{
		message:    hit.Message,
		body:       PrepareMessageBodyForDisplay(content.Body()),
		recipients: content.Recipients(),
	}, nil
}

// LoadSearchHitHTML fetches the body again, because opening the hit kept
// nothing, and stores nothing.
func (w *MailWorkflow) LoadSearchHitHTML(ctx context.Context, hit SearchHit) (MessageHTMLForDisplay, error) {
	content, err := w.fetchSearchHitContent(ctx, hit)
	if err != nil {
		return MessageHTMLForDisplay{}, err
	}
	return PrepareMessageHTMLForDisplay(content.Body()), nil
}

func (w *MailWorkflow) fetchSearchHitContent(ctx context.Context, hit SearchHit) (domainmail.MessageContent, error) {
	if err := w.ensureFolderAccount(hit.Folder); err != nil {
		return domainmail.MessageContent{}, err
	}
	if hit.Message.Folder() != hit.Folder {
		return domainmail.MessageContent{}, appshared.ErrInvalidResponse
	}
	content, err := w.provider.FetchMessageContent(ctx, hit.Folder, hit.Message.ID())
	if err != nil {
		return domainmail.MessageContent{}, fmt.Errorf("fetch search hit content: %w", err)
	}
	return content, nil
}

// MergeSearchHits keeps a message found by both as cached.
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
