package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// captionGlyphSize is the drawing's own size. The glyphs stroke 20 units, so
// they stay crisp at 11 px.
const captionGlyphSize float32 = 11

// CaptionButtons are the window buttons a title bar draws. They always sit at
// the right edge in the order Minimize, Maximize, Close, and one that is false
// leaves no gap.
type CaptionButtons struct {
	Minimize, Maximize, Close bool
}

type TitleBarSpec struct {
	ID          string
	Title       func() string
	Leading     func()
	HideLeading func() bool
	// Maximized may ask the window: it is read again when the window's size
	// changes.
	Maximized func() bool
	// Buttons is read again when the desktop changes them. Nil draws all three.
	Buttons func() CaptionButtons
	// OnMinimize and the other actions are wired by the app. A button with a
	// nil action does nothing.
	OnMinimize func()
	OnMaximize func()
	OnRestore  func()
	OnClose    func()
}

// TitleBar marks its Maximize button as the window's maximize button, so
// Windows 11 can show its snap layouts over it.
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
			s.Background(p.Chrome),
			// Without buttons the title keeps the margin it has at the start.
			s.When(func() bool { return captionButtonsOf(spec) == CaptionButtons{} }, s.PaddingEnd(titleInset)),
		).
		Children(func() {
			titleBarHeading(spec)
			captionButtons(spec)
			// A rule over the edge, not a border, so the caption buttons fill
			// the whole 44 px.
			bottomRule(p.Divider)
		})
}

// titleInset is the space between the window's edge and the title.
const titleInset = theme.SpaceXL - theme.SpaceXS

func captionButtonsOf(spec TitleBarSpec) CaptionButtons {
	if spec.Buttons == nil {
		return CaptionButtons{Minimize: true, Maximize: true, Close: true}
	}
	return spec.Buttons()
}

// titleBarHeading puts the title closer to a leading control than to the
// window's edge.
func titleBarHeading(spec TitleBarSpec) {
	leads := func() bool { return spec.Leading != nil && !get(spec.HideLeading) }
	ui.Show(leads, func() {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.PaddingStart(theme.SpaceS)).Children(spec.Leading)
	})
	ui.Text(orZero(spec.Title)).Style(
		s.Grow(1), s.MinWidth(0), s.SingleLine(true),
		s.MarginStart(titleInset), s.When(leads, s.MarginStart(theme.SpaceS)),
		s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(theme.Of().Text),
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
	buttons := func() CaptionButtons { return captionButtonsOf(spec) }
	ui.Show(func() bool { return buttons().Minimize }, func() {
		captionButton(captionSpec{key: "minimize", label: Fixed("Minimize"), icon: Fixed(icons.WindowMinimize), onClick: spec.OnMinimize, hover: wash})
	})
	ui.Show(func() bool { return buttons().Maximize }, func() {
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
	})
	ui.Show(func() bool { return buttons().Close }, func() {
		captionButton(captionSpec{
			key: "close", label: Fixed("Close"), icon: Fixed(icons.WindowClose), onClick: spec.OnClose,
			hover: s.Of(s.Background(p.CaptionClose), s.TextColor(p.OnCaptionClose)),
		})
	})
}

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
	hover   s.Attr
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
