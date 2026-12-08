package wire

import (
	"context"
	"encoding/json"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// wireFolderDelta is one record of a Graph mailFolder delta page: a folder with
// its current fields, or a deletion marked by @removed.
type wireFolderDelta struct {
	ID              *string          `json:"id"`
	DisplayName     *string          `json:"displayName"`
	ParentFolderID  *string          `json:"parentFolderId"`
	IsHidden        bool             `json:"isHidden"`
	UnreadItemCount json.RawMessage  `json:"unreadItemCount"`
	Removed         *json.RawMessage `json:"@removed"`
}

func (r wireFolderDelta) toDomain() (mail.FolderDeltaChange, error) {
	if r.ID == nil {
		return mail.FolderDeltaChange{}, transport.ErrInvalidResponse
	}
	id, err := shared.NewFolderID(*r.ID)
	if err != nil {
		return mail.FolderDeltaChange{}, transport.ErrInvalidRecord
	}
	if r.Removed != nil {
		return mail.NewFolderDeltaRemovedChange(id), nil
	}
	if r.DisplayName == nil {
		return mail.FolderDeltaChange{}, transport.ErrInvalidResponse
	}
	parent := shared.None[shared.FolderID]()
	if r.ParentFolderID != nil && *r.ParentFolderID != "" {
		parentID, err := shared.NewFolderID(*r.ParentFolderID)
		if err != nil {
			return mail.FolderDeltaChange{}, transport.ErrInvalidRecord
		}
		parent = shared.Some(parentID)
	}
	change, err := mail.NewFolderDeltaUpsertChange(
		id, parent, *r.DisplayName, parseUnreadCountOrUnknown(r.UnreadItemCount), r.IsHidden,
	)
	if err != nil {
		return mail.FolderDeltaChange{}, transport.ErrInvalidRecord
	}
	return change, nil
}

// FolderDelta reads one complete folder hierarchy delta round: every page from
// the initial query, or from the saved delta link when continuation is present.
//
// Pages are bounded by the pagination budget and must not repeat a link. Every
// page carries exactly one of @odata.nextLink and @odata.deltaLink, both checked
// against the folder delta path on the pinned origin, and the last page carries
// the delta link that starts the next round.
func (a *API) FolderDelta(
	ctx context.Context,
	continuation shared.Option[mail.FolderDeltaCursor],
	token *auth.AccessToken,
) (mail.FolderDeltaRound, error) {
	op := transport.FolderDeltaInitial
	next, err := a.authority.FolderDeltaURL()
	cursor, resuming := continuation.Get()
	if resuming {
		op = transport.FolderDeltaContinuation
		next, err = a.authority.FolderDeltaContinuationURL(cursor.DeltaLink().Value())
	}
	if err != nil {
		return mail.FolderDeltaRound{}, err
	}

	budget := NewPaginationBudget()
	seen := map[string]struct{}{}
	changes := []mail.FolderDeltaChange{}
	for {
		if _, repeated := seen[next.Raw()]; repeated {
			return mail.FolderDeltaRound{}, transport.ErrUnsafeLink
		}
		seen[next.Raw()] = struct{}{}
		if err := budget.BeginPage(); err != nil {
			return mail.FolderDeltaRound{}, err
		}
		body, err := a.transport.GetFolderDelta(ctx, op, next, token)
		if err != nil {
			return mail.FolderDeltaRound{}, err
		}
		if err := budget.AddResponseBytes(len(body)); err != nil {
			return mail.FolderDeltaRound{}, err
		}
		var page DeltaPageEnvelope[wireFolderDelta]
		if err := json.Unmarshal(body, &page); err != nil || page.Value == nil {
			return mail.FolderDeltaRound{}, transport.ErrInvalidResponse
		}
		for _, record := range page.Value {
			change, err := record.toDomain()
			if err != nil {
				return mail.FolderDeltaRound{}, err
			}
			changes = append(changes, change)
		}

		switch {
		case page.NextLink != nil && page.DeltaLink == nil:
			next, err = a.authority.FolderDeltaContinuationURL(*page.NextLink)
			if err != nil {
				return mail.FolderDeltaRound{}, err
			}
		case page.NextLink == nil && page.DeltaLink != nil:
			done, err := a.authority.FolderDeltaContinuationURL(*page.DeltaLink)
			if err != nil {
				return mail.FolderDeltaRound{}, err
			}
			return mail.NewFolderDeltaRound(changes, mail.NewDeltaLink(done.Raw()), !resuming), nil
		default:
			return mail.FolderDeltaRound{}, transport.ErrInvalidResponse
		}
	}
}

// FolderUnreadCount reads one folder's current unread count. An absent or
// out-of-range count is None, as in a folder listing.
func (a *API) FolderUnreadCount(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) (shared.Option[mail.UnreadCount], error) {
	target, err := a.authority.FolderUnreadURL(folder.FolderID().Value())
	if err != nil {
		return shared.None[mail.UnreadCount](), err
	}
	body, err := a.transport.Get(ctx, transport.ReadFolderUnread, target, token)
	if err != nil {
		return shared.None[mail.UnreadCount](), err
	}
	var record struct {
		UnreadItemCount json.RawMessage `json:"unreadItemCount"`
	}
	if err := json.Unmarshal(body, &record); err != nil {
		return shared.None[mail.UnreadCount](), transport.ErrInvalidResponse
	}
	return parseUnreadCountOrUnknown(record.UnreadItemCount), nil
}
