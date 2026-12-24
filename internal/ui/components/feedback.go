package components

import (
	"time"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// statusToastID is shared, so a new toast replaces the one showing and a result
// never stacks under its operation.
const statusToastID = "einfach-mail-status"

const (
	statusToastBottomGap   float32 = 24
	statusToastHeight      float32 = 40
	statusToastSuccessTime         = 5 * time.Second
	// statusToastActionTime is the time MyGo gives an action toast, so the user
	// can reach the button.
	statusToastActionTime         = 8 * time.Second
	statusToastGlyphSize  float32 = 16
	statusToastChipHeight float32 = 26
	statusToastCloseIcon  float32 = 14
	statusToastEndPadding float32 = 7
	inlineLoadingGap      float32 = 10
	inlineLoadingSpinner  float32 = 20
	statusToastMotion             = 200 * time.Millisecond
)

type StatusToastKind int

const (
	// StatusLoading stays until [DismissStatusToast] or a result replaces it.
	// It has no close button.
	StatusLoading StatusToastKind = iota
	StatusSuccess
	// StatusError reports an operation that definitely failed. It stays until
	// the user closes it.
	StatusError
)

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

type StatusToastSpec struct {
	Kind    StatusToastKind
	Message string
	// ActionLabel and OnAction add an action to a success or error toast. Both
	// must be set. A retry action is only for a safe read.
	ActionLabel string
	OnAction    func()
	// OnClose runs when the toast closes for any reason, but not when a later
	// toast replaces it.
	OnClose func()
}

// ShowStatusToast replaces any toast showing in the window of the calling view,
// handler or effect. That window's view must build [FeedbackHost].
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

func DismissStatusToast() {
	ui.Current().CloseToast(statusToastID)
}

// FeedbackHost must be called once in the root view, after the content, so
// toasts float over it.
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
		endPadding = statusToastEndPadding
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
			ui.Text(t.Title).Style(s.SingleLine(true), s.FontSize(theme.Label), s.TextColor(p.Text), s.FontWeight(s.Medium))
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
				Style(s.SingleLine(true), s.FontSize(theme.Label), s.TextColor(p.TextAccent), s.FontWeight(s.Semibold))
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

// statusGlyph gives an unknown toast type, such as a plain Context.Toast, the
// info glyph, because a spinner would claim work is going on.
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

// InlineLoading is the in-place loading state of a pane: a centered spinner with
// its label under it.
func InlineLoading(label string) ui.Element {
	p := theme.Of()
	return ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(inlineLoadingGap)).Children(func() {
		ui.Spinner().Label("In progress").Style(
			s.Width(theme.Length(inlineLoadingSpinner)), s.Height(theme.Length(inlineLoadingSpinner)), s.TextColor(p.TextSubtle),
		)
		ui.Text(label).Style(s.FontSize(theme.Body), s.TextColor(p.TextSubtle))
	})
}
