// Package theme holds the Hybrid design tokens of the application, in a light
// and a dark palette, and turns them into a MyGo [ui.Theme].
//
// The Hybrid look is crisp neutral surfaces split by 1 px hairlines, with
// translucent glass only on toolbar groups, banners, menus and modals. Tokens
// use 8 px control corners, 12 px card corners and strong control outlines so
// that unselected inputs keep a 3:1 contrast. The package is domain-agnostic
// and imports nothing but MyGo and the standard library.
package theme

import s "github.com/egoist/mygo/style"

// Status is the pair of colors a status tone is drawn with: Base is the
// full-strength tone, for icons and borders, and OnBase is the text color that
// stands out on a Base fill.
type Status struct {
	Base, OnBase s.Color
}

// Glass holds the translucent fills and strokes of the frosted surfaces. Each
// fill is meant to sit over whatever is behind it, so composite it with
// [ui.Color.Over] when a contrast or an exact color matters.
type Glass struct {
	// Toolbar fills a toolbar group, Banner a notice bar, Modal a dialog and
	// Menu a menu, a link preview and a toast.
	Toolbar, Banner, Modal, Menu s.Color
	// Rim is the inner highlight of a glass surface and Edge its outer
	// stroke.
	Rim, Edge s.Color
	// Pill fills the capsule that groups toolbar actions and PillRim
	// outlines it.
	Pill, PillRim s.Color
}

// FolderHues are the hues of the folder icons in the navigation pane.
type FolderHues struct {
	Inbox, Drafts, Sent, Archive, Junk, Deleted, Custom s.Color
}

// AvatarTone is a tinted avatar: Ink is the initials or glyph and Fill the
// disc behind it.
type AvatarTone struct {
	Fill, Ink s.Color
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
	// dark reports whether this is the dark palette. It means nothing in the
	// tokens [Of] returns, which hold both; ask [IsDark] in a binding instead.
	dark bool
	// adaptive marks the tokens of Of.
	adaptive bool

	// Window is the shell behind every pane. Chrome is the title bar and the
	// app rail, which read as the same surface.
	Window s.Color
	Chrome s.Color

	Navigation s.Color
	List       s.Color
	Content    s.Color
	Card       s.Color
	Elevated   s.Color
	// SegmentThumb is the raised thumb of a segmented control.
	SegmentThumb s.Color
	// Muted fills quiet regions such as a tag or a disabled field.
	Muted s.Color
	// Input fills a text input.
	Input s.Color
	// ListHead, ListHover and ListActive fill the header, the hovered row
	// and the selected row of a list. ListHover and ListActive are
	// translucent, and ListActive is a tint of the primary color so the row
	// text keeps its contrast.
	ListHead   s.Color
	ListHover  s.Color
	ListActive s.Color
	// Active is the pressed wash of a quiet control.
	Active s.Color
	// Overlay dims the content behind a dialog.
	Overlay s.Color

	// Divider is a hairline between regions and HairlineStrong a firmer one.
	// ControlBorder outlines controls and is strong enough for 3:1 against
	// the surfaces.
	Divider        s.Color
	HairlineStrong s.Color
	ControlBorder  s.Color

	// ShadowKey and ShadowAmbient are the colors of a raised surface's sharp
	// and soft shadows.
	ShadowKey     s.Color
	ShadowAmbient s.Color

	// Text is the primary text color, TextMuted the secondary one,
	// TextSubtle the tertiary one (still 4.5:1), TextDisabled the color of
	// text that cannot be used and TextAccent the color of text that stands
	// for the primary accent.
	Text         s.Color
	TextMuted    s.Color
	TextSubtle   s.Color
	TextDisabled s.Color
	TextAccent   s.Color

	// Secondary* fill neutral buttons and their hovered and pressed states.
	Secondary        s.Color
	SecondaryHover   s.Color
	SecondaryPressed s.Color

	// Primary is the accent: primary buttons, selection pills and the
	// checked state. OnPrimary is the text color on it.
	Primary        s.Color
	PrimaryHover   s.Color
	PrimaryPressed s.Color
	OnPrimary      s.Color
	// Ring is the keyboard focus ring. It keeps at least 3:1 contrast against
	// the surfaces it is drawn over, which is what an offset ring needs; it is
	// not tuned against primary-colored controls.
	Ring s.Color

	// CaptionClose is the fill of the window's close button while it is
	// hovered, and OnCaptionClose its glyph.
	CaptionClose   s.Color
	OnCaptionClose s.Color

	// CalendarPrimary is the accent of a calendar with no color of its own.
	// The dark one is lighter than Primary, so it keeps 3:1 over the selected
	// row tint.
	CalendarPrimary s.Color

	Info    Status
	Success Status
	Warning Status
	Danger  Status
	// InfoSoft, SuccessSoft, WarningSoft and DangerSoft are the translucent
	// tints of a tone, for a badge or a banner behind text.
	InfoSoft    s.Color
	SuccessSoft s.Color
	WarningSoft s.Color
	DangerSoft  s.Color

	Glass  Glass
	Folder FolderHues
	// Avatar holds the tinted avatar pairs: blue, violet, amber and teal.
	Avatar [AvatarToneCount]AvatarTone
}

// Light returns the Hybrid light palette.
func Light() Palette {
	return Palette{
		Window:       s.Hex("#ECEEF1"),
		Chrome:       s.Hex("#ECEEF1"),
		Navigation:   s.Hex("#F5F6F8"),
		List:         s.Hex("#FBFBFC"),
		Content:      s.Hex("#FFFFFF"),
		Card:         s.Hex("#FFFFFF"),
		Elevated:     s.Hex("#FFFFFF"),
		SegmentThumb: s.Hex("#FFFFFF"),
		Muted:        s.Hex("#F3F4F6"),
		Input:        s.Hex("#FFFFFF"),
		ListHead:     s.Hex("#F5F6F8"),
		ListHover:    s.Hex("#1418200A"),
		ListActive:   s.Hex("#1F6BE01A"),
		Active:       s.Hex("#14182012"),
		Overlay:      s.Hex("#1418203D"),

		Divider:        s.Hex("#14182014"),
		HairlineStrong: s.Hex("#14182026"),
		ControlBorder:  s.Hex("#80848C"),

		ShadowKey:     s.Hex("#14182024"),
		ShadowAmbient: s.Hex("#1418200F"),

		Text:         s.Hex("#17181B"),
		TextMuted:    s.Hex("#43464D"),
		TextSubtle:   s.Hex("#5F636B"),
		TextDisabled: s.Hex("#9A9EA6"),
		TextAccent:   s.Hex("#1559C4"),

		Secondary:        s.Hex("#F1F2F4"),
		SecondaryHover:   s.Hex("#E6E8EC"),
		SecondaryPressed: s.Hex("#DCE0E6"),

		Primary:        s.Hex("#1F6BE0"),
		PrimaryHover:   s.Hex("#1859C0"),
		PrimaryPressed: s.Hex("#144BA3"),
		OnPrimary:      s.Hex("#FFFFFF"),
		Ring:           s.Hex("#0F3D8A"),

		CaptionClose:   s.Hex("#C42B1C"),
		OnCaptionClose: s.Hex("#FFFFFF"),

		CalendarPrimary: s.Hex("#1F6BE0"),

		Info:        Status{Base: s.Hex("#1559C4"), OnBase: s.Hex("#FFFFFF")},
		Success:     Status{Base: s.Hex("#1A7F37"), OnBase: s.Hex("#FFFFFF")},
		Warning:     Status{Base: s.Hex("#8A5A00"), OnBase: s.Hex("#FFFFFF")},
		Danger:      Status{Base: s.Hex("#B42318"), OnBase: s.Hex("#FFFFFF")},
		InfoSoft:    s.Hex("#1F6BE01A"),
		SuccessSoft: s.Hex("#1A7F371A"),
		WarningSoft: s.Hex("#D4A0171F"),
		DangerSoft:  s.Hex("#B423181A"),

		Glass: Glass{
			Toolbar: s.Hex("#FFFFFFCC"),
			Banner:  s.Hex("#EDF3FCCC"),
			Modal:   s.Hex("#FFFFFFEB"),
			Menu:    s.Hex("#FCFCFDE6"),
			Rim:     s.Hex("#FFFFFFCC"),
			Edge:    s.Hex("#1418201F"),
			Pill:    s.Hex("#F1F2F4CC"),
			PillRim: s.Hex("#14182014"),
		},
		Folder: FolderHues{
			Inbox:   s.Hex("#1F6FE0"),
			Drafts:  s.Hex("#C2307F"),
			Sent:    s.Hex("#0B84C6"),
			Archive: s.Hex("#6A4FD6"),
			Junk:    s.Hex("#B56A00"),
			Deleted: s.Hex("#D6453A"),
			Custom:  s.Hex("#6B6F78"),
		},
		Avatar: [AvatarToneCount]AvatarTone{
			{Fill: s.Hex("#DCEBFA"), Ink: s.Hex("#0A4F94")},
			{Fill: s.Hex("#EAE3FA"), Ink: s.Hex("#5B34B0")},
			{Fill: s.Hex("#FBEBD3"), Ink: s.Hex("#8A4B00")},
			{Fill: s.Hex("#D7F1EC"), Ink: s.Hex("#0F6B5C")},
		},
	}
}

// Dark returns the Hybrid dark palette.
func Dark() Palette {
	return Palette{
		dark:         true,
		Window:       s.Hex("#111214"),
		Chrome:       s.Hex("#111214"),
		Navigation:   s.Hex("#18191C"),
		List:         s.Hex("#1A1B1E"),
		Content:      s.Hex("#1F2125"),
		Card:         s.Hex("#1F2125"),
		Elevated:     s.Hex("#272A2F"),
		SegmentThumb: s.Hex("#3A3D44"),
		Muted:        s.Hex("#161719"),
		Input:        s.Hex("#141517"),
		ListHead:     s.Hex("#18191C"),
		ListHover:    s.Hex("#FFFFFF0A"),
		ListActive:   s.Hex("#1F6BE033"),
		Active:       s.Hex("#FFFFFF14"),
		Overlay:      s.Hex("#0000008C"),

		Divider:        s.Hex("#FFFFFF12"),
		HairlineStrong: s.Hex("#FFFFFF21"),
		ControlBorder:  s.Hex("#70747C"),

		ShadowKey:     s.Hex("#00000080"),
		ShadowAmbient: s.Hex("#00000059"),

		Text:         s.Hex("#ECECEE"),
		TextMuted:    s.Hex("#C0C3C9"),
		TextSubtle:   s.Hex("#8F939B"),
		TextDisabled: s.Hex("#62656C"),
		TextAccent:   s.Hex("#7CB2FF"),

		Secondary:        s.Hex("#272A2F"),
		SecondaryHover:   s.Hex("#2F3339"),
		SecondaryPressed: s.Hex("#383C44"),

		Primary: s.Hex("#1F6BE0"),
		// The design's #3B7FF0 hover drops white text to 3.83:1, so the
		// hover is the lighter step that still keeps 4.5:1.
		PrimaryHover:   s.Hex("#2672E6"),
		PrimaryPressed: s.Hex("#1859C0"),
		OnPrimary:      s.Hex("#FFFFFF"),
		Ring:           s.Hex("#7CB2FF"),

		CaptionClose:   s.Hex("#C42B1C"),
		OnCaptionClose: s.Hex("#FFFFFF"),

		CalendarPrimary: s.Hex("#4B93FF"),

		Info:        Status{Base: s.Hex("#7CB2FF"), OnBase: s.Hex("#111214")},
		Success:     Status{Base: s.Hex("#5FD08F"), OnBase: s.Hex("#111214")},
		Warning:     Status{Base: s.Hex("#F0C255"), OnBase: s.Hex("#111214")},
		Danger:      Status{Base: s.Hex("#FF8A80"), OnBase: s.Hex("#111214")},
		InfoSoft:    s.Hex("#1F6BE026"),
		SuccessSoft: s.Hex("#5FD08F1F"),
		WarningSoft: s.Hex("#F0C2551F"),
		DangerSoft:  s.Hex("#FF8A801F"),

		Glass: Glass{
			Toolbar: s.Hex("#1F2125CC"),
			Banner:  s.Hex("#1C2533CC"),
			Modal:   s.Hex("#1F2125F0"),
			Menu:    s.Hex("#272A2FE6"),
			Rim:     s.Hex("#FFFFFF1A"),
			Edge:    s.Hex("#00000080"),
			Pill:    s.Hex("#2A2D33B8"),
			PillRim: s.Hex("#FFFFFF17"),
		},
		Folder: FolderHues{
			Inbox:   s.Hex("#4B93FF"),
			Drafts:  s.Hex("#F06FB4"),
			Sent:    s.Hex("#45B8F0"),
			Archive: s.Hex("#9D86FF"),
			Junk:    s.Hex("#F2B33D"),
			Deleted: s.Hex("#FF7A6B"),
			Custom:  s.Hex("#A3A7AF"),
		},
		Avatar: [AvatarToneCount]AvatarTone{
			{Fill: s.Hex("#1E3550"), Ink: s.Hex("#A9D0FF")},
			{Fill: s.Hex("#312A50"), Ink: s.Hex("#CDBDFF")},
			{Fill: s.Hex("#433219"), Ink: s.Hex("#F6CF8F")},
			{Fill: s.Hex("#183A36"), Ink: s.Hex("#93E0D1")},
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
