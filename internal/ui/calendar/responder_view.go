package calendar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// responderInputs are the signals the response dialog's controls hold, kept in
// line with the responder's fields as composerInputs are.
type responderInputs struct {
	action  *ui.Signal[int]
	send    *ui.Signal[bool]
	comment *ui.Signal[string]
}

func (r *responder) form() *responderInputs {
	if r.inputs == nil {
		r.inputs = &responderInputs{
			action: ui.NewSignal(r.action), send: ui.NewSignal(r.send), comment: ui.NewSignal(r.comment),
		}
	}
	return r.inputs
}

func (v *View) syncResponder() {
	if r := v.responder; r != nil {
		inputs := r.form()
		inputs.action.Set(r.action)
		inputs.send.Set(r.send)
		inputs.comment.Set(r.comment)
	}
	v.responderShown.Set(v.responder)
}

// buildResponder builds the response dialog. It cannot be dismissed while an
// answer is in flight, as its outcome must be shown.
func (v *View) buildResponder() {
	// Made before the dialog, so that a refused dismissal puts the dialog back
	// before it is taken away.
	ui.Watch(v.responderShown.Get, func(shown, _ *responder) {
		if shown == nil && v.responder != nil {
			v.CloseResponder()
		}
	})
	ui.DialogFor(v.responderShown, func(r *responder, panel ui.Element) {
		panel.Key("event-responder")
		v.buildResponderBody(r)
	})
}

func (v *View) buildResponderBody(r *responder) {
	maxHeight := composerMaxHeight()
	ui.Column().Key("responder-body").Style(s.Width(420), s.MaxHeight(maxHeight), s.Gap(theme.SpaceM)).Children(func() {
		ui.Text("Respond to invitation").Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
		ui.ScrollView().Key("responder-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("responder-form").Style(s.NoShrink(true), s.Gap(theme.SpaceM)).Children(func() {
				v.buildResponderForm(r)
			})
		})
		v.buildResponderButtons(r)
	})
}

// status is the bar under the dialog's form: the send in flight, or its
// outcome. The text is empty when there is neither.
func (r *responder) status() (string, theme.Tone) {
	if r.phase == responseSending {
		return "Sending your response once…", theme.ToneInfo
	}
	return r.outcomeText()
}

func (v *View) buildResponderForm(r *responder) {
	p := theme.Of()
	ui.Show(v.when(func() bool { return r.phase == responseChooseScope }), func() {
		ui.Text("This is a repeating invitation. Which part do you want to answer?")
		ui.Row().Key("response-scope").Style(s.Wrap(true), s.Gap(theme.SpaceS)).Children(func() {
			ui.Button("This occurrence").Key("response-scope-occurrence").OnClick(func() { v.chooseResponseScope(scopeOccurrence) })
			ui.Button("Entire series").Key("response-scope-series").OnClick(func() { v.chooseResponseScope(scopeSeries) })
		})
	})
	ui.Show(v.when(func() bool { return r.phase == responseLoading }), func() {
		ui.Row().Key("responder-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
			ui.Spinner().Label("Checking the invitation…")
			ui.Text("Checking the invitation…")
		})
	})
	ui.Show(v.when(func() bool { return r.canSend() || r.inFlight() }), func() {
		v.buildResponseFields(r)
		ui.Show(v.when(func() bool { return r.phase == responseInvalid }), func() {
			ui.Text(live(v, func() string { return responseValidationText(r.err) })).Key("responder-validation").
				Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
		})
	})
	ui.Show(v.when(func() bool {
		text, _ := r.status()
		return text != ""
	}), func() {
		components.InfoBar(live(v, func() components.InfoBarSpec {
			text, tone := r.status()
			return components.InfoBarSpec{ID: "responder-status", Tone: tone, Message: text, Alert: tone == theme.ToneError}
		}))
	})
}

// buildResponseFields builds the answer, the organizer notice and the comment.
func (v *View) buildResponseFields(r *responder) {
	inputs := r.form()
	locked := v.when(r.inFlight)
	invitation := r.invitation
	subject, _ := invitation.Subject().Get()
	if subject == "" {
		subject = untitledEvent
	}
	ui.Text(subject).Key("responder-subject").Style(s.FontWeight(s.Bold))
	ui.Text(v.invitationTimeRange(invitation)).Key("responder-time")
	if organizer, ok := invitation.Organizer().Get(); ok {
		ui.Text("Organizer: " + participantLabel(organizer)).Key("responder-organizer")
	}
	if r.scope == scopeSeries {
		buildFieldNote("responder-series-note", "Your answer applies to every occurrence of the series.")
	}
	ui.Field("Your response", func() {
		segments := live(v, func() []components.PillSegment {
			segments := make([]components.PillSegment, len(responseLabels))
			for i, label := range responseLabels {
				segments[i] = components.PillSegment{Label: label, Disabled: r.inFlight()}
			}
			return segments
		})
		components.PillSegmented(components.PillSegmentedSpec{
			ID: "responder-action", Label: "Your response", Selected: inputs.action, Segments: segments,
		}).OnChange(store(v, inputs.action, &r.action))
	})
	ui.Checkbox(inputs.send, "Send response to organizer").Key("responder-send").Disabled(locked).
		OnChange(store(v, inputs.send, &r.send))
	ui.Show(v.when(func() bool { return r.send }), func() {
		buildFieldNote("responder-send-note", sendResponseNote)
		ui.Field("Comment (optional)", func() {
			comment := ui.TextInput(inputs.comment).Placeholder("Add a note for the organizer")
			comment.Key("responder-comment").Label("Response comment").Disabled(locked)
			comment.OnChange(store(v, inputs.comment, &r.comment))
		})
	}, func() {
		buildFieldNote("responder-silent-note", silentResponseNote)
	})
	ui.Show(v.when(r.decline), func() {
		buildFieldNote("responder-decline-note", declineNote)
	})
}

func (v *View) buildResponderButtons(r *responder) {
	ui.Show(v.when(func() bool { return r.phase == responseChooseScope }), func() {
		ui.Row().Key("responder-buttons").Style(s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Key("responder-close").OnClick(v.CloseResponder)
		})
	}, func() {
		ui.Row().Key("responder-buttons").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
			closeLabel := live(v, func() string {
				if r.finished() {
					return "Done"
				}
				return "Cancel"
			})
			ui.Button(closeLabel).Key("responder-close").Disabled(v.when(r.inFlight)).OnClick(v.CloseResponder)
			ui.Show(v.when(func() bool { return r.phase != responseLoading && !r.finished() }), func() {
				label := live(v, func() string {
					if r.inFlight() {
						return "Sending response…"
					}
					return "Send response"
				})
				ui.PrimaryButton(label).Key("responder-submit").
					Disabled(v.when(func() bool { return !r.canSend() })).OnClick(v.SubmitResponse)
			})
		})
	})
}

// invitationTimeRange writes the invitation's local time range in the period's zone.
func (v *View) invitationTimeRange(invitation domaincalendar.VersionedInvitation) string {
	return v.timeRange(invitation.Time())
}
