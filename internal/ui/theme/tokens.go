package theme

// Spacing scale in device-independent pixels, on a 4 px grid with a 2 px half step.
const (
	SpaceXXS float32 = 2
	SpaceXS  float32 = 4
	SpaceS   float32 = 8
	SpaceM   float32 = 12
	SpaceL   float32 = 16
	SpaceXL  float32 = 24
	SpaceXXL float32 = 32
)

// Corner radii. RadiusXS rounds a small chip or a segment thumb and RadiusL a
// dialog. Controls, rows and navigation items use RadiusControl. Cards, notices
// and popovers use RadiusCard.
const (
	RadiusXS float32 = 6
	RadiusS  float32 = 8
	RadiusM  float32 = 12
	RadiusL  float32 = 16

	RadiusControl         = RadiusS
	RadiusCard            = RadiusM
	RadiusPill    float32 = 999
)

// Layout metrics in device-independent pixels at the usual text size. The
// widget using a length that holds a line of text passes it through [Scaled].
const (
	TitleBarHeight     float32 = 44
	CaptionButtonWidth float32 = 46
	PaneHeaderHeight   float32 = 52

	AppRailWidth    float32 = 56
	AppRailItemSize float32 = 40
	SidebarWidth    float32 = 248

	MenuWidth     float32 = 248
	MenuRowHeight float32 = 30

	ControlHeight      float32 = 32
	ControlHeightSmall float32 = 28
	NavItemHeight      float32 = 34

	AvatarSmall  float32 = 28
	AvatarMedium float32 = 32
	AvatarLarge  float32 = 40
	AvatarXL     float32 = 64
)

// Typography sizes at the usual text size. Read them through [Caption], [Body],
// [BodyLarge], [Subhead], [Subtitle] and [Title], which follow the desktop's
// text size. Weight, not size, separates body from strong body.
const (
	fontCaption   float32 = 12
	fontBody      float32 = 14
	fontBodyLarge float32 = 15
	fontSubhead   float32 = 17
	fontSubtitle  float32 = 20
	fontTitle     float32 = 24
)

// MyGo draws the focus ring only for keyboard focus.
const (
	FocusRingWidth  float32 = 2
	FocusRingOffset float32 = 1
)

const StatusTintOpacity float32 = 0.12

// NavigationTintOpacity applies only over a vibrancy material. Content panes
// never use it.
const NavigationTintOpacity float32 = 0.72
