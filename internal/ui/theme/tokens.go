package theme

// Spacing scale in device-independent pixels, on a 4 px grid.
const (
	SpaceXXS float32 = 2
	SpaceXS  float32 = 4
	SpaceS   float32 = 8
	SpaceM   float32 = 12
	SpaceL   float32 = 16
	SpaceXL  float32 = 24
	SpaceXXL float32 = 32
)

// Corner radii. RadiusXS rounds a small chip or a segment thumb, RadiusS a
// control, RadiusM a card or a menu and RadiusL a dialog. Controls, rows and
// navigation items use RadiusControl; cards, notices and popovers use
// RadiusCard; RadiusPill rounds a tag or a pill fully.
const (
	RadiusXS float32 = 6
	RadiusS  float32 = 8
	RadiusM  float32 = 12
	RadiusL  float32 = 16

	RadiusControl         = RadiusS
	RadiusCard            = RadiusM
	RadiusPill    float32 = 999
)

// Layout metrics in device-independent pixels at the usual text size, from the
// design's length tokens. A length that holds a line of text is passed through
// [Scaled] by the widget that uses it.
const (
	// TitleBarHeight is the height of the window's title bar and
	// CaptionButtonWidth the width of each of its caption buttons.
	TitleBarHeight     float32 = 44
	CaptionButtonWidth float32 = 46
	// PaneHeaderHeight is the height of a pane's header.
	PaneHeaderHeight float32 = 52

	// AppRailWidth is the width of the app rail, AppRailItemSize the size of
	// each of its destinations and SidebarWidth the width of the sidebar.
	AppRailWidth    float32 = 56
	AppRailItemSize float32 = 40
	SidebarWidth    float32 = 248

	// MenuWidth and MenuRowHeight size a menu and each of its rows.
	MenuWidth     float32 = 248
	MenuRowHeight float32 = 30

	// ControlHeight and ControlHeightSmall size a control, and NavItemHeight
	// a navigation item.
	ControlHeight      float32 = 32
	ControlHeightSmall float32 = 28
	NavItemHeight      float32 = 34

	// Avatar sizes.
	AvatarSmall  float32 = 28
	AvatarMedium float32 = 32
	AvatarLarge  float32 = 40
	AvatarXL     float32 = 64
)

// Typography sizes in device-independent pixels at the usual text size. Body
// is the base size of the interface; weight, not size, separates body from
// strong body. A view reads them through [Caption], [Body], [BodyLarge],
// [Heading], [Subtitle] and [Title], which follow the desktop's text size.
const (
	fontCaption   float32 = 12
	fontBody      float32 = 14
	fontBodyLarge float32 = 15
	fontHeading   float32 = 17
	fontSubtitle  float32 = 20
	fontTitle     float32 = 24
)

// Focus ring metrics. The ring is drawn by MyGo only for keyboard focus.
const (
	FocusRingWidth  float32 = 2
	FocusRingOffset float32 = 1
)

// StatusTintOpacity is the alpha of the tone color drawn behind a status
// message.
const StatusTintOpacity float32 = 0.12

// NavigationTintOpacity is the alpha of the navigation surface when the window
// shows a vibrancy material behind it. Content panes never use it.
const NavigationTintOpacity float32 = 0.72
