// Package theme holds the Fluent-inspired light and dark design tokens of the
// application and turns them into a MyGo [ui.Theme].
//
// The values mirror the reference theme file (einfach-fluent.json) and
// ADR 0066: opaque content panes, a slightly different navigation surface,
// 4 px control corners, 8 px card corners and strong control outlines so that
// unselected inputs keep a 3:1 contrast. The package is domain-agnostic and
// imports nothing but MyGo and the standard library.
package theme

import "github.com/egoist/mygo/ui"

// Status is the pair of colors a status tone is drawn with: Base is the
// full-strength tone, for icons and borders, and OnBase is the text color that
// stands out on a Base fill.
type Status struct {
	Base, OnBase ui.Color
}

// Palette is one complete set of color tokens, light or dark.
//
// Surfaces from back to front: Window is the shell behind everything,
// Navigation the pane or rail beside the content, Content the opaque panes
// that hold mail and calendar data, Card a grouped surface inside a page and
// Elevated a popover or a navigation pane opened over the content.
type Palette struct {
	// Dark reports whether this is the dark palette.
	Dark bool

	Window     ui.Color
	Navigation ui.Color
	Content    ui.Color
	Card       ui.Color
	Elevated   ui.Color
	// Muted fills quiet regions such as a tag or a disabled field.
	Muted ui.Color
	// ListHead, ListHover and ListActive fill the header, the hovered row
	// and the selected row of a list. ListActive is a translucent tint of
	// the primary color so the row text keeps its contrast.
	ListHead   ui.Color
	ListHover  ui.Color
	ListActive ui.Color
	// Overlay dims the content behind a pane opened over it.
	Overlay ui.Color

	// Divider is a hairline between regions. ControlBorder outlines
	// controls and is strong enough for 3:1 against the surfaces.
	Divider       ui.Color
	ControlBorder ui.Color

	// Text is the primary text color, TextMuted the secondary one and
	// TextAccent the color of text that stands for the primary accent.
	Text       ui.Color
	TextMuted  ui.Color
	TextAccent ui.Color

	// Secondary* fill neutral buttons and their hovered and pressed states.
	Secondary        ui.Color
	SecondaryHover   ui.Color
	SecondaryPressed ui.Color

	// Primary is the accent: primary buttons, selection pills and the
	// checked state. OnPrimary is the text color on it.
	Primary        ui.Color
	PrimaryHover   ui.Color
	PrimaryPressed ui.Color
	OnPrimary      ui.Color
	// Ring is the keyboard focus ring. It differs from Primary so the ring
	// keeps its contrast against primary-colored controls.
	Ring ui.Color

	Info    Status
	Success Status
	Warning Status
	Danger  Status
}

// Light returns the Fluent light palette.
func Light() Palette {
	return Palette{
		Window:     ui.Hex("#F9F9F9"),
		Navigation: ui.Hex("#F3F3F3"),
		Content:    ui.Hex("#F9F9F9"),
		Card:       ui.Hex("#FFFFFF"),
		Elevated:   ui.Hex("#FCFCFC"),
		Muted:      ui.Hex("#F0F0F0"),
		ListHead:   ui.Hex("#F3F3F3"),
		ListHover:  ui.Hex("#F0F0F0"),
		ListActive: ui.Hex("#005FB81F"),
		Overlay:    ui.Hex("#0000004D"),

		Divider:       ui.Hex("#E5E5E5"),
		ControlBorder: ui.Hex("#8A8A8A"),

		Text:       ui.Hex("#1B1B1B"),
		TextMuted:  ui.Hex("#5F5F5F"),
		TextAccent: ui.Hex("#005FB8"),

		Secondary:        ui.Hex("#EEEEEE"),
		SecondaryHover:   ui.Hex("#E9E9E9"),
		SecondaryPressed: ui.Hex("#D4D4D4"),

		Primary:        ui.Hex("#005FB8"),
		PrimaryHover:   ui.Hex("#1A6FBF"),
		PrimaryPressed: ui.Hex("#2B78C0"),
		OnPrimary:      ui.Hex("#FFFFFF"),
		Ring:           ui.Hex("#00264D"),

		Info:    Status{Base: ui.Hex("#005FB8"), OnBase: ui.Hex("#FFFFFF")},
		Success: Status{Base: ui.Hex("#0F7B0F"), OnBase: ui.Hex("#FFFFFF")},
		Warning: Status{Base: ui.Hex("#9D5D00"), OnBase: ui.Hex("#FFFFFF")},
		Danger:  Status{Base: ui.Hex("#C42B1C"), OnBase: ui.Hex("#FFFFFF")},
	}
}

// Dark returns the Fluent dark palette.
func Dark() Palette {
	return Palette{
		Dark:       true,
		Window:     ui.Hex("#282828"),
		Navigation: ui.Hex("#202020"),
		Content:    ui.Hex("#282828"),
		Card:       ui.Hex("#2F2F2F"),
		Elevated:   ui.Hex("#2C2C2C"),
		Muted:      ui.Hex("#323232"),
		ListHead:   ui.Hex("#202020"),
		ListHover:  ui.Hex("#2F2F2F"),
		ListActive: ui.Hex("#60CDFF24"),
		Overlay:    ui.Hex("#0000004D"),

		Divider:       ui.Hex("#3B3B3B"),
		ControlBorder: ui.Hex("#9A9A9A"),

		Text:       ui.Hex("#FFFFFF"),
		TextMuted:  ui.Hex("#C8C8C8"),
		TextAccent: ui.Hex("#60CDFF"),

		Secondary:        ui.Hex("#333333"),
		SecondaryHover:   ui.Hex("#363636"),
		SecondaryPressed: ui.Hex("#3C3C3C"),

		Primary:        ui.Hex("#60CDFF"),
		PrimaryHover:   ui.Hex("#59BBE8"),
		PrimaryPressed: ui.Hex("#52A9D1"),
		OnPrimary:      ui.Hex("#000000"),
		Ring:           ui.Hex("#70D3FF"),

		Info:    Status{Base: ui.Hex("#60CDFF"), OnBase: ui.Hex("#000000")},
		Success: Status{Base: ui.Hex("#6CCB5F"), OnBase: ui.Hex("#000000")},
		Warning: Status{Base: ui.Hex("#FCE100"), OnBase: ui.Hex("#000000")},
		Danger:  Status{Base: ui.Hex("#FF99A4"), OnBase: ui.Hex("#000000")},
	}
}

// For returns the dark palette when dark is true and the light one otherwise.
func For(dark bool) Palette {
	if dark {
		return Dark()
	}
	return Light()
}
