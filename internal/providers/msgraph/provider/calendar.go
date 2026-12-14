package provider

import (
	"context"
	"errors"
	"fmt"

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

// ListCalendars discovers the mailbox's calendars with a safe, bounded read.
func (p *Provider) ListCalendars(
	ctx context.Context,
	accountID shared.AccountID,
) ([]domaincalendar.Calendar, error) {
	return runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) ([]domaincalendar.Calendar, error) {
		return p.api.ListCalendars(opCtx, accountID, token)
	})
}

// requirePrimaryCalendar refuses a write that names a secondary calendar. Event
// writes address events by id and would reach any calendar, so a secondary view
// is stopped here before any request.
func requirePrimaryCalendar(view domaincalendar.ViewReference) error {
	if !view.IsPrimaryCalendar() {
		return appshared.ErrUnsupportedOperation
	}
	return nil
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

// CalendarOnlineMeetingSupport reads whether the primary calendar lets the
// signed-in user add an online meeting, and with which provider by default.
func (p *Provider) CalendarOnlineMeetingSupport(
	ctx context.Context,
	accountID shared.AccountID,
) (domaincalendar.OnlineMeetingSupport, error) {
	return runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.OnlineMeetingSupport, error) {
		return p.api.CalendarOnlineMeetingSupport(opCtx, token)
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
	if err := requirePrimaryCalendar(creation.View()); err != nil {
		return domaincalendar.Occurrence{}, err
	}
	asksForMeeting := creation.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn
	occurrence, err := runCalendarOp(ctx, p, creation.View().AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.Occurrence, error) {
		return p.api.CreateCalendarEvent(opCtx, creation, token)
	})
	return occurrence, markOnlineMeetingRejection(err, appcalendar.ErrEventCreationRejected, asksForMeeting)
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
	if err := requirePrimaryCalendar(event.Reference()); err != nil {
		return domaincalendar.VersionedEvent{}, err
	}
	return runCalendarOp(ctx, p, event.Reference().AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.VersionedEvent, error) {
		return p.api.LoadVersionedCalendarEvent(opCtx, event, token)
	})
}

// UpdateEvent verifies changeKey and sends a minimal PATCH without retrying.
func (p *Provider) UpdateEvent(
	ctx context.Context,
	update domaincalendar.EventUpdate,
) (domaincalendar.Occurrence, error) {
	if err := requirePrimaryCalendar(update.Source().Occurrence().Reference()); err != nil {
		return domaincalendar.Occurrence{}, err
	}
	accountID := update.Source().Occurrence().Reference().AccountID()
	asksForMeeting := update.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn
	occurrence, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.Occurrence, error) {
		return p.api.UpdateCalendarEvent(opCtx, update, token)
	})
	return occurrence, markOnlineMeetingRejection(err, appcalendar.ErrEventUpdateRejected, asksForMeeting)
}

// DeleteEvent verifies changeKey and deletes the event with If-Match without retrying.
func (p *Provider) DeleteEvent(
	ctx context.Context,
	event domaincalendar.VersionedEvent,
) error {
	if err := requirePrimaryCalendar(event.Occurrence().Reference()); err != nil {
		return err
	}
	accountID := event.Occurrence().Reference().AccountID()
	_, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.DeleteCalendarEvent(opCtx, event, token)
	})
	return err
}

// CreateRecurringEvent creates a recurring series with transactionId without retrying.
func (p *Provider) CreateRecurringEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	if err := requirePrimaryCalendar(creation.View()); err != nil {
		return domaincalendar.SeriesMaster{}, err
	}
	asksForMeeting := creation.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn
	master, err := runCalendarOp(ctx, p, creation.View().AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.SeriesMaster, error) {
		return p.api.CreateRecurringCalendarEvent(opCtx, creation, token)
	})
	return master, markOnlineMeetingRejection(err, appcalendar.ErrEventCreationRejected, asksForMeeting)
}

// RecoverRecurringEventCreation resolves an unresolved recurring creation using Graph's transactionId.
func (p *Provider) RecoverRecurringEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	return p.CreateRecurringEvent(ctx, creation)
}

// LoadVersionedSeriesMaster loads a series master's editable fields and provider changeKey.
func (p *Provider) LoadVersionedSeriesMaster(
	ctx context.Context,
	view domaincalendar.ViewReference,
	masterID shared.EventID,
) (domaincalendar.VersionedSeriesMaster, error) {
	if err := requirePrimaryCalendar(view); err != nil {
		return domaincalendar.VersionedSeriesMaster{}, err
	}
	return runCalendarOp(ctx, p, view.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.VersionedSeriesMaster, error) {
		return p.api.LoadVersionedSeriesMaster(opCtx, view, masterID, token)
	})
}

// UpdateSeriesMaster verifies changeKey and sends a minimal PATCH without retrying.
func (p *Provider) UpdateSeriesMaster(
	ctx context.Context,
	update domaincalendar.SeriesMasterUpdate,
) (domaincalendar.SeriesMaster, error) {
	if err := requirePrimaryCalendar(update.Source().Master().Reference()); err != nil {
		return domaincalendar.SeriesMaster{}, err
	}
	accountID := update.Source().Master().Reference().AccountID()
	asksForMeeting := update.Draft().OnlineMeeting().Kind() == domaincalendar.OnlineMeetingOn
	master, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.SeriesMaster, error) {
		return p.api.UpdateSeriesMaster(opCtx, update, token)
	})
	return master, markOnlineMeetingRejection(err, appcalendar.ErrEventUpdateRejected, asksForMeeting)
}

// DeleteSeriesMaster verifies changeKey and deletes the whole series with If-Match without retrying.
func (p *Provider) DeleteSeriesMaster(
	ctx context.Context,
	master domaincalendar.VersionedSeriesMaster,
) error {
	if err := requirePrimaryCalendar(master.Master().Reference()); err != nil {
		return err
	}
	accountID := master.Master().Reference().AccountID()
	_, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.DeleteSeriesMaster(opCtx, master, token)
	})
	return err
}

// LoadVersionedInvitation reads a meeting invitation, or the series master of a
// recurring one, with its changeKey.
func (p *Provider) LoadVersionedInvitation(
	ctx context.Context,
	view domaincalendar.ViewReference,
	eventID shared.EventID,
	seriesMaster bool,
) (domaincalendar.VersionedInvitation, error) {
	if err := requirePrimaryCalendar(view); err != nil {
		return domaincalendar.VersionedInvitation{}, err
	}
	return runCalendarOp(ctx, p, view.AccountID(), func(opCtx context.Context, token *auth.AccessToken) (domaincalendar.VersionedInvitation, error) {
		return p.api.LoadVersionedInvitation(opCtx, view, eventID, seriesMaster, token)
	})
}

// RespondToInvitation rechecks the invitation's changeKey and answers it once
// without retrying.
func (p *Provider) RespondToInvitation(
	ctx context.Context,
	request domaincalendar.MeetingResponseRequest,
) error {
	if err := requirePrimaryCalendar(request.Invitation().View()); err != nil {
		return err
	}
	accountID := request.Invitation().View().AccountID()
	_, err := runCalendarOp(ctx, p, accountID, func(opCtx context.Context, token *auth.AccessToken) (struct{}, error) {
		return struct{}{}, p.api.RespondToInvitation(opCtx, request, token)
	})
	return err
}

// markOnlineMeetingRejection tags a proven rejection of a write that asked for
// an online meeting, so the user can retry without one. Graph reports a tenant
// policy refusal as a plain 4xx, so the request is the only evidence of the
// cause. Every other error passes through unchanged.
func markOnlineMeetingRejection(err, rejection error, asksForMeeting bool) error {
	if err != nil && asksForMeeting && errors.Is(err, rejection) {
		return fmt.Errorf("%w: %w", err, appcalendar.ErrOnlineMeetingRejected)
	}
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
	case errors.Is(err, transport.ErrCalendarNotFound):
		return appcalendar.ErrCalendarNotFound
	case errors.Is(err, transport.ErrCalendarEventCreationRejected):
		return appcalendar.ErrEventCreationRejected
	case errors.Is(err, transport.ErrCalendarEventCreationOutcomeUnknown):
		return appcalendar.ErrCreationOutcomeUnknown
	case errors.Is(err, transport.ErrCalendarEventUpdateRejected):
		return appcalendar.ErrEventUpdateRejected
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
	case errors.Is(err, transport.ErrCalendarEventNotRespondable):
		return appcalendar.ErrEventNotRespondable
	case errors.Is(err, transport.ErrCalendarEventResponseRejected):
		return appcalendar.ErrEventResponseRejected
	case errors.Is(err, transport.ErrCalendarEventResponseOutcomeUnknown):
		return appcalendar.ErrResponseOutcomeUnknown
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
