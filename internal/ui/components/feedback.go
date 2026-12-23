package components

import (
	"time"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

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
	// statusToastMotion is how long the toast takes to come and to go.
	statusToastMotion = 200 * time.Millisecond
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

// ShowStatusToast shows spec in the single status slot of the window whose
// view, handler or effect calls it. A toast that is showing is replaced. Build
// [FeedbackHost] once in the same window's view.
func ShowStatusToast(spec StatusToastSpec) {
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
	ui.Current().AddToast(toast)
}

// DismissStatusToast closes the window's status toast, if one is showing.
func DismissStatusToast() {
	ui.Current().CloseToast(statusToastID)
}

// FeedbackHost builds the window's toasts as frosted capsules centered 24 px
// above the bottom edge. Call it once in the root view, after the content, so
// the capsule floats over it.
func FeedbackHost() {
	ui.ToastViewportBase(func(viewport ui.Element) {
		viewport.Style(
			s.AlignSelf(s.Center), s.Margin(s.AutoMargin, 0, statusToastBottomGap, 0),
			s.MaxWidth(s.Fill), s.Align(s.Center),
		)
	}, statusToast)
}

func statusToast(t ui.ToastParts) {
	p := theme.Of()
	closable := t.Type != StatusLoading.String()
	endPadding := theme.SpaceL
	if closable {
		endPadding = theme.SpaceXS + theme.SpaceXXS
	}
	t.Root.
		Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(theme.SpaceS),
			s.Height(theme.Length(statusToastHeight)), s.PaddingStart(14), s.PaddingEnd(endPadding),
			s.Background(p.Glass.Menu), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim),
			s.Radius(theme.RadiusPill),
			s.Shadow(
				s.BoxShadow{Y: 8, Blur: 24, Color: p.ShadowKey},
				s.BoxShadow{Y: 2, Blur: 6, Color: p.ShadowAmbient},
				s.BoxShadow{Y: 1, Color: p.Glass.Rim, Inset: true},
			),
			s.Enter(s.Opacity(0), s.Y(8)), s.Exit(s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Opacity: true, Pose: true,
				Animation: ui.Animation{Duration: statusToastMotion, Ease: ui.EaseOut},
			}),
		).
		Children(func() {
			statusGlyph(t.Type)
			ui.Text(t.Title).Style(s.SingleLine(true), s.FontSize(theme.Body), s.TextColor(p.Text), s.FontWeight(s.Bold))
			if t.Action != "" {
				statusToastAction(t)
			}
			if closable {
				statusToastClose(t)
			}
		})
}

func statusToastAction(t ui.ToastParts) {
	p := theme.Of()
	t.ActionButton().
		Style(
			s.Height(theme.Length(statusToastChipHeight)), s.Padding(0, 10),
			s.Radius(theme.RadiusPill), s.Background(p.Active),
		).
		Children(func() {
			ui.Text(t.Action).
				Style(s.SingleLine(true), s.FontSize(theme.Body), s.TextColor(p.TextAccent), s.FontWeight(s.Bold))
		})
}

func statusToastClose(t ui.ToastParts) {
	p := theme.Of()
	t.CloseButton().
		Label("Dismiss").
		Tooltip("Dismiss").
		Style(
			s.Width(theme.Length(statusToastChipHeight)), s.Height(theme.Length(statusToastChipHeight)),
			s.Radius(theme.RadiusPill), s.Background(p.ListHover),
			s.Hover(s.Background(p.Active)), s.Pressed(s.Background(p.Active)),
		).
		Children(func() {
			ui.Icon(icons.Close).
				Style(s.FontSize(theme.Length(statusToastCloseIcon)), s.TextColor(p.TextMuted), s.Margin(0, s.AutoMargin))
		})
}

// statusGlyph draws the leading glyph of a toast: a spinner while loading, and
// the tone's icon for a result. A toast of any other type, such as a plain
// Context.Toast, gets the neutral info glyph, not a spinner that claims work is
// going on.
func statusGlyph(kind string) {
	p := theme.Of()
	size := s.FontSize(theme.Length(statusToastGlyphSize))
	switch kind {
	case StatusLoading.String():
		ui.Spinner().Label("In progress").Style(size, s.TextColor(p.TextMuted))
	case StatusSuccess.String():
		ui.Icon(icons.CheckCircle).Style(size, s.TextColor(p.Success.Base))
	case StatusError.String():
		ui.Icon(icons.XCircle).Style(size, s.TextColor(p.Danger.Base))
	default:
		ui.Icon(icons.Info).Style(size, s.TextColor(p.TextMuted))
	}
}
