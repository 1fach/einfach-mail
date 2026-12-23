package calendar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// buildResponder builds the response dialog. It cannot be dismissed while an
// answer is in flight, as its outcome must be shown.
func (v *View) buildResponder() {
	r := v.responder
	if r == nil {
		return
	}
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep r.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	modal := ui.Modal(&r.open, func() {
		v.buildResponderBody(r)
	}).Key("event-responder")

	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if modal.Dismissed() && r.inFlight() {
		r.open = true
	}
	if !r.open {
		v.CloseResponder()
	}
}

func (v *View) buildResponderBody(r *responder) {
	ui.Column().Key("responder-body").Style(s.Width(420), s.MaxHeight(composerMaxHeight()), s.Gap(theme.SpaceM)).Children(func() {
		ui.Text("Respond to invitation").Style(s.FontSize(theme.Subtitle()), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
		ui.ScrollView().Key("responder-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("responder-form").Style(s.NoShrink(true), s.Gap(theme.SpaceM)).Children(func() {
				v.buildResponderForm(r)
			})
		})
		v.buildResponderButtons(r)
	})
}

func (v *View) buildResponderForm(r *responder) {
	p := theme.Of()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch r.phase {
	case responseChooseScope:
		ui.Text("This is a repeating invitation. Which part do you want to answer?")
		ui.Row().Key("response-scope").Style(s.Wrap(true), s.Gap(theme.SpaceS)).Children(func() {
			ui.Button("This occurrence").Key("response-scope-occurrence").OnClick(func() { v.chooseResponseScope(scopeOccurrence) })
			ui.Button("Entire series").Key("response-scope-series").OnClick(func() { v.chooseResponseScope(scopeSeries) })
		})
	case responseLoading:
		ui.Row().Key("responder-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
			ui.Spinner().Label("Checking the invitation…")
			ui.Text("Checking the invitation…")
		})
	case responseChoosing, responseInvalid, responseSending:
		v.buildResponseFields(r)
		if r.phase == responseInvalid {
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(responseValidationText(r.err)).Key("responder-validation").Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
		}
		if r.phase == responseSending {
			components.InfoBar(components.InfoBarSpec{
				ID: "responder-status", Tone: theme.ToneInfo, Message: "Sending your response once…",
			})
		}
	}
	if text, tone := r.outcomeText(); text != "" {
		components.InfoBar(components.InfoBarSpec{
			ID: "responder-status", Tone: tone, Message: text, Alert: tone == theme.ToneError,
		})
	}
}

// buildResponseFields builds the answer, the organizer notice and the comment.
func (v *View) buildResponseFields(r *responder) {
	locked := r.inFlight()
	invitation := r.invitation
	subject, _ := invitation.Subject().Get()
	if subject == "" {
		subject = untitledEvent
	}
	ui.Text(subject).Key("responder-subject").Style(s.FontWeight(s.Bold))
	ui.Text(v.invitationTimeRange(invitation)).Key("responder-time")
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if organizer, ok := invitation.Organizer().Get(); ok {
		ui.Text("Organizer: " + participantLabel(organizer)).Key("responder-organizer")
	}
	if r.scope == scopeSeries {
		buildFieldNote("responder-series-note", "Your answer applies to every occurrence of the series.")
	}
	ui.Field("Your response", func() {
		segments := make([]components.PillSegment, len(responseLabels))
		for i, label := range responseLabels {
			segments[i] = components.PillSegment{Label: label, Disabled: locked}
		}
		components.PillSegmented(components.PillSegmentedSpec{
			ID: "responder-action", Label: "Your response", Selected: &r.action, Segments: segments,
		})
	})
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep r.send in a *ui.Signal and pass it
	ui.Checkbox(&r.send, "Send response to organizer").Key("responder-send").Disabled(locked)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.send {
		buildFieldNote("responder-send-note", sendResponseNote)
		ui.Field("Comment (optional)", func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.comment in a *ui.Signal and pass it
			ui.TextInput(&r.comment).
				Placeholder("Add a note for the organizer").Key("responder-comment").Label("Response comment").
				Disabled(locked)
		})
	} else {
		buildFieldNote("responder-silent-note", silentResponseNote)
	}
	if r.decline() {
		buildFieldNote("responder-decline-note", declineNote)
	}
}

func (v *View) buildResponderButtons(r *responder) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.phase == responseChooseScope {
		ui.Row().Key("responder-buttons").Style(s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Key("responder-close").OnClick(v.CloseResponder)
		})
		return
	}
	ui.Row().Key("responder-buttons").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
		closeLabel := "Cancel"
		if r.finished() {
			closeLabel = "Done"
		}
		ui.Button(closeLabel).Key("responder-close").Disabled(r.inFlight()).OnClick(v.CloseResponder)
		if r.phase == responseLoading || r.finished() {
			return
		}
		label := "Send response"
		if r.inFlight() {
			label = "Sending response…"
		}
		ui.PrimaryButton(label).Key("responder-submit").Disabled(!r.canSend()).OnClick(v.SubmitResponse)
	})
}

// invitationTimeRange writes the invitation's local time range in the period's zone.
func (v *View) invitationTimeRange(invitation domaincalendar.VersionedInvitation) string {
	return v.timeRange(invitation.Time())
}
