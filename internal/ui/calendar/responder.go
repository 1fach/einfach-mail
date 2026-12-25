package calendar

import (
	"context"
	"errors"
	"strings"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

type responsePhase int

const (
	responseChooseScope responsePhase = iota
	responseLoading
	responseLoadFailed
	responseChoosing
	responseInvalid
	responseSending
	// responseSent is an answer the server accepted.
	responseSent
	// responseRefused is an answer the server definitely did not apply.
	responseRefused
	responseChanged
	// responseUnknown is an answer the server may have applied.
	responseUnknown
)

// responseActions are in the picker's order.
var responseActions = []domaincalendar.MeetingResponseAction{
	domaincalendar.MeetingResponseAccept,
	domaincalendar.MeetingResponseTentativelyAccept,
	domaincalendar.MeetingResponseDecline,
}

// responseLabels are in responseActions order.
var responseLabels = []string{"Accept", "Tentative", "Decline"}

type responder struct {
	phase  responsePhase
	err    error
	source domaincalendar.Occurrence
	scope  composerScope

	invitation domaincalendar.VersionedInvitation
	// action indexes responseActions.
	action int
	// send says whether the organizer is told.
	send    bool
	comment string

	inputs *responderInputs
}

func newResponder(event domaincalendar.Occurrence, action domaincalendar.MeetingResponseAction) *responder {
	r := &responder{source: event, send: true, phase: responseLoading}
	for i, candidate := range responseActions {
		if candidate == action {
			r.action = i
		}
	}
	if event.IsRecurring() {
		r.phase = responseChooseScope
	}
	return r
}

// inFlight reports whether the answer is being sent, which the dialog and the
// workspace must not abandon.
func (r *responder) inFlight() bool { return r.phase == responseSending }

func (r *responder) decline() bool {
	return responseActions[r.action] == domaincalendar.MeetingResponseDecline
}

func (r *responder) canSend() bool { return r.phase == responseChoosing || r.phase == responseInvalid }

func (r *responder) finished() bool {
	switch r.phase {
	case responseSent, responseRefused, responseChanged, responseUnknown, responseLoadFailed:
		return true
	default:
		return false
	}
}

// commentInvalid reports that the comment is what stopped the response, which
// the Comment row says under itself.
func (r *responder) commentInvalid() bool {
	return r.phase == responseInvalid && errors.Is(r.err, domaincalendar.ErrInvalidResponseComment)
}

func (r *responder) request() (domaincalendar.MeetingResponseRequest, error) {
	// A comment that is not sent is dropped, so it is not checked either.
	var comment domaincalendar.ResponseComment
	if r.send {
		var err error
		if comment, err = domaincalendar.ParseResponseComment(strings.TrimSpace(r.comment)); err != nil {
			return domaincalendar.MeetingResponseRequest{}, err
		}
	}
	return domaincalendar.NewMeetingResponseRequest(r.invitation, responseActions[r.action], r.send, comment)
}

func (v *View) canRespond(event domaincalendar.Occurrence) bool {
	return event.Reference().IsPrimaryCalendar() && v.supports(domainaccount.CalendarActionWriteMeetingInvites) &&
		event.CanRespond() && v.canOpenComposer()
}

func (v *View) OpenResponder(event domaincalendar.Occurrence, action domaincalendar.MeetingResponseAction) {
	v.commit(func() {
		if !v.canRespond(event) {
			return
		}
		r := newResponder(event, action)
		v.openResponder(r)
		if r.phase == responseLoading {
			v.loadInvitation(r)
		}
	})
}

func (v *View) openResponder(r *responder) {
	v.responderID++
	v.responder = r
}

func (v *View) responderFor(id uint64) *responder {
	if v.responder == nil || v.responderID != id {
		return nil
	}
	return v.responder
}

func (v *View) chooseResponseScope(scope composerScope) {
	v.commit(func() {
		r := v.responder
		if r == nil || r.phase != responseChooseScope {
			return
		}
		r.scope, r.phase, r.err = scope, responseLoading, nil
		v.loadInvitation(r)
	})
}

// loadInvitation reads the live invitation, so the answer is bound to the
// version the person is shown.
func (v *View) loadInvitation(r *responder) {
	id, workflow, event, series := v.responderID, v.workflow, r.source, r.scope == scopeSeries
	v.spawn(func(ctx context.Context) func() {
		invitation, err := workflow.LoadVersionedInvitation(ctx, event, series)
		return func() {
			r := v.responderFor(id)
			if r == nil {
				return
			}
			if err != nil {
				r.phase, r.err = responseLoadFailed, err
				return
			}
			r.invitation, r.phase, r.err = invitation, responseChoosing, nil
		}
	})
}

func (v *View) CloseResponder() {
	v.commit(func() {
		if v.responder == nil || v.responder.inFlight() {
			return
		}
		v.responder = nil
	})
}

// SubmitResponse sends the confirmed answer once.
func (v *View) SubmitResponse() {
	v.commit(func() {
		r := v.responder
		if r == nil || !r.canSend() {
			return
		}
		request, err := r.request()
		if err != nil {
			r.phase, r.err = responseInvalid, err
			return
		}
		r.phase, r.err = responseSending, nil
		id, workflow := v.responderID, v.workflow
		v.spawn(func(ctx context.Context) func() {
			outcome, err := workflow.RespondToInvitation(ctx, request)
			return func() {
				if r := v.responderFor(id); r != nil {
					r.applyResponse(err)
				}
				v.afterResponse(outcome, err)
			}
		})
	})
}

func (r *responder) applyResponse(err error) {
	switch {
	case err == nil:
		r.phase, r.err = responseSent, nil
	case errors.Is(err, appcalendar.ErrEventChanged):
		r.phase, r.err = responseChanged, err
	case appshared.OutcomeUnknown(err, appcalendar.ErrResponseOutcomeUnknown):
		r.phase, r.err = responseUnknown, err
	default:
		r.phase, r.err = responseRefused, err
	}
}

// afterResponse syncs after an accepted answer, which the server applies
// afterwards. An uncertain outcome or a changed event blocks writes until every
// synced view syncs again.
func (v *View) afterResponse(outcome appcalendar.ResponseOutcome, err error) {
	switch {
	case err == nil && outcome.NeedsSync:
		v.SyncWriteRequired()
	case errors.Is(err, appcalendar.ErrEventChanged),
		appshared.OutcomeUnknown(err, appcalendar.ErrResponseOutcomeUnknown),
		errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired):
		v.requireAccountSync()
	}
}
