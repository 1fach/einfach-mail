package components

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// statusToastID is the one toast the app shows at a time. Showing a toast with
// the ID of one that is showing replaces it, so a result never stacks under the
// operation that produced it.
const statusToastID = "einfach-mail-status"

const (
	// statusToastBottomGap is the room between the toast and the window's
	// bottom edge.
	statusToastBottomGap float32 = 24
	// statusToastHeight is the capsule's height and statusToastSuccessTime how
	// long a result stays before it goes by itself.
	statusToastHeight      float32 = 40
	statusToastSuccessTime         = 5 * time.Second
	// statusToastActionTime is how long a result with an action stays: the
	// time MyGo gives an action toast, so the user can reach the button.
	statusToastActionTime = 8 * time.Second
	// statusToastGlyphSize is the size of the leading glyph, and
	// statusToastChipHeight the height of the action and close buttons.
	statusToastGlyphSize  float32 = 16
	statusToastChipHeight float32 = 26
	statusToastCloseIcon  float32 = 14
)

// StatusToastKind says what a status toast reports.
type StatusToastKind int

// Kinds of status toast.
const (
	// StatusLoading reports work in progress. It shows a spinner, stays until
	// the work is done and has no close button: dismiss it with
	// [DismissStatusToast] or replace it with the result.
	StatusLoading StatusToastKind = iota
	// StatusSuccess reports a finished operation. It goes by itself.
	StatusSuccess
	// StatusError reports an operation that definitely failed. It stays until
	// the user closes it.
	StatusError
)

// String returns the name the toast's type carries.
func (k StatusToastKind) String() string {
	switch k {
	case StatusLoading:
		return "loading"
	case StatusSuccess:
		return "success"
	case StatusError:
		return "error"
	default:
		return "unknown"
	}
}

// StatusToastSpec describes the toast [ShowStatusToast] shows.
type StatusToastSpec struct {
	Kind StatusToastKind
	// Message is the short sentence the toast says.
	Message string
	// ActionLabel and OnAction add one real action to a success or an error
	// toast, such as "Show in folder" or a retry of a safe read. Both must be
	// set. A loading toast takes no action.
	ActionLabel string
	OnAction    func()
	// OnClose runs when the toast closes for any reason: its time ran out, the
	// user closed it, its action ran or [DismissStatusToast] closed it. A toast
	// that a later one replaces does not run it.
	OnClose func()
}

// ShowStatusToast shows spec in the window's single status slot. A toast that is
// showing is replaced. Build [FeedbackHost] once in the same window's view.
func ShowStatusToast(spec StatusToastSpec) {
	c := ui.Current()
	toast := ui.Toast{
		ID:      statusToastID,
		Title:   spec.Message,
		Type:    spec.Kind.String(),
		OnClose: spec.OnClose,
	}
	switch spec.Kind {
	case StatusLoading, StatusError:
		toast.Timeout = -1
	case StatusSuccess:
		toast.Timeout = statusToastSuccessTime
	}
	if spec.Kind != StatusLoading && spec.ActionLabel != "" && spec.OnAction != nil {
		toast.Action, toast.OnAction = spec.ActionLabel, spec.OnAction
		if spec.Kind == StatusSuccess {
			toast.Timeout = statusToastActionTime
		}
	}
	c.AddToast(toast)
}

// DismissStatusToast closes the status toast, if one is showing.
func DismissStatusToast() {
	c := ui.Current()
	c.CloseToast(statusToastID)
}

// FeedbackHost builds the window's toasts as frosted capsules centered 24 px
// above the bottom edge. Call it once in the root view, after the content, so
// the capsule floats over it.
func FeedbackHost() ui.Element {
	p := theme.Of()
	return ui.ToastViewportBase(func(viewport ui.Element, toasts []ui.Toast) {
		// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .PaddingBottom is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		viewport.PaddingBottom(statusToastBottomGap).AlignItems(s.Center)
		for _, t := range toasts {
			statusToast(p, t)
		}
	})
}

func statusToast(p theme.Palette, t ui.Toast) {
	// TODO(mygo 1.0): ui.ToastBase is gone: ToastViewportBase's toast function gets each toast's ToastParts, and c.AddToast adds one
	toast := ui.ToastBase(t)
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	// TODO(mygo 1.0): .InsetShadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color, Inset: true}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
	// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .PaddingEnd is an attribute now: put s.PaddingEnd(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .PaddingStart is an attribute now: put s.PaddingStart(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Row is an attribute now: put s.Direction(s.Horizontal) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
	// TODO(mygo 1.0): ui.Motion is gone: an element enters and exits with the attributes s.Enter(…) and s.Exit(…), animated by ui.Animate(…) (see docs/ui/migration.md#animation)
	toast.Root.
		Row().
		AlignItems(s.Center).
		Gap(theme.SpaceS).
		Height(theme.Scaled(statusToastHeight)).
		PaddingStart(14).
		PaddingEnd(theme.SpaceL).
		Background(p.Glass.Menu).
		Border(1, p.Glass.PillRim).
		Radius(theme.RadiusPill).
		Shadow(0, 8, 24, 0, p.ShadowKey).
		Shadow(0, 2, 6, 0, p.ShadowAmbient).
		InsetShadow(0, 1, 0, 0, p.Glass.Rim).
		Transition(ui.ElementTransition{Enter: &ui.Motion{Y: 8}, Exit: &ui.Motion{}})
	loading := t.Type == StatusLoading.String()
	closable := !loading
	if closable {
		// TODO(mygo 1.0): .PaddingEnd is an attribute now: put s.PaddingEnd(…) in the element's Style, given a signal or a function of the state
		toast.Root.PaddingEnd(theme.SpaceXS + theme.SpaceXXS)
	}
	toast.Root.Children(func() {
		statusGlyph(p, t.Type)
		// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(t.Title).Style(s.SingleLine(true), s.FontSize(theme.Body()), s.TextColor(p.Text), s.FontWeight(s.Bold))
		if t.Action != "" {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .PaddingX is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			chip := toast.ActionButton().
				Height(theme.Scaled(statusToastChipHeight)).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Background(p.Active)
			chip.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextAccent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(t.Action).Style(s.SingleLine(true), s.FontSize(theme.Body()), s.TextColor(p.TextAccent), s.FontWeight(s.Bold))
			})
		}
		if closable {
			size := theme.Scaled(statusToastChipHeight)
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			closeBtn := toast.CloseButton().
				Label("Dismiss").
				Tooltip("Dismiss").
				Size(size, size).
				Radius(theme.RadiusPill)
			if closeBtn.Hovered() || closeBtn.Pressed() {
				closeBtn.Background(p.Active)
			} else {
				closeBtn.Background(p.ListHover)
			}
			closeBtn.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icons.Close).Style(s.FontSize(theme.Scaled(statusToastCloseIcon)), s.TextColor(p.TextMuted), s.Margin(0, s.AutoMargin))
			})
		}
	})
}

// statusGlyph draws the leading glyph of a toast: a spinner while loading, and
// the tone's icon for a result. A toast of any other type, such as a plain
// c.Toast, gets the neutral info glyph, not a spinner that claims work is
// going on.
func statusGlyph(p theme.Palette, kind string) {
	size := theme.Scaled(statusToastGlyphSize)
	switch kind {
	case StatusLoading.String():
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Spinner().Style(s.FontSize(size), s.TextColor(p.TextMuted)).Label("In progress")
	case StatusSuccess.String():
		// TODO(mygo 1.0): .TextColor(p.Success.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icons.CheckCircle).Style(s.FontSize(size), s.TextColor(p.Success.Base))
	case StatusError.String():
		// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icons.XCircle).Style(s.FontSize(size), s.TextColor(p.Danger.Base))
	default:
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icons.Info).Style(s.FontSize(size), s.TextColor(p.TextMuted))
	}
}
