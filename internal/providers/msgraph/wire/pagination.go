package wire

import (
	"context"
	"encoding/json"

	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

const (
	MaxPaginationPages         = 1000
	MaxPaginationResponseBytes = int(transport.MaxMailPaginationBytes)
)

type PageEnvelope[T any] struct {
	Value    []T     `json:"value"`
	NextLink *string `json:"@odata.nextLink"`
}

type DeltaPageEnvelope[T any] struct {
	Value     []T     `json:"value"`
	NextLink  *string `json:"@odata.nextLink"`
	DeltaLink *string `json:"@odata.deltaLink"`
}

type PaginationBudget struct {
	pages         int
	responseBytes int
	maxPages      int
	maxBytes      int
}

func NewPaginationBudget() PaginationBudget {
	return PaginationBudget{
		maxPages: MaxPaginationPages,
		maxBytes: MaxPaginationResponseBytes,
	}
}

func (b *PaginationBudget) BeginPage() error {
	limit := b.maxPages
	if limit <= 0 {
		limit = MaxPaginationPages
	}
	if b.pages >= limit {
		return transport.ErrPaginationLimitExceeded
	}
	b.pages++
	return nil
}

func (b *PaginationBudget) AddResponseBytes(n int) error {
	limit := b.maxBytes
	if limit <= 0 {
		limit = MaxPaginationResponseBytes
	}
	if n < 0 || n > limit-b.responseBytes {
		return transport.ErrPaginationLimitExceeded
	}
	b.responseBytes += n
	return nil
}

type pageTraversal struct {
	api    *API
	op     transport.ReadOperation
	token  *auth.AccessToken
	budget PaginationBudget
}

func newPageTraversal(api *API, op transport.ReadOperation, token *auth.AccessToken) *pageTraversal {
	return &pageTraversal{
		api:    api,
		op:     op,
		token:  token,
		budget: NewPaginationBudget(),
	}
}

func collectPages[T any, U any](
	ctx context.Context,
	traversal *pageTraversal,
	start transport.URL,
	convert func(T) (U, error),
) ([]U, error) {
	next := start
	seen := map[string]struct{}{}
	collected := []U{}

	for {
		rawURL := next.Raw()
		if _, dup := seen[rawURL]; dup {
			return nil, transport.ErrUnsafeLink
		}
		seen[rawURL] = struct{}{}

		page, err := loadPage[T](ctx, traversal, next)
		if err != nil {
			return nil, err
		}
		for _, rec := range page.Value {
			converted, err := convert(rec)
			if err != nil {
				return nil, err
			}
			collected = append(collected, converted)
		}
		if page.NextLink == nil {
			return collected, nil
		}
		next, err = traversal.api.authority.OpaqueLink(*page.NextLink)
		if err != nil {
			return nil, err
		}
	}
}

func loadPage[T any](
	ctx context.Context,
	traversal *pageTraversal,
	target transport.URL,
) (PageEnvelope[T], error) {
	if err := traversal.budget.BeginPage(); err != nil {
		return PageEnvelope[T]{}, err
	}
	body, err := traversal.api.transport.Get(ctx, traversal.op, target, traversal.token)
	if err != nil {
		return PageEnvelope[T]{}, err
	}
	if err := traversal.budget.AddResponseBytes(len(body)); err != nil {
		return PageEnvelope[T]{}, err
	}
	var page PageEnvelope[T]
	if err := json.Unmarshal(body, &page); err != nil {
		return PageEnvelope[T]{}, transport.ErrInvalidResponse
	}
	if page.Value == nil {
		return PageEnvelope[T]{}, transport.ErrInvalidResponse
	}
	return page, nil
}
