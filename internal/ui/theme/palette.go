// Package theme holds the Hybrid design tokens of the application, in a light
// and a dark palette, and turns them into a MyGo [ui.Theme].
//
// The Hybrid look is crisp neutral surfaces split by 1 px hairlines, with
// translucent glass only on toolbar groups, banners, menus and modals. Tokens
// use 8 px control corners, 12 px card corners and strong control outlines so
// that unselected inputs keep a 3:1 contrast. The package is domain-agnostic
// and imports nothing but MyGo and the standard library.
package theme

import "github.com/egoist/mygo/ui"

// Status is the pair of colors a status tone is drawn with: Base is the
// full-strength tone, for icons and borders, and OnBase is the text color that
// stands out on a Base fill.
type Status struct {
	Base, OnBase ui.Color
}

// Glass holds the translucent fills and strokes of the frosted surfaces. Each
// fill is meant to sit over whatever is behind it, so composite it with
// [ui.Color.Over] when a contrast or an exact color matters.
type Glass struct {
	// Toolbar fills a toolbar group, Banner a notice bar, Modal a dialog and
	// Menu a menu, a link preview and a toast.
	Toolbar, Banner, Modal, Menu ui.Color
	// Rim is the inner highlight of a glass surface and Edge its outer
	// stroke.
	Rim, Edge ui.Color
	// Pill fills the capsule that groups toolbar actions and PillRim
	// outlines it.
	Pill, PillRim ui.Color
}

// FolderHues are the hues of the folder icons in the navigation pane.
type FolderHues struct {
	Inbox, Drafts, Sent, Archive, Junk, Deleted, Custom ui.Color
}

// AvatarTone is a tinted avatar: Ink is the initials or glyph and Fill the
// disc behind it.
type AvatarTone struct {
	Fill, Ink ui.Color
}

// AvatarToneCount is the number of avatar tones in a palette.
const AvatarToneCount = 4

// Palette is one complete set of color tokens, light or dark.
//
// Surfaces from back to front: Window (also called Chrome) is the shell behind
// everything, Navigation the pane beside the content, List the message list,
// Content the opaque panes that hold mail and calendar data, Card a grouped
// surface inside a page and Elevated a popover or a raised control.
type Palette struct {
	// Dark reports whether this is the dark palette.
	Dark bool

	// Window is the shell behind every pane. Chrome is the title bar and the
	// app rail, which read as the same surface.
	Window ui.Color
	Chrome ui.Color

	Navigation ui.Color
	List       ui.Color
	Content    ui.Color
	Card       ui.Color
	Elevated   ui.Color
	// SegmentThumb is the raised thumb of a segmented control.
	SegmentThumb ui.Color
	// Muted fills quiet regions such as a tag or a disabled field.
	Muted ui.Color
	// Input fills a text input.
	Input ui.Color
	// ListHead, ListHover and ListActive fill the header, the hovered row
	// and the selected row of a list. ListHover and ListActive are
	// translucent, and ListActive is a tint of the primary color so the row
	// text keeps its contrast.
	ListHead   ui.Color
	ListHover  ui.Color
	ListActive ui.Color
	// Active is the pressed wash of a quiet control.
	Active ui.Color
	// Overlay dims the content behind a dialog.
	Overlay ui.Color

	// Divider is a hairline between regions and HairlineStrong a firmer one.
	// ControlBorder outlines controls and is strong enough for 3:1 against
	// the surfaces.
	Divider        ui.Color
	HairlineStrong ui.Color
	ControlBorder  ui.Color

	// ShadowKey and ShadowAmbient are the colors of a raised surface's sharp
	// and soft shadows.
	ShadowKey     ui.Color
	ShadowAmbient ui.Color

	// Text is the primary text color, TextMuted the secondary one,
	// TextSubtle the tertiary one (still 4.5:1), TextDisabled the color of
	// text that cannot be used and TextAccent the color of text that stands
	// for the primary accent.
	Text         ui.Color
	TextMuted    ui.Color
	TextSubtle   ui.Color
	TextDisabled ui.Color
	TextAccent   ui.Color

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
	// Ring is the keyboard focus ring. It keeps at least 3:1 contrast against
	// the surfaces it is drawn over, which is what an offset ring needs; it is
	// not tuned against primary-colored controls.
	Ring ui.Color

	// CaptionClose is the fill of the window's close button while it is
	// hovered, and OnCaptionClose its glyph.
	CaptionClose   ui.Color
	OnCaptionClose ui.Color

	// CalendarPrimary is the accent of a calendar with no color of its own.
	// The dark one is lighter than Primary, so it keeps 3:1 over the selected
	// row tint.
	CalendarPrimary ui.Color

	Info    Status
	Success Status
	Warning Status
	Danger  Status
	// InfoSoft, SuccessSoft, WarningSoft and DangerSoft are the translucent
	// tints of a tone, for a badge or a banner behind text.
	InfoSoft    ui.Color
	SuccessSoft ui.Color
	WarningSoft ui.Color
	DangerSoft  ui.Color

	Glass  Glass
	Folder FolderHues
	// Avatar holds the tinted avatar pairs: blue, violet, amber and teal.
	Avatar [AvatarToneCount]AvatarTone
}

// Light returns the Hybrid light palette.
func Light() Palette {
	return Palette{
		Window:       ui.Hex("#ECEEF1"),
		Chrome:       ui.Hex("#ECEEF1"),
		Navigation:   ui.Hex("#F5F6F8"),
		List:         ui.Hex("#FBFBFC"),
		Content:      ui.Hex("#FFFFFF"),
		Card:         ui.Hex("#FFFFFF"),
		Elevated:     ui.Hex("#FFFFFF"),
		SegmentThumb: ui.Hex("#FFFFFF"),
		Muted:        ui.Hex("#F3F4F6"),
		Input:        ui.Hex("#FFFFFF"),
		ListHead:     ui.Hex("#F5F6F8"),
		ListHover:    ui.Hex("#1418200A"),
		ListActive:   ui.Hex("#1F6BE01A"),
		Active:       ui.Hex("#14182012"),
		Overlay:      ui.Hex("#1418203D"),

		Divider:        ui.Hex("#14182014"),
		HairlineStrong: ui.Hex("#14182026"),
		ControlBorder:  ui.Hex("#80848C"),

		ShadowKey:     ui.Hex("#14182024"),
		ShadowAmbient: ui.Hex("#1418200F"),

		Text:         ui.Hex("#17181B"),
		TextMuted:    ui.Hex("#43464D"),
		TextSubtle:   ui.Hex("#5F636B"),
		TextDisabled: ui.Hex("#9A9EA6"),
		TextAccent:   ui.Hex("#1559C4"),

		Secondary:        ui.Hex("#F1F2F4"),
		SecondaryHover:   ui.Hex("#E6E8EC"),
		SecondaryPressed: ui.Hex("#DCE0E6"),

		Primary:        ui.Hex("#1F6BE0"),
		PrimaryHover:   ui.Hex("#1859C0"),
		PrimaryPressed: ui.Hex("#144BA3"),
		OnPrimary:      ui.Hex("#FFFFFF"),
		Ring:           ui.Hex("#0F3D8A"),

		CaptionClose:   ui.Hex("#C42B1C"),
		OnCaptionClose: ui.Hex("#FFFFFF"),

		CalendarPrimary: ui.Hex("#1F6BE0"),

		Info:        Status{Base: ui.Hex("#1559C4"), OnBase: ui.Hex("#FFFFFF")},
		Success:     Status{Base: ui.Hex("#1A7F37"), OnBase: ui.Hex("#FFFFFF")},
		Warning:     Status{Base: ui.Hex("#8A5A00"), OnBase: ui.Hex("#FFFFFF")},
		Danger:      Status{Base: ui.Hex("#B42318"), OnBase: ui.Hex("#FFFFFF")},
		InfoSoft:    ui.Hex("#1F6BE01A"),
		SuccessSoft: ui.Hex("#1A7F371A"),
		WarningSoft: ui.Hex("#D4A0171F"),
		DangerSoft:  ui.Hex("#B423181A"),

		Glass: Glass{
			Toolbar: ui.Hex("#FFFFFFCC"),
			Banner:  ui.Hex("#EDF3FCCC"),
			Modal:   ui.Hex("#FFFFFFEB"),
			Menu:    ui.Hex("#FCFCFDE6"),
			Rim:     ui.Hex("#FFFFFFCC"),
			Edge:    ui.Hex("#1418201F"),
			Pill:    ui.Hex("#F1F2F4CC"),
			PillRim: ui.Hex("#14182014"),
		},
		Folder: FolderHues{
			Inbox:   ui.Hex("#1F6FE0"),
			Drafts:  ui.Hex("#C2307F"),
			Sent:    ui.Hex("#0B84C6"),
			Archive: ui.Hex("#6A4FD6"),
			Junk:    ui.Hex("#B56A00"),
			Deleted: ui.Hex("#D6453A"),
			Custom:  ui.Hex("#6B6F78"),
		},
		Avatar: [AvatarToneCount]AvatarTone{
			{Fill: ui.Hex("#DCEBFA"), Ink: ui.Hex("#0A4F94")},
			{Fill: ui.Hex("#EAE3FA"), Ink: ui.Hex("#5B34B0")},
			{Fill: ui.Hex("#FBEBD3"), Ink: ui.Hex("#8A4B00")},
			{Fill: ui.Hex("#D7F1EC"), Ink: ui.Hex("#0F6B5C")},
		},
	}
}

// Dark returns the Hybrid dark palette.
func Dark() Palette {
	return Palette{
		Dark:         true,
		Window:       ui.Hex("#111214"),
		Chrome:       ui.Hex("#111214"),
		Navigation:   ui.Hex("#18191C"),
		List:         ui.Hex("#1A1B1E"),
		Content:      ui.Hex("#1F2125"),
		Card:         ui.Hex("#1F2125"),
		Elevated:     ui.Hex("#272A2F"),
		SegmentThumb: ui.Hex("#3A3D44"),
		Muted:        ui.Hex("#161719"),
		Input:        ui.Hex("#141517"),
		ListHead:     ui.Hex("#18191C"),
		ListHover:    ui.Hex("#FFFFFF0A"),
		ListActive:   ui.Hex("#1F6BE033"),
		Active:       ui.Hex("#FFFFFF14"),
		Overlay:      ui.Hex("#0000008C"),

		Divider:        ui.Hex("#FFFFFF12"),
		HairlineStrong: ui.Hex("#FFFFFF21"),
		ControlBorder:  ui.Hex("#70747C"),

		ShadowKey:     ui.Hex("#00000080"),
		ShadowAmbient: ui.Hex("#00000059"),

		Text:         ui.Hex("#ECECEE"),
		TextMuted:    ui.Hex("#C0C3C9"),
		TextSubtle:   ui.Hex("#8F939B"),
		TextDisabled: ui.Hex("#62656C"),
		TextAccent:   ui.Hex("#7CB2FF"),

		Secondary:        ui.Hex("#272A2F"),
		SecondaryHover:   ui.Hex("#2F3339"),
		SecondaryPressed: ui.Hex("#383C44"),

		Primary: ui.Hex("#1F6BE0"),
		// The design's #3B7FF0 hover drops white text to 3.83:1, so the
		// hover is the lighter step that still keeps 4.5:1.
		PrimaryHover:   ui.Hex("#2672E6"),
		PrimaryPressed: ui.Hex("#1859C0"),
		OnPrimary:      ui.Hex("#FFFFFF"),
		Ring:           ui.Hex("#7CB2FF"),

		CaptionClose:   ui.Hex("#C42B1C"),
		OnCaptionClose: ui.Hex("#FFFFFF"),

		CalendarPrimary: ui.Hex("#4B93FF"),

		Info:        Status{Base: ui.Hex("#7CB2FF"), OnBase: ui.Hex("#111214")},
		Success:     Status{Base: ui.Hex("#5FD08F"), OnBase: ui.Hex("#111214")},
		Warning:     Status{Base: ui.Hex("#F0C255"), OnBase: ui.Hex("#111214")},
		Danger:      Status{Base: ui.Hex("#FF8A80"), OnBase: ui.Hex("#111214")},
		InfoSoft:    ui.Hex("#1F6BE026"),
		SuccessSoft: ui.Hex("#5FD08F1F"),
		WarningSoft: ui.Hex("#F0C2551F"),
		DangerSoft:  ui.Hex("#FF8A801F"),

		Glass: Glass{
			Toolbar: ui.Hex("#1F2125CC"),
			Banner:  ui.Hex("#1C2533CC"),
			Modal:   ui.Hex("#1F2125F0"),
			Menu:    ui.Hex("#272A2FE6"),
			Rim:     ui.Hex("#FFFFFF1A"),
			Edge:    ui.Hex("#00000080"),
			Pill:    ui.Hex("#2A2D33B8"),
			PillRim: ui.Hex("#FFFFFF17"),
		},
		Folder: FolderHues{
			Inbox:   ui.Hex("#4B93FF"),
			Drafts:  ui.Hex("#F06FB4"),
			Sent:    ui.Hex("#45B8F0"),
			Archive: ui.Hex("#9D86FF"),
			Junk:    ui.Hex("#F2B33D"),
			Deleted: ui.Hex("#FF7A6B"),
			Custom:  ui.Hex("#A3A7AF"),
		},
		Avatar: [AvatarToneCount]AvatarTone{
			{Fill: ui.Hex("#1E3550"), Ink: ui.Hex("#A9D0FF")},
			{Fill: ui.Hex("#312A50"), Ink: ui.Hex("#CDBDFF")},
			{Fill: ui.Hex("#433219"), Ink: ui.Hex("#F6CF8F")},
			{Fill: ui.Hex("#183A36"), Ink: ui.Hex("#93E0D1")},
		},
	}
}

// For returns the dark palette when dark is true and the light one otherwise.
func For(dark bool) Palette {
	if dark {
		return Dark()
	}
	return Light()
}
