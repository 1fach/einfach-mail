// Package theme holds the Hybrid design tokens in a light and a dark palette
// and turns them into a MyGo [ui.Theme]. Control outlines are strong enough
// that unselected inputs keep a 3:1 contrast. The package imports nothing but
// MyGo and the standard library.
package theme

import s "github.com/egoist/mygo/style"

// Status is a tone's Base, for icons and borders, and OnBase, for text on a
// Base fill.
type Status struct {
	Base, OnBase s.Color
}

// Glass fills are translucent: composite one with [ui.Color.Over] when a
// contrast or an exact color matters.
type Glass struct {
	// Menu also fills a link preview and a toast.
	Toolbar, Banner, Modal, Menu s.Color
	// Rim is the inner highlight of a glass surface and Edge its outer stroke.
	Rim, Edge s.Color
	// Pill fills the capsule that groups toolbar actions.
	Pill, PillRim s.Color
}

type FolderHues struct {
	Inbox, Drafts, Sent, Archive, Junk, Deleted, Custom s.Color
}

// AvatarTone's Ink colors the initials or glyph, and Fill the disc behind it.
type AvatarTone struct {
	Fill, Ink s.Color
}

const AvatarToneCount = 4

// Palette is one complete set of color tokens. Surfaces from back to front:
// Window, also called Chrome, is the shell; then Navigation, List, Content,
// Card (a grouped surface in a page) and Elevated (a popover or raised
// control).
type Palette struct {
	// dark reports whether this is the dark palette. It means nothing in the
	// tokens [Of] returns, which hold both; ask [IsDark] in a binding instead.
	dark     bool
	adaptive bool

	// Chrome, the title bar and app rail, reads as the same surface as Window.
	Window s.Color
	Chrome s.Color

	Navigation   s.Color
	List         s.Color
	Content      s.Color
	Card         s.Color
	Elevated     s.Color
	SegmentThumb s.Color
	Muted        s.Color
	Input        s.Color
	// ListHover and ListActive are translucent, and ListActive is a tint of the
	// primary color so that row text keeps its contrast.
	ListHead   s.Color
	ListHover  s.Color
	ListActive s.Color
	// Active is the pressed wash of a quiet control.
	Active  s.Color
	Overlay s.Color

	// ControlBorder is strong enough for 3:1 against the surfaces, and
	// HairlineStrong is a firmer hairline than Divider.
	Divider        s.Color
	HairlineStrong s.Color
	ControlBorder  s.Color

	ShadowKey     s.Color
	ShadowAmbient s.Color

	// TextSubtle is the tertiary text color and still 4.5:1. TextAccent is for text
	// that stands for the primary accent.
	Text         s.Color
	TextMuted    s.Color
	TextSubtle   s.Color
	TextDisabled s.Color
	TextAccent   s.Color

	Secondary        s.Color
	SecondaryHover   s.Color
	SecondaryPressed s.Color

	Primary        s.Color
	PrimaryHover   s.Color
	PrimaryPressed s.Color
	OnPrimary      s.Color
	// Ring is the keyboard focus ring. It keeps at least 3:1 contrast against
	// the surfaces it is drawn over, which is what an offset ring needs; it is
	// not tuned against primary-colored controls.
	Ring s.Color

	// CaptionClose fills the window's close button while it is hovered, and
	// OnCaptionClose is its glyph.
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
	// The Soft colors are translucent tints for behind text.
	InfoSoft    s.Color
	SuccessSoft s.Color
	WarningSoft s.Color
	DangerSoft  s.Color

	Glass  Glass
	Folder FolderHues
	// Avatar holds the blue, violet, amber and teal pairs.
	Avatar [AvatarToneCount]AvatarTone
}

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

func For(dark bool) Palette {
	if dark {
		return Dark()
	}
	return Light()
}
