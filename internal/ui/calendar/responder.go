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

// responsePhase is where the response dialog is in answering one invitation.
type responsePhase int

const (
	// responseChooseScope asks whether to answer one occurrence or the series.
	responseChooseScope responsePhase = iota
	// responseLoading reads the live invitation and its version.
	responseLoading
	responseLoadFailed
	// responseChoosing waits for the person to confirm an answer.
	responseChoosing
	responseInvalid
	responseSending
	// responseSent is an answer the server accepted; the views sync next.
	responseSent
	// responseRefused is an answer the server definitely did not apply.
	responseRefused
	// responseChanged is an invitation that changed after it was loaded.
	responseChanged
	// responseUnknown is an answer the server may have applied.
	responseUnknown
)

// responseActions are the answers, in the order of the dialog's picker.
var responseActions = []domaincalendar.MeetingResponseAction{
	domaincalendar.MeetingResponseAccept,
	domaincalendar.MeetingResponseTentativelyAccept,
	domaincalendar.MeetingResponseDecline,
}

// responseLabels are the picker's segments, in responseActions order.
var responseLabels = []string{"Accept", "Tentative", "Decline"}

// responder is the response dialog's model: one answer to one invitation.
type responder struct {
	phase  responsePhase
	err    error
	source domaincalendar.Occurrence
	scope  composerScope

	invitation domaincalendar.VersionedInvitation
	// action indexes responseActions, as the picker does.
	action int
	// send says whether the organizer is told, and comment goes with it.
	send    bool
	comment string

	// inputs are the signals of the dialog's controls, made by form.
	inputs *responderInputs
}

// newResponder opens the dialog for event with action selected. A repeating
// event first asks which part to answer.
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

// decline reports whether the picker is on Decline.
func (r *responder) decline() bool {
	return responseActions[r.action] == domaincalendar.MeetingResponseDecline
}

// canSend reports whether the confirm button is enabled.
func (r *responder) canSend() bool { return r.phase == responseChoosing || r.phase == responseInvalid }

// finished reports whether the dialog shows an outcome and no controls.
func (r *responder) finished() bool {
	switch r.phase {
	case responseSent, responseRefused, responseChanged, responseUnknown, responseLoadFailed:
		return true
	default:
		return false
	}
}

// request builds the answer the form describes.
func (r *responder) request() (domaincalendar.MeetingResponseRequest, error) {
	comment, err := domaincalendar.ParseResponseComment(strings.TrimSpace(r.comment))
	if err != nil {
		return domaincalendar.MeetingResponseRequest{}, err
	}
	if !r.send {
		comment = domaincalendar.ResponseComment{}
	}
	return domaincalendar.NewMeetingResponseRequest(r.invitation, responseActions[r.action], r.send, comment)
}

// canRespond reports whether the answer buttons are enabled for event: the
// account answers invitations, the event is an open invitation, and no other
// dialog or sync holds the view.
func (v *View) canRespond(event domaincalendar.Occurrence) bool {
	return event.Reference().IsPrimaryCalendar() && v.supports(domainaccount.CalendarActionWriteMeetingInvites) &&
		event.CanRespond() && v.canOpenComposer()
}

// OpenResponder opens the response dialog for event with action selected.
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

// responderFor returns the open dialog when it is the one with id.
func (v *View) responderFor(id uint64) *responder {
	if v.responder == nil || v.responderID != id {
		return nil
	}
	return v.responder
}

// chooseResponseScope continues a repeating invitation's dialog with the part
// the person chose to answer.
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

// CloseResponder closes the dialog unless an answer is in flight.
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

// applyResponse shows the outcome of the answer request.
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
// afterwards, and blocks writes when the outcome is uncertain or the event
// changed, until every synced view syncs again.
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
