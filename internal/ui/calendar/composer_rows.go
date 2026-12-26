package calendar

import (
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// composerWidth is the dialog's width. A narrower window shrinks it.
	composerWidth float32 = 640
	// choiceWidth is the width of a dialog that only asks a question.
	choiceWidth float32 = 440
	// composerMargin is the room left around the dialog in a small window.
	composerMargin float32 = 32
	// composerRowHeight is the line a row's label and first value share.
	composerRowHeight  float32 = 28
	composerLabelWidth float32 = 120
	composerPadX       float32 = 24
	// composerRowPadY gives a one-line row the design's 44.
	composerRowPadY float32 = 8
)

// composerFieldRow names the row of the form that a draft error belongs to,
// which shows the message under it and turns its label and value red.
type composerFieldRow string

const (
	rowNone      composerFieldRow = ""
	rowTitle     composerFieldRow = "title"
	rowStarts    composerFieldRow = "starts"
	rowEnds      composerFieldRow = "ends"
	rowRepeat    composerFieldRow = "repeat"
	rowOn        composerFieldRow = "on"
	rowUntil     composerFieldRow = "until"
	rowReminder  composerFieldRow = "reminder"
	rowMeeting   composerFieldRow = "meeting"
	rowAttendees composerFieldRow = "attendees"
)

// invalidRow is the row the current draft error is about, or rowNone when it
// is about the whole event.
func (c *composer) invalidRow() composerFieldRow {
	if c.phase != phaseInvalidDraft && c.phase != phaseEditInvalid {
		return rowNone
	}
	switch c.draftErr {
	case draftMissingSubject:
		return rowTitle
	case draftInvalidTime, draftAmbiguousLocalTime, draftOutsideShownPeriod, draftInvalidDates:
		return rowEnds
	case draftInvalidReminder:
		return rowReminder
	case draftMeetingUnavailable:
		return rowMeeting
	case draftRepeatNeedsDay, draftRepeatStartNotOnDay:
		return rowOn
	case draftRepeatEndBeforeStart:
		return rowUntil
	case draftRepeatInvalid:
		return rowRepeat
	case draftAttendeeNotAdded, draftAttendeesInvalid:
		return rowAttendees
	}
	return rowNone
}

// generalError is a draft error that belongs to no row.
func (c *composer) generalError() bool {
	return (c.phase == phaseInvalidDraft || c.phase == phaseEditInvalid) && c.invalidRow() == rowNone
}

// styleDialogPanel makes a dialog's panel hold rows that run edge to edge,
// with the corners clipping them.
func styleDialogPanel(panel ui.Element) {
	panel.Style(s.Padding(0), s.Gap(0), s.MaxWidth(s.Percent(100)), s.Overflow(s.Clip), components.DialogMotion())
}

// pendingSentence is the one sentence the dialog says about a create that is
// kept. A later state replaces the first sentence, as the design has it, and a
// failure stays a strip of its own.
func (c *composer) pendingSentence() string {
	if c.isPending() && c.statusText() != "" && c.statusTone() != theme.ToneError {
		return c.statusText()
	}
	return c.pendingNote()
}

// statusStrip reports whether statusText shows as a strip, which it does not
// when pendingSentence already says it.
func (c *composer) statusStrip() bool {
	return c.statusText() != "" && c.pendingSentence() != c.statusText()
}

// dialogWidth follows the window, so a small one keeps a dialog of the given
// width on screen. Call it in a view.
func dialogWidth(base float32) func() float32 {
	size := ui.Current().Size()
	return func() float32 {
		width := theme.Scaled(base)
		if window := size.Get().Width; window > 0 {
			return min(width, window-composerMargin)
		}
		return width
	}
}

// contentWidth is dialogWidth for a panel inside the Calendar content: it
// leaves room for the navigation beside it and for the scrim's padding, so a
// narrow window or a wide sidebar never clips the panel. Call it in a view.
func contentWidth(base float32, mode func() components.NavigationMode) func() float32 {
	size := ui.Current().Size()
	return func() float32 {
		width := theme.Scaled(base)
		if window := size.Get().Width; window > 0 {
			return min(width, window-mode().Width()-2*composerBackdropPadding)
		}
		return width
	}
}

// composerRow is one hairline row of the editor: a label, then what it edits,
// and under it the message of a draft error that is about it.
func (v *View) composerRow(comp *composer, which composerFieldRow, key, label string, content func()) {
	invalid := v.when(func() bool { return comp.invalidRow() == which && which != rowNone })
	v.formRow(invalid, live(v, func() string { return draftErrorText(comp.draftErr) }), key, label, content)
}

// formRow is a label and its value, with a message under them that shows and
// turns the row red while invalid holds. A row that cannot be invalid passes
// nil for both.
func (v *View) formRow(invalid *ui.Memo[bool], message func() string, key, label string, content func()) {
	p := theme.Of()
	isInvalid := func() bool { return invalid != nil && invalid.Get() }
	ui.Column().Key(key).Style(s.NoShrink(true), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider)).Children(func() {
		ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Start), s.Padding(composerRowPadY, composerPadX)).Children(func() {
			ui.Row().Style(
				s.Width(theme.Length(composerLabelWidth)), s.Height(theme.Length(composerRowHeight)), s.NoShrink(true), s.Align(s.Center),
			).Children(func() {
				ui.Text(label).AccessHidden(true).Style(
					s.FontSize(theme.Body), s.TextColor(p.TextMuted),
					s.Dynamic(func() s.Attr {
						if isInvalid() {
							return s.TextColor(p.Danger.Base)
						}
						return s.Of()
					}),
				)
			})
			ui.Column().Style(
				s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.SpaceXS),
				s.Dynamic(func() s.Attr {
					if isInvalid() {
						return s.TextColor(p.Danger.Base)
					}
					return s.Of()
				}),
			).Children(content)
		})
		if invalid == nil {
			return
		}
		ui.Show(invalid, func() {
			ui.Text(message).Key(key+"-error").
				Style(
					s.FontSize(theme.Label), s.TextColor(p.Danger.Base),
					s.Padding(0, composerPadX, theme.SpaceS, composerPadX+composerLabelWidth+theme.SpaceS),
				).Role(ui.RoleAlert)
		})
	})
}

// valueLine is a line of a row's values, as the date and the time of Starts.
func valueLine(key string, content func()) {
	ui.Row().Key(key).Style(s.Align(s.Center), s.AlignContent(s.Center), s.Gap(theme.SpaceM), s.MinHeight(theme.Length(composerRowHeight)), s.Wrap(true)).Children(content)
}

// quietDate is a date as plain text, which a calendar below it changes. The
// calendar takes the focus as it opens, so Enter or Down, then the arrow keys
// and Enter, pick a date.
func quietDate(key, label string, value *ui.Signal[time.Time], changed func()) ui.Element {
	open := ui.NewSignal(false)
	trigger := ui.ButtonBase().Key(key).Label(label).Role(ui.RolePopUpButton).Expanded(open).
		Value(func() string { return dateValueLabel(value.Get()) }).
		Style(components.QuietField()...).
		OnClick(func() { open.Set(!open.Peek()) }).
		OnKey(func(key ui.KeyEvent) bool {
			if key.Mods == 0 && key.Key == ui.KeyDown {
				open.Set(true)
				return true
			}
			return false
		}).
		Children(func() {
			ui.Text(func() string { return dateValueLabel(value.Get()) }).Style(s.SingleLine(true))
		})
	ui.Popover(trigger, open, func(ui.Element) {
		calendar := ui.Calendar(value)
		calendar.Label(label)
		calendar.Browse().OnChoose(func(time.Time) {
			open.Set(false)
			changed()
		})
		calendar.Focus()
	})
	return trigger
}

// quietTime is a time of day as plain text.
func quietTime(key, label string, value *ui.Signal[time.Time], changed func()) ui.Element {
	clock := ui.TimeInput(value)
	clock.Key(key).Label(label).Style(components.QuietField()...).Style(s.Gap(0))
	clock.OnChange(changed)
	return clock
}

// quietNumber is a whole number as plain text. What is typed applies as soon
// as it is a number in range, and Up and Down step it.
func quietNumber(key, label string, value *ui.Signal[float64], lo, hi float64, changed func()) {
	shown := func(number float64) string { return strconv.Itoa(int(math.Round(number))) }
	text := ui.NewSignal(shown(value.Peek()))
	input := ui.TextInputBase(text)
	input.Key(key).Label(label).Style(components.QuietField()...).Style(s.Width(theme.Length(quietNumberWidth)), s.MinWidth(0))
	apply := func(number float64) {
		number = math.Round(number)
		if number >= lo && number <= hi && number != value.Peek() {
			value.Set(number)
			changed()
		}
	}
	input.OnChange(func() {
		if number, err := strconv.ParseFloat(strings.TrimSpace(text.Peek()), 64); err == nil {
			apply(number)
		}
	})
	input.OnFocus(func(focused bool) {
		if !focused {
			text.Set(shown(value.Peek()))
		}
	})
	input.OnKey(func(key ui.KeyEvent) bool {
		step := 0.0
		switch {
		case key.Mods != 0:
			return false
		case key.Key == ui.KeyUp:
			step = 1
		case key.Key == ui.KeyDown:
			step = -1
		default:
			return false
		}
		apply(min(max(value.Peek()+step, lo), hi))
		text.Set(shown(value.Peek()))
		return true
	})
	ui.Watch(value.Get, func(number, _ float64) {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(text.Peek()), 64); err != nil || math.Round(parsed) != number {
			text.Set(shown(number))
		}
	})
}

// quietNumberWidth fits the longest number a repeat takes.
const quietNumberWidth float32 = 40

// quietSelect is a choice from a list as plain text with a caret.
func quietSelect(key, label string, selected *ui.Signal[string], options func() []string, changed func()) ui.Element {
	picker := ui.Select(selected, options)
	picker.Key(key).Label(label).Style(components.QuietField()...).Style(s.AlignSelf(s.Start), s.Width(s.Auto), s.MinWidth(0))
	picker.OnChange(changed)
	return picker
}

// dateValueLabel writes a date the way the design shows it.
func dateValueLabel(date time.Time) string { return date.Format("Mon, Jan 2, 2006") }
