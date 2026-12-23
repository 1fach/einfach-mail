package components

import (
	"time"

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
func ShowStatusToast(c *ui.Context, spec StatusToastSpec) {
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
func DismissStatusToast(c *ui.Context) {
	c.CloseToast(statusToastID)
}

// FeedbackHost builds the window's toasts as frosted capsules centered 24 px
// above the bottom edge. Call it once in the root view, after the content, so
// the capsule floats over it.
func FeedbackHost(c *ui.Context) ui.Element {
	p := theme.Of(c)
	return ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.PaddingBottom(statusToastBottomGap).AlignItems(ui.Center)
		for _, t := range toasts {
			statusToast(c, p, t)
		}
	})
}

func statusToast(c *ui.Context, p theme.Palette, t ui.Toast) {
	toast := ui.ToastBase(c, t)
	toast.Root.
		Row().
		AlignItems(ui.Center).
		Gap(theme.SpaceS).
		Height(theme.Scaled(c, statusToastHeight)).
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
		toast.Root.PaddingEnd(theme.SpaceXS + theme.SpaceXXS)
	}
	toast.Root.Children(func() {
		statusGlyph(c, p, t.Type)
		ui.Text(c, t.Title).SingleLine().FontSize(theme.Body(c)).TextColor(p.Text).Bold()
		if t.Action != "" {
			chip := toast.ActionButton().
				Height(theme.Scaled(c, statusToastChipHeight)).
				PaddingX(10).
				Radius(theme.RadiusPill).
				Background(p.Active)
			chip.Children(func() {
				ui.Text(c, t.Action).SingleLine().FontSize(theme.Body(c)).TextColor(p.TextAccent).Bold()
			})
		}
		if closable {
			size := theme.Scaled(c, statusToastChipHeight)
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
				ui.Icon(c, icons.Close).FontSize(theme.Scaled(c, statusToastCloseIcon)).TextColor(p.TextMuted).Margin(0, ui.Auto)
			})
		}
	})
}

// statusGlyph draws the leading glyph of a toast: a spinner while loading, and
// the tone's icon for a result. A toast of any other type, such as a plain
// c.Toast, gets the neutral info glyph, not a spinner that claims work is
// going on.
func statusGlyph(c *ui.Context, p theme.Palette, kind string) {
	size := theme.Scaled(c, statusToastGlyphSize)
	switch kind {
	case StatusLoading.String():
		ui.Spinner(c).FontSize(size).TextColor(p.TextMuted).Label("In progress")
	case StatusSuccess.String():
		ui.Icon(c, icons.CheckCircle).FontSize(size).TextColor(p.Success.Base)
	case StatusError.String():
		ui.Icon(c, icons.XCircle).FontSize(size).TextColor(p.Danger.Base)
	default:
		ui.Icon(c, icons.Info).FontSize(size).TextColor(p.TextMuted)
	}
}
