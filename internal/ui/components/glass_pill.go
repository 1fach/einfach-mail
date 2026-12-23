package components

import (
	"time"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	glassPillHeight    float32 = 34
	glassPillPadding   float32 = 3
	glassButtonWidth   float32 = 36
	glassButtonHeight  float32 = 28
	glassGlyphSize     float32 = 18
	glassDividerHeight float32 = 16
	glassSpinPeriod            = time.Second
)

type GlassPillAction struct {
	// ID is unique among the group's actions. For an ID, the Shortcut, Toggle,
	// Focus, KeepFocus and presence of a Menu never change.
	ID    string
	Label string
	// Tooltip replaces the label as the tooltip. A Shortcut adds its text.
	Tooltip string
	Icon    *ui.SVG
	// Shortcut runs OnClick from anywhere in the window while the action is
	// enabled.
	Shortcut Shortcut
	Disabled bool
	Active   bool
	// Toggle makes assistive technology hear Active as the state of a toggle
	// button.
	Toggle  bool
	Focus   *FocusTarget
	OnClick func()
	// KeepFocus leaves the keyboard focus and a text field's selection in place
	// on press, for a formatting pill that acts on that text.
	KeepFocus bool
	Spin      bool
	// Menu, when set, opens a menu instead of running OnClick.
	Menu func(m *ui.Menu)
}

func (a GlassPillAction) id() string { return a.ID }

func (a GlassPillAction) tooltip() string {
	if a.Tooltip == "" {
		return tooltipText(a.Label, a.Shortcut)
	}
	return tooltipText(a.Tooltip, a.Shortcut)
}

// GlassPillGroup is a toolbar named label, hidden while it has no actions. It
// fills with the palette's Glass.Pill, because MyGo's own glass material paints
// a fixed lightened surface that ignores the palette and its contrast.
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
