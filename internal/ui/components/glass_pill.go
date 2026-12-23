package components

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// GlassPillAction is one icon button of a [GlassPillGroup].
type GlassPillAction struct {
	// ID is unique among the group's actions and keys the button.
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
	// Focus is an optional handle owned by the caller.
	Focus *ui.Handle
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

// GlassPillGroup builds a frosted capsule of icon buttons split by hairlines,
// with a soft shadow and a 1 px inner highlight. The capsule is a toolbar named
// label, so assistive technology reads its buttons as a group.
//
// The fill is the palette's translucent Glass.Pill over whatever is behind it.
// MyGo's own glass material paints a fixed lightened surface that ignores the
// palette, so it could not keep the design's colors or its contrast.
func GlassPillGroup(id, label string, actions ...GlassPillAction) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): .Background(p.Glass.Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Glass.PillRim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Shadow(p.ShadowAmbient) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .InsetShadow(p.Glass.Rim) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Toolbar(func() {
		for i, a := range actions {
			if i > 0 {
				// TODO(mygo 1.0): .Background(p.HairlineStrong) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Key("divider-"+a.ID).
					Style(s.Width(1), s.Height(theme.Scaled(glassDividerHeight)), s.NoShrink(true), s.Background(p.HairlineStrong))
			}
			GlassIconButton(a)
		}
	}).Key(id).
		Label(label).
		Style(s.Height(theme.Scaled(glassPillHeight)), s.Align(s.Center), s.Gap(1), s.Padding(0, glassPillPadding, 0, glassPillPadding), s.Background(p.Glass.Pill), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim), s.Radius(theme.RadiusPill), s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: p.ShadowAmbient}, s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: p.Glass.Rim, Inset: true}))
}

// GlassIconButton builds one icon button of a glass capsule: a pill-shaped
// target with a glyph, a tooltip and an accessible name. An active action keeps
// a wash behind its glyph, and a disabled one dims it.
func GlassIconButton(a GlassPillAction) ui.Element {
	p := theme.Of()
	btn := ui.ButtonBase().Key(a.ID).
		Label(a.Label).
		Style(s.Width(theme.Scaled(glassButtonWidth)), s.Height(theme.Scaled(glassButtonHeight)), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill)).
		Disabled(a.Disabled)
	if a.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		btn.Bind(a.Focus)
	}
	if a.KeepFocus {
		btn.KeepFocus()
	}
	tooltip := a.Tooltip
	if tooltip == "" {
		tooltip = a.Label
	}
	if text := a.Shortcut.Text(); text != "" {
		tooltip += " (" + text + ")"
	}
	btn.Tooltip(tooltip)
	if a.Toggle {
		btn.Role(ui.RoleToggleButton).Checked(a.Active)
	}
	a.Shortcut.Describe(btn)

	glyph := p.TextMuted
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case a.Disabled:
		glyph = p.TextDisabled
	case btn.Pressed():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Active)
		glyph = p.Text
	case a.Active:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListActive)
		glyph = p.TextAccent
	case btn.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListHover)
		glyph = p.Text
	}
	if a.OnClick != nil {
		btn.OnClick(a.OnClick)
		if !a.Disabled {
			a.Shortcut.OnWindow(a.OnClick)
		}
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(glyph) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		icon := ui.Icon(a.Icon).Style(s.FontSize(theme.Scaled(glassGlyphSize)), s.TextColor(glyph), s.Margin(0, s.AutoMargin))
		if a.Spin {
			// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
			// TODO(mygo 1.0): animations keyed on an element are gone: ui.Loop(period, ease), made once (see docs/ui/migration.md#animation)
			icon.Rotate(icon.Loop("spin", glassSpinPeriod, ui.Linear) * 360)
		}
	})
	if a.Menu != nil && !a.Disabled {
		btn.PopoverMenuButton(a.Menu, GlassMenuButtonOptions())
	}
	return btn
}
