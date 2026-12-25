package calendar

import (
	"errors"
	"strings"
	"testing"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

const badComment = "unsafe\u202etext"

func (h *harness) openResponse(t *testing.T, action string) {
	t.Helper()
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click(action)
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
}

func TestUnsentCommentDoesNotBlockTheResponse(t *testing.T) {
	var request domaincalendar.MeetingResponseRequest
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(r domaincalendar.MeetingResponseRequest) error { request = r; return nil }
	})
	h.openResponse(t, "Accept")
	h.change(func() { h.cal.responder.comment = strings.Repeat("x", 1001); h.cal.responder.send = false })
	h.click("Send response")
	h.waitFor("sent", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseSent })
	if request.SendResponse() || !request.Comment().IsEmpty() || h.provider.Count("RespondToInvitation") != 1 {
		t.Fatalf("send = %t, comment = %q, calls = %d", request.SendResponse(), request.Comment().Value(), h.provider.Count("RespondToInvitation"))
	}
}

func TestInvalidCommentIsSaidUnderTheCommentAndNothingIsSent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.openResponse(t, "Accept")
	h.change(func() { h.cal.responder.comment = badComment })
	h.click("Send response")
	h.waitFor("message", func() bool { return h.tt.HasText("The comment must be plain text of at most 1000 characters.") })
	if h.provider.Count("RespondToInvitation") != 0 {
		t.Fatal("an invalid comment was sent")
	}
	count := 0
	for _, text := range h.tt.Texts() {
		if text == "The comment must be plain text of at most 1000 characters." {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the message is shown %d times, want once", count)
	}
}

func TestTurningOffTellOrganizerClearsARefusedComment(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.openResponse(t, "Accept")
	h.change(func() { h.cal.responder.comment = badComment })
	h.click("Send response")
	h.waitFor("refused", func() bool { return h.cal.responder.commentInvalid() })
	h.clickSwitch("Tell organizer")
	if h.cal.responder.commentInvalid() || h.cal.responder.phase != responseChoosing {
		t.Fatalf("the refusal stays after the comment is dropped: phase %v, err %v", h.cal.responder.phase, h.cal.responder.err)
	}
	h.click("Send response")
	h.waitFor("sent", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseSent })
	if h.provider.Count("RespondToInvitation") != 1 {
		t.Fatalf("calls = %d, want 1", h.provider.Count("RespondToInvitation"))
	}
}

func TestEveryInvalidResponseIsSaidWhateverTheSwitch(t *testing.T) {
	for name, send := range map[string]bool{"told": true, "not told": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
			h.openResponse(t, "Accept")
			h.change(func() {
				h.cal.responder.send = send
				h.cal.responder.phase, h.cal.responder.err = responseInvalid, errors.New("synthetic")
			})
			h.waitFor("message", func() bool { return h.tt.HasText("This response cannot be sent. Check your choices and try again.") })
		})
	}
}

func TestEveryDraftErrorIsSaidOnTheEditor(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.change(func() { h.cal.composer.repeat.choice = repeatWeekly })
	for err := draftMissingSubject; err <= draftAttendeesInvalid; err++ {
		want := draftErrorText(err)
		h.change(func() { h.cal.composer.phase, h.cal.composer.draftErr = phaseInvalidDraft, err })
		h.waitFor("message", func() bool { return h.tt.HasText(want) })
	}
}
