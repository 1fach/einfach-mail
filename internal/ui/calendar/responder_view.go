package calendar

import (
	"github.com/egoist/mygo/ui"

	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// buildResponder builds the response dialog. It cannot be dismissed while an
// answer is in flight, as its outcome must be shown.
func (v *View) buildResponder(c *ui.Context) {
	r := v.responder
	if r == nil {
		return
	}
	modal := ui.Modal(c.Key("event-responder"), &r.open, func() {
		v.buildResponderBody(c, r)
	})
	if modal.Dismissed() && r.inFlight() {
		r.open = true
	}
	if !r.open {
		v.CloseResponder()
	}
}

func (v *View) buildResponderBody(c *ui.Context, r *responder) {
	ui.Column(c.Key("responder-body")).Width(420).MaxHeight(composerMaxHeight(c)).Gap(theme.SpaceM).Children(func() {
		ui.Text(c, "Respond to invitation").FontSize(theme.Subtitle(c)).Bold().Role(ui.RoleHeading).Level(2)
		ui.Scroll(c.Key("responder-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("responder-form")).Shrink(0).Gap(theme.SpaceM).Children(func() {
				v.buildResponderForm(c, r)
			})
		})
		v.buildResponderButtons(c, r)
	})
}

func (v *View) buildResponderForm(c *ui.Context, r *responder) {
	p := theme.Of(c)
	switch r.phase {
	case responseChooseScope:
		ui.Text(c, "This is a repeating invitation. Which part do you want to answer?")
		ui.Row(c.Key("response-scope")).Wrap().Gap(theme.SpaceS).Children(func() {
			ui.Button(c.Key("response-scope-occurrence"), "This occurrence").OnClick(func() { v.chooseResponseScope(scopeOccurrence) })
			ui.Button(c.Key("response-scope-series"), "Entire series").OnClick(func() { v.chooseResponseScope(scopeSeries) })
		})
	case responseLoading:
		ui.Row(c.Key("responder-loading")).Gap(theme.SpaceS).Role(ui.RoleStatus).Children(func() {
			ui.Spinner(c).Label("Checking the invitation…")
			ui.Text(c, "Checking the invitation…")
		})
	case responseChoosing, responseInvalid, responseSending:
		v.buildResponseFields(c, r)
		if r.phase == responseInvalid {
			ui.Text(c.Key("responder-validation"), responseValidationText(r.err)).TextColor(p.Danger.Base).Role(ui.RoleAlert)
		}
		if r.phase == responseSending {
			components.InfoBar(c, components.InfoBarSpec{
				ID: "responder-status", Tone: theme.ToneInfo, Message: "Sending your response once…",
			})
		}
	}
	if text, tone := r.outcomeText(); text != "" {
		components.InfoBar(c, components.InfoBarSpec{
			ID: "responder-status", Tone: tone, Message: text, Alert: tone == theme.ToneError,
		})
	}
}

// buildResponseFields builds the answer, the organizer notice and the comment.
func (v *View) buildResponseFields(c *ui.Context, r *responder) {
	locked := r.inFlight()
	invitation := r.invitation
	subject, _ := invitation.Subject().Get()
	if subject == "" {
		subject = untitledEvent
	}
	ui.Text(c.Key("responder-subject"), subject).Bold()
	ui.Text(c.Key("responder-time"), v.invitationTimeRange(invitation))
	if organizer, ok := invitation.Organizer().Get(); ok {
		ui.Text(c.Key("responder-organizer"), "Organizer: "+participantLabel(organizer))
	}
	if r.scope == scopeSeries {
		buildFieldNote(c, "responder-series-note", "Your answer applies to every occurrence of the series.")
	}
	ui.Field(c, "Your response", func() {
		segments := make([]components.PillSegment, len(responseLabels))
		for i, label := range responseLabels {
			segments[i] = components.PillSegment{Label: label, Disabled: locked}
		}
		components.PillSegmented(c, components.PillSegmentedSpec{
			ID: "responder-action", Label: "Your response", Selected: &r.action, Segments: segments,
		})
	})
	ui.Checkbox(c.Key("responder-send"), &r.send, "Send response to organizer").Disabled(locked)
	if r.send {
		buildFieldNote(c, "responder-send-note", sendResponseNote)
		ui.Field(c, "Comment (optional)", func() {
			ui.TextInput(c.Key("responder-comment"), &r.comment).Label("Response comment").
				Placeholder("Add a note for the organizer").Disabled(locked)
		})
	} else {
		buildFieldNote(c, "responder-silent-note", silentResponseNote)
	}
	if r.decline() {
		buildFieldNote(c, "responder-decline-note", declineNote)
	}
}

func (v *View) buildResponderButtons(c *ui.Context, r *responder) {
	if r.phase == responseChooseScope {
		ui.Row(c.Key("responder-buttons")).Justify(ui.End).Children(func() {
			ui.Button(c.Key("responder-close"), "Cancel").OnClick(v.CloseResponder)
		})
		return
	}
	ui.Row(c.Key("responder-buttons")).Wrap().Gap(theme.SpaceS).Justify(ui.End).Children(func() {
		closeLabel := "Cancel"
		if r.finished() {
			closeLabel = "Done"
		}
		ui.Button(c.Key("responder-close"), closeLabel).Disabled(r.inFlight()).OnClick(v.CloseResponder)
		if r.phase == responseLoading || r.finished() {
			return
		}
		label := "Send response"
		if r.inFlight() {
			label = "Sending response…"
		}
		ui.PrimaryButton(c.Key("responder-submit"), label).Disabled(!r.canSend()).OnClick(v.SubmitResponse)
	})
}

// invitationTimeRange writes the invitation's local time range in the period's zone.
func (v *View) invitationTimeRange(invitation domaincalendar.VersionedInvitation) string {
	return v.timeRange(invitation.Time())
}
