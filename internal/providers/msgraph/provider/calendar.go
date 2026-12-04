package provider

import (
	"context"
	"errors"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

// CalendarCapabilities returns full calendar capabilities for Microsoft Graph.
func (p *Provider) CalendarCapabilities(context.Context) (domainaccount.CalendarCapabilities, error) {
	return domainaccount.FullCalendarCapabilities(), nil
}

// CalendarSyncStrategy returns SyncByDelta for Microsoft Graph.
func (p *Provider) CalendarSyncStrategy(context.Context) (appcalendar.SyncStrategy, error) {
	return appcalendar.SyncByDelta, nil
}

// CalendarDeltaPage loads one calendarView/delta page or reset signal.
func (p *Provider) CalendarDeltaPage(
	ctx context.Context,
	view domaincalendar.ViewReference,
	continuation shared.Option[domaincalendar.DeltaLink],
) (appcalendar.DeltaResponse, error) {
	return runCalendarOp(ctx, p, view.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (appcalendar.DeltaResponse, error) {
		req := wire.InitialCalendarDeltaRequest()
		if link, ok := continuation.Get(); ok {
			req = wire.ContinueCalendarDeltaRequest(link)
		}
		resp, err := p.api.CalendarDeltaPage(opCtx, view, req, token)
		if err != nil {
			return appcalendar.DeltaResponse{}, err
		}
		if resp.IsReset {
			return appcalendar.NewDeltaResetResponse(resp.ResetLink, resp.ResponseBytes), nil
		}
		return appcalendar.NewDeltaPageResponse(resp.Page, resp.ResponseBytes), nil
	})
}

// CalendarViewSnapshot is unsupported by Microsoft Graph (which uses SyncByDelta).
func (p *Provider) CalendarViewSnapshot(
	context.Context,
	domaincalendar.ViewReference,
) (appcalendar.SnapshotResponse, error) {
	return appcalendar.SnapshotResponse{}, appshared.ErrUnsupportedOperation
}

// CreateEvent creates a one-off timed event with transactionId without retrying.
func (p *Provider) CreateEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	return runCalendarOp(ctx, p, creation.View().AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.Occurrence, error) {
		return p.api.CreateCalendarEvent(opCtx, creation, token)
	})
}

// RecoverEventCreation resolves an unresolved event creation using Graph's transactionId.
func (p *Provider) RecoverEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	return p.CreateEvent(ctx, creation)
}

// LoadVersionedEvent loads an event's editable fields and provider changeKey.
func (p *Provider) LoadVersionedEvent(
	ctx context.Context,
	event domaincalendar.Occurrence,
) (domaincalendar.VersionedEvent, error) {
	return runCalendarOp(ctx, p, event.Reference().AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.VersionedEvent, error) {
		return p.api.LoadVersionedCalendarEvent(opCtx, event, token)
	})
}

// UpdateEvent verifies changeKey and sends a minimal PATCH without retrying.
func (p *Provider) UpdateEvent(
	ctx context.Context,
	update domaincalendar.EventUpdate,
) (domaincalendar.Occurrence, error) {
	accountID := update.Source().Occurrence().Reference().AccountID()
	return runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.Occurrence, error) {
		return p.api.UpdateCalendarEvent(opCtx, update, token)
	})
}

// DeleteEvent verifies changeKey and deletes the event with If-Match without retrying.
func (p *Provider) DeleteEvent(
	ctx context.Context,
	event domaincalendar.VersionedEvent,
) error {
	accountID := event.Occurrence().Reference().AccountID()
	_, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.DeleteCalendarEvent(opCtx, event, token)
	})
	return err
}

func runCalendarOp[T any](
	ctx context.Context,
	p *Provider,
	accountID shared.AccountID,
	op func(opCtx context.Context, token *auth.AccessToken) (T, error),
) (T, error) {
	return runTokenOp(ctx, p, accountID, mapCalendarAccessTokenError, mapCalendarGraphError, op)
}

func mapCalendarAccessTokenError(err error) error {
	switch {
	case errors.Is(err, auth.ErrSignInRequired),
		errors.Is(err, auth.ErrSignInExpired),
		errors.Is(err, auth.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, auth.ErrAccountMismatch):
		return appshared.ErrAccountMismatch
	case errors.Is(err, auth.ErrAccessDenied):
		return appshared.ErrAccessDenied
	default:
		return appshared.ErrServiceUnavailable
	}
}

func mapCalendarGraphError(err error) error {
	var rlErr *transport.RateLimitError
	if errors.As(err, &rlErr) {
		return &appshared.RateLimitedError{RetryAfter: rlErr.RetryAfter}
	}
	switch {
	case errors.Is(err, transport.ErrAccessTokenRejected):
		return appshared.ErrSignInRequired
	case errors.Is(err, transport.ErrAccessDenied):
		return appshared.ErrAccessDenied
	case errors.Is(err, transport.ErrDeltaCursorRejected):
		return appshared.ErrDeltaCursorRejected
	case errors.Is(err, transport.ErrCalendarEventCreationRejected):
		return appcalendar.ErrEventCreationRejected
	case errors.Is(err, transport.ErrCalendarEventCreationOutcomeUnknown):
		return appcalendar.ErrCreationOutcomeUnknown
	case errors.Is(err, transport.ErrCalendarEventNotEditable):
		return appcalendar.ErrEventNotEditable
	case errors.Is(err, transport.ErrCalendarEventChanged):
		return appcalendar.ErrEventChanged
	case errors.Is(err, transport.ErrCalendarEventUpdateOutcomeUnknown):
		return appcalendar.ErrUpdateOutcomeUnknown
	case errors.Is(err, transport.ErrCalendarEventDeletionRejected):
		return appcalendar.ErrEventDeletionRejected
	case errors.Is(err, transport.ErrCalendarEventDeletionOutcomeUnknown):
		return appcalendar.ErrDeleteOutcomeUnknown
	case errors.Is(err, transport.ErrResponseTooLarge),
		errors.Is(err, transport.ErrPaginationLimitExceeded):
		return appshared.ErrResourceLimitExceeded
	case errors.Is(err, transport.ErrInvalidResponse),
		errors.Is(err, transport.ErrUnsafeLink),
		errors.Is(err, transport.ErrInvalidRecord):
		return appshared.ErrInvalidResponse
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return appshared.ErrServiceUnavailable
	}
}
