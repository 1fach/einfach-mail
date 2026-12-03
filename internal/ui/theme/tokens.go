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

// Corner radii. Controls, rows and navigation items use RadiusControl; cards,
// notices and popovers use RadiusCard; RadiusPill rounds a tag or a pill
// fully.
const (
	RadiusControl float32 = 4
	RadiusCard    float32 = 8
	RadiusPill    float32 = 999
)

// Typography sizes in device-independent pixels. Body is the base size of the
// interface; weight, not size, separates body from strong body.
const (
	FontCaption  float32 = 12
	FontBody     float32 = 14
	FontSubtitle float32 = 20
	FontTitle    float32 = 24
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
