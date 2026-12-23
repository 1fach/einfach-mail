package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// captionGlyphSize is the size of a caption button's glyph at the usual text
// size. It is a little larger than the 11 px of the drawing, so a regular
// weight Phosphor stroke stays crisp.
const captionGlyphSize float32 = 14

// TitleBarSpec describes the window's integrated title bar: a slim strip on the
// chrome surface with the window title at its start and the caption buttons at
// its end.
type TitleBarSpec struct {
	// ID is unique among siblings and keys the bar.
	ID string
	// Title is the window title.
	Title func() string
	// Leading builds an optional control before the title, such as the
	// sidebar toggle.
	Leading func()
	// HideLeading leaves the leading control out while it has no use.
	HideLeading func() bool
	// Maximized says the window is maximized, so the middle caption button
	// restores it instead of maximizing it. It may ask the window: it is read
	// again whenever the window's size changes.
	Maximized func() bool
	// OnMinimize, OnMaximize, OnRestore and OnClose run the window's actions.
	// The bar does not hold the window, so the app wires them to it. A button
	// whose action is nil does nothing.
	OnMinimize func()
	OnMaximize func()
	OnRestore  func()
	OnClose    func()
}

// TitleBar builds the title bar. Empty bar space drags the window and a double
// click on it maximizes it. Minimize, Maximize (Restore while the window is
// maximized) and Close sit at the top right, drawn the same on every platform:
// Minimize and Maximize take a neutral wash on hover and Close alone turns red
// with a white glyph. The Maximize button is marked as the window's maximize
// button so Windows 11 can show its snap layouts over it.
func TitleBar(spec TitleBarSpec) ui.Element {
	p := theme.Of()
	return ui.Row().Key(spec.ID).
		Role(ui.RoleBanner).
		// The label differs from the title it holds, so a screen reader does
		// not read the title twice.
		Label("Window title bar").
		DragWindow().
		Style(
			s.Height(theme.Length(theme.TitleBarHeight)), s.NoShrink(true), s.Align(s.Center),
			s.Background(p.Chrome), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider),
		).
		Children(func() {
			titleBarHeading(spec)
			captionButtons(spec)
		})
}

// titleBarHeading builds the leading control and the title, which sits closer
// to a control than to the window's edge.
func titleBarHeading(spec TitleBarSpec) {
	leads := func() bool { return spec.Leading != nil && !get(spec.HideLeading) }
	ui.Show(leads, func() {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.PaddingStart(theme.SpaceS)).Children(spec.Leading)
	})
	ui.Text(orZero(spec.Title)).Style(
		s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		s.MarginStart(theme.SpaceXL-theme.SpaceXS), s.When(leads, s.MarginStart(theme.SpaceS)),
		s.FontSize(theme.Body), s.FontWeight(s.Bold), s.TextColor(theme.Of().Text),
	)
}

func captionButtons(spec TitleBarSpec) {
	c := ui.Current()
	p := theme.Of()
	maximized := func() bool {
		c.Size().Get()
		return get(spec.Maximized)
	}
	wash := s.Of(s.Background(p.Active))
	captionButton(captionSpec{key: "minimize", label: Fixed("Minimize"), icon: Fixed(icons.WindowMinimize), onClick: spec.OnMinimize, hover: wash})
	captionButton(captionSpec{
		key:   "maximize",
		label: choose(maximized, "Restore", "Maximize"),
		icon:  choose(maximized, icons.WindowRestore, icons.WindowMaximize),
		onClick: func() {
			action := spec.OnMaximize
			if maximized() {
				action = spec.OnRestore
			}
			if action != nil {
				action()
			}
		},
		hover: wash,
	}).MaximizeButton()
	captionButton(captionSpec{
		key: "close", label: Fixed("Close"), icon: Fixed(icons.Close), onClick: spec.OnClose,
		hover: s.Of(s.Background(p.CaptionClose), s.TextColor(p.OnCaptionClose)),
	})
}

// choose returns a function giving yes while cond holds and no otherwise.
func choose[T any](cond func() bool, yes, no T) func() T {
	return func() T {
		if cond() {
			return yes
		}
		return no
	}
}

type captionSpec struct {
	key     string
	label   func() string
	icon    func() *ui.SVG
	onClick func()
	// hover is the look under the pointer and while pressed.
	hover s.Attr
}

func captionButton(spec captionSpec) ui.Element {
	btn := ui.ButtonBase().Key(spec.key).
		Label(spec.label).
		Tooltip(spec.label).
		Style(
			s.Width(theme.Length(theme.CaptionButtonWidth)), s.Height(theme.Length(theme.TitleBarHeight)),
			s.NoShrink(true), s.Padding(0), s.TextColor(theme.Of().Text),
			s.Hover(spec.hover), s.Pressed(spec.hover),
		)
	if spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
	return btn.Children(func() {
		ui.Icon(spec.icon).Style(s.FontSize(theme.Length(captionGlyphSize)), s.Margin(0, s.AutoMargin))
	})
}
