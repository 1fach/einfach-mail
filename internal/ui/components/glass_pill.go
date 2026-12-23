package components

import (
	"time"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	// glassPillHeight is the capsule's height and glassPillPadding the room
	// between its rim and the first and last button.
	glassPillHeight  float32 = 34
	glassPillPadding float32 = 3
	// glassButtonWidth and glassButtonHeight size one icon button inside the
	// capsule, and glassGlyphSize its glyph.
	glassButtonWidth  float32 = 36
	glassButtonHeight float32 = 28
	glassGlyphSize    float32 = 18
	// glassDividerHeight is the height of the hairline between two buttons.
	glassDividerHeight float32 = 16
	// glassSpinPeriod is the time a spinning glyph takes for one turn.
	glassSpinPeriod = time.Second
)

// GlassPillAction is one icon button of a [GlassPillGroup].
type GlassPillAction struct {
	// ID is unique among the group's actions and keys the button. The
	// Shortcut, Toggle, Focus and KeepFocus of an ID, and whether it has a
	// Menu, never change.
	ID string
	// Label is the button's accessible name, and its tooltip unless Tooltip
	// is set.
	Label string
	// Tooltip replaces the label as the tooltip. A Shortcut adds its text.
	Tooltip string
	Icon    *ui.SVG
	// Shortcut runs OnClick from anywhere in the window while the action is
	// enabled, and is announced to assistive technology.
	Shortcut Shortcut
	Disabled bool
	// Active marks an action that is switched on, such as a flagged message
	// or a menu that is open. It shows an accent wash behind the glyph.
	Active bool
	// Toggle makes the action a toggle button, so assistive technology hears
	// whether it is on: Active is its state.
	Toggle bool
	// Focus is an optional target owned by the caller.
	Focus *FocusTarget
	// OnClick runs when the button is activated.
	OnClick func()
	// KeepFocus leaves the keyboard focus, and a text field's selection, where
	// they are while the button is pressed: a formatting pill that acts on the
	// text the user is editing.
	KeepFocus bool
	// Spin turns the glyph smoothly, once a second, while true: the action is
	// busy, as Sync is while a sync runs.
	Spin bool
	// Menu, when set, makes the button a menu button: it opens a frosted
	// glass menu below it, filled by Menu, instead of running OnClick.
	Menu func(m *ui.Menu)
}

func (a GlassPillAction) id() string { return a.ID }

func (a GlassPillAction) tooltip() string {
	if a.Tooltip == "" {
		return tooltipText(a.Label, a.Shortcut)
	}
	return tooltipText(a.Tooltip, a.Shortcut)
}

// GlassPillGroup builds a frosted capsule of icon buttons split by hairlines,
// with a soft shadow and a 1 px inner highlight. The capsule is a toolbar named
// label, so assistive technology reads its buttons as a group. It is hidden
// while it has no actions.
//
// The fill is the palette's translucent Glass.Pill over whatever is behind it.
// MyGo's own glass material paints a fixed lightened surface that ignores the
// palette, so it could not keep the design's colors or its contrast.
func GlassPillGroup(id, label string, actions func() []GlassPillAction) ui.Element {
	p := theme.Of()
	first := firstID(actions, GlassPillAction.id)
	return ui.Toolbar(func() {
		eachItem(actions, GlassPillAction.id, func(action func() GlassPillAction) {
			id := ui.Untrack(action).ID
			ui.Show(func() bool { return first.Get() != id }, glassDivider)
			GlassIconButton(action)
		})
	}).
		Key(id).
		Label(label).
		Hidden(func() bool { return len(get(actions)) == 0 }).
		Style(
			s.Height(theme.Length(glassPillHeight)), s.Align(s.Center),
			s.Gap(1), s.Padding(0, glassPillPadding), s.Radius(theme.RadiusPill),
			s.Background(p.Glass.Pill), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim),
			s.Shadow(
				s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
				s.BoxShadow{Y: 1, Color: p.Glass.Rim, Inset: true},
			),
		)
}

func glassDivider() {
	ui.Box().Style(
		s.Width(1), s.Height(theme.Length(glassDividerHeight)), s.NoShrink(true),
		s.Background(theme.Of().HairlineStrong),
	)
}

// GlassIconButton builds one icon button of a glass capsule: a pill-shaped
// target with a glyph, a tooltip and an accessible name. An active action keeps
// a wash behind its glyph, and a disabled one dims it.
func GlassIconButton(action func() GlassPillAction) ui.Element {
	p := theme.Of()
	fixed := ui.Untrack(action)
	active := func() bool { return action().Active }
	click := func() {
		if fn := action().OnClick; fn != nil {
			fn()
		}
	}
	btn := ui.ButtonBase().Key(fixed.ID).
		Label(func() string { return action().Label }).
		Tooltip(func() string { return action().tooltip() }).
		Disabled(func() bool { return action().Disabled }).
		OnClick(click).
		Style(
			s.Width(theme.Length(glassButtonWidth)), s.Height(theme.Length(glassButtonHeight)),
			s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
			s.TextColor(p.TextMuted),
			s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
			s.When(active, activeGlass(p)),
			s.Pressed(s.Background(p.Active), s.TextColor(p.Text)),
			s.Disabled(s.Background(s.Transparent), s.TextColor(p.TextDisabled)),
		).
		Children(func() { glassGlyph(action) })
	if fixed.KeepFocus {
		btn.KeepFocus()
	}
	if fixed.Toggle {
		btn.Role(ui.RoleToggleButton).Checked(active)
	}
	fixed.Focus.Bind(btn)
	fixed.Shortcut.Describe(btn)
	fixed.Shortcut.whileEnabled(func() bool { return !action().Disabled && action().OnClick != nil }, click)
	if fixed.Menu != nil {
		btn.PopoverMenuButton(GlassMenu(func(m *ui.Menu) {
			if fill := action().Menu; fill != nil {
				fill(m)
			}
		}))
	}
	return btn
}

func activeGlass(p theme.Palette) s.Attr {
	wash := s.Of(s.Background(p.ListActive), s.TextColor(p.TextAccent))
	return s.Of(wash, s.Hover(wash))
}

// glassGlyph draws the action's icon, turning it while the action spins.
func glassGlyph(action func() GlassPillAction) {
	icon := func(more ...s.Attr) {
		ui.Icon(func() *ui.SVG { return action().Icon }).
			Style(s.FontSize(theme.Length(glassGlyphSize)), s.Margin(0, s.AutoMargin)).
			Style(more...)
	}
	ui.Show(func() bool { return action().Spin }, func() {
		turn := ui.Loop(glassSpinPeriod, ui.Linear)
		icon(s.Rotate(func() float32 { return turn.Get() * 360 }))
	}, func() { icon() })
}
