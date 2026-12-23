package components

import (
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
func TitleBar(c *ui.Context, s TitleBarSpec) ui.Element {
	p := theme.Of(c)
	return ui.Row(c.Key(s.ID)).
		Height(theme.Scaled(c, theme.TitleBarHeight)).
		Shrink(0).
		AlignItems(ui.Center).
		Background(p.Chrome).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Role(ui.RoleBanner).
		// The label differs from the title it holds, so a screen reader does
		// not read the title twice.
		Label("Window title bar").
		DragWindow().
		Children(func() {
			titleInset := theme.SpaceXL - theme.SpaceXS
			if s.Leading != nil {
				ui.Row(c.Key("leading")).Shrink(0).AlignItems(ui.Center).PaddingStart(theme.SpaceS).Children(s.Leading)
				titleInset = theme.SpaceS
			}
			ui.Text(c, s.Title).
				Grow(1).
				MinWidth(0).
				SingleLine().
				MarginStart(titleInset).
				FontSize(theme.Body(c)).
				Bold().
				TextColor(p.Text)
			captionButton(c, p, captionSpec{key: "minimize", label: "Minimize", icon: icons.WindowMinimize, onClick: s.OnMinimize})
			if s.Maximized {
				captionButton(c, p, captionSpec{key: "maximize", label: "Restore", icon: icons.WindowRestore, onClick: s.OnRestore, maximize: true})
			} else {
				captionButton(c, p, captionSpec{key: "maximize", label: "Maximize", icon: icons.WindowMaximize, onClick: s.OnMaximize, maximize: true})
			}
			captionButton(c, p, captionSpec{key: "close", label: "Close", icon: icons.Close, onClick: s.OnClose, close: true})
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

func captionButton(c *ui.Context, p theme.Palette, s captionSpec) {
	btn := ui.ButtonBase(c.Key(s.key)).
		Label(s.label).
		Tooltip(s.label).
		Width(theme.Scaled(c, theme.CaptionButtonWidth)).
		Height(theme.Scaled(c, theme.TitleBarHeight)).
		Shrink(0).
		Padding(0)
	if s.maximize {
		btn.MaximizeButton()
	}
	glyph := p.Text
	switch {
	case s.close && (btn.Hovered() || btn.Pressed()):
		btn.Background(p.CaptionClose)
		glyph = p.OnCaptionClose
	case btn.Hovered() || btn.Pressed():
		btn.Background(p.Active)
	}
	if s.onClick != nil {
		btn.OnClick(s.onClick)
	}
	btn.Children(func() {
		ui.Icon(c, s.icon).FontSize(theme.Scaled(c, captionGlyphSize)).TextColor(glyph).Margin(0, ui.Auto)
	})
}
