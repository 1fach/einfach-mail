package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Title string
	// Leading builds an optional control before the title, such as the
	// sidebar toggle.
	Leading func()
	// Maximized says the window is maximized, so the middle caption button
	// restores it instead of maximizing it.
	Maximized bool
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
func TitleBar(s TitleBarSpec) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): .Background(p.Chrome) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Row().Key(s.ID).
		Style(style.Height(theme.Scaled(theme.TitleBarHeight)), style.NoShrink(true), style.Align(style.Center), style.Background(p.Chrome), style.BorderColor(p.Divider), style.BorderWidth(0, 0, 1, 0)).
		Role(ui.RoleBanner).
		// The label differs from the title it holds, so a screen reader does
		// not read the title twice.
		Label("Window title bar").
		DragWindow().
		Children(func() {
			titleInset := theme.SpaceXL - theme.SpaceXS
			if s.Leading != nil {
				ui.Row().Key("leading").Style(style.NoShrink(true), style.Align(style.Center), style.PaddingStart(theme.SpaceS)).Children(s.Leading)
				titleInset = theme.SpaceS
			}
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.Title).
				Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.MarginStart(titleInset), style.FontSize(theme.Body()), style.FontWeight(style.Bold), style.TextColor(p.Text))
			captionButton(p, captionSpec{key: "minimize", label: "Minimize", icon: icons.WindowMinimize, onClick: s.OnMinimize})
			if s.Maximized {
				captionButton(p, captionSpec{key: "maximize", label: "Restore", icon: icons.WindowRestore, onClick: s.OnRestore, maximize: true})
			} else {
				captionButton(p, captionSpec{key: "maximize", label: "Maximize", icon: icons.WindowMaximize, onClick: s.OnMaximize, maximize: true})
			}
			captionButton(p, captionSpec{key: "close", label: "Close", icon: icons.Close, onClick: s.OnClose, close: true})
		})
}

type captionSpec struct {
	key, label string
	icon       *ui.SVG
	onClick    func()
	// maximize marks the button as the window's maximize button and close
	// gives it the red hover.
	maximize, close bool
}

func captionButton(p theme.Palette, s captionSpec) {
	// TODO(mygo 1.0): Width reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
	btn := ui.ButtonBase().Key(s.key).
		Label(s.label).
		Tooltip(s.label).
		Width().
		Style(style.Height(theme.Scaled(theme.TitleBarHeight)), style.NoShrink(true), style.Padding(0))
	if s.maximize {
		btn.MaximizeButton()
	}
	glyph := p.Text
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	switch {
	case s.close && (btn.Hovered() || btn.Pressed()):
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.CaptionClose)
		glyph = p.OnCaptionClose
	case btn.Hovered() || btn.Pressed():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Active)
	}
	if s.onClick != nil {
		btn.OnClick(s.onClick)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(glyph) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(s.icon).Style(style.FontSize(theme.Scaled(captionGlyphSize)), style.TextColor(glyph), style.Margin(0, style.AutoMargin))
	})
}
