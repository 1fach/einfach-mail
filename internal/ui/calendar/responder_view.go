package calendar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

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
		styleDialogPanel(panel)
		v.buildResponderBody(r)
	})
}

func (v *View) buildResponderBody(r *responder) {
	maxHeight, formWidth, askWidth := composerMaxHeight(), dialogWidth(composerWidth), dialogWidth(choiceWidth)
	asking := v.when(func() bool { return r.phase == responseChooseScope })
	width := func() float32 {
		if asking.Get() {
			return askWidth()
		}
		return formWidth()
	}
	ui.Column().Key("responder-body").Style(s.Width(width), s.MaxHeight(maxHeight)).Children(func() {
		v.buildDialogHeader("responder-header", func() string { return "Respond to invitation" }, asking)
		ui.ScrollView().Key("responder-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("responder-form").Style(s.NoShrink(true)).Children(func() {
				v.buildResponderForm(r)
			})
		})
		v.buildResponderButtons(r)
	})
}

func (r *responder) status() (string, theme.Tone) {
	if r.phase == responseSending {
		return "Sending your response once…", theme.ToneInfo
	}
	return r.outcomeText()
}

func (v *View) buildResponderForm(r *responder) {
	ui.Show(v.when(func() bool { return r.phase == responseChooseScope }), func() {
		questionNotice("responder-scope-notice", func() {
			components.DialogBody("This is a repeating invitation. Which part do you want to answer?").Style(s.TextColor(theme.Of().TextMuted))
			ui.Row().Key("response-scope").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Justify(s.End), s.PaddingTop(theme.SpaceS)).Children(func() {
				buildScopeButtons("response-scope", v.CloseResponder, v.chooseResponseScope)
			})
		})
	})
	ui.Show(v.when(func() bool { return r.phase == responseLoading }), func() {
		composerNotice("responder-loading-notice", func() {
			ui.Row().Key("responder-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
				ui.Spinner().Label("Checking the invitation…")
				ui.Text("Checking the invitation…")
			})
		})
	})
	ui.Show(v.when(func() bool { return r.canSend() || r.inFlight() }), func() { v.buildResponseFields(r) })
	ui.Show(v.when(func() bool {
		text, _ := r.status()
		return text != ""
	}), func() {
		components.InfoBar(live(v, func() components.InfoBarSpec {
			text, tone := r.status()
			return components.InfoBarSpec{ID: "responder-status", Tone: tone, Message: text, Alert: tone == theme.ToneError, Flush: true}
		}))
	})
}

func (v *View) buildResponseFields(r *responder) {
	p := theme.Of()
	inputs := r.form()
	locked := v.when(r.inFlight)
	invitation := r.invitation
	subject, _ := invitation.Subject().Get()
	if subject == "" {
		subject = untitledEvent
	}
	v.formRow(nil, nil, "responder-event-row", "Event", func() {
		ui.Text(subject).Key("responder-subject").Style(s.FontWeight(s.Medium), s.FontSize(theme.Label))
		ui.Text(v.invitationTimeRange(invitation)).Key("responder-time").Style(s.FontSize(theme.Label), s.TextColor(p.TextMuted))
		if organizer, ok := invitation.Organizer().Get(); ok {
			ui.Text("Organizer: "+participantLabel(organizer)).Key("responder-organizer").Style(s.FontSize(theme.Label), s.TextColor(p.TextMuted))
		}
		if r.scope == scopeSeries {
			buildFieldNote("responder-series-note", "Your answer applies to every occurrence of the series.")
		}
	})
	v.formRow(nil, nil, "responder-action-row", "Your response", func() {
		segments := live(v, func() []components.PillSegment {
			segments := make([]components.PillSegment, len(responseLabels))
			for i, label := range responseLabels {
				segments[i] = components.PillSegment{Label: label, Disabled: r.inFlight()}
			}
			return segments
		})
		components.PillSegmented(components.PillSegmentedSpec{
			ID: "responder-action", Label: "Your response", Selected: inputs.action, Segments: segments, Hug: true,
		}).OnChange(store(v, inputs.action, &r.action))
		ui.Show(v.when(r.decline), func() { buildFieldNote("responder-decline-note", declineNote) })
	})
	v.formRow(nil, nil, "responder-send-row", "Tell organizer", func() {
		valueLine("responder-send-line", func() {
			components.Switch(inputs.send).Key("responder-send").Label("Tell organizer").Disabled(locked).OnChange(func() {
				v.commit(func() {
					r.send = inputs.send.Peek()
					// A refused comment is not sent now, so there is nothing left to refuse.
					if !r.send && r.commentInvalid() {
						r.phase, r.err = responseChoosing, nil
					}
				})
			})
			ui.Show(v.when(func() bool { return r.send }), func() {
				buildFieldNote("responder-send-note", sendResponseNote)
			}, func() {
				buildFieldNote("responder-silent-note", silentResponseNote)
			})
		})
	})
	ui.Show(v.when(func() bool { return r.send }), func() {
		invalid := v.when(r.commentInvalid)
		v.formRow(invalid, live(v, func() string { return responseValidationText(r.err) }), "responder-comment-row", "Comment", func() {
			comment := ui.TextInputBase(inputs.comment).Placeholder("Add a note for the organizer")
			comment.Style(s.Grow(1), s.MinWidth(0), s.MinHeight(theme.Length(composerRowHeight)), s.FontSize(theme.Label), s.TextColor(p.Text))
			comment.Key("responder-comment").Label("Comment").Disabled(locked)
			comment.OnChange(store(v, inputs.comment, &r.comment))
		})
	})
}

func (v *View) buildResponderButtons(r *responder) {
	p := theme.Of()
	ui.Show(v.when(func() bool { return r.phase != responseChooseScope }), func() {
		ui.Row().Key("responder-buttons").Style(
			s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(theme.SpaceS), s.Justify(s.End), s.Padding(theme.SpaceM, composerPadX),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Divider),
		).Children(func() {
			closeLabel := live(v, func() string {
				if r.finished() {
					return "Done"
				}
				return "Cancel"
			})
			ui.Button(closeLabel).Key("responder-close").Style(components.CommandButton(false)...).Disabled(v.when(r.inFlight)).OnClick(v.CloseResponder)
			ui.Show(v.when(func() bool { return r.phase != responseLoading && !r.finished() }), func() {
				label := live(v, func() string {
					if r.inFlight() {
						return "Sending response…"
					}
					return "Send response"
				})
				ui.PrimaryButton(label).Key("responder-submit").Style(components.CommandButton(true)...).
					Disabled(v.when(func() bool { return !r.canSend() })).OnClick(v.SubmitResponse)
			})
		})
	})
}

func (v *View) invitationTimeRange(invitation domaincalendar.VersionedInvitation) string {
	return v.timeRange(invitation.Time())
}
