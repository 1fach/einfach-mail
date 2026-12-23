package components

import (
	"time"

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
func GlassPillGroup(c *ui.Context, id, label string, actions ...GlassPillAction) ui.Element {
	p := theme.Of(c)
	return ui.Toolbar(c.Key(id), func() {
		for i, a := range actions {
			if i > 0 {
				ui.Box(c.Key("divider-"+a.ID)).
					Size(1, theme.Scaled(c, glassDividerHeight)).
					Shrink(0).
					Background(p.HairlineStrong)
			}
			GlassIconButton(c, a)
		}
	}).
		Label(label).
		Height(theme.Scaled(c, glassPillHeight)).
		AlignItems(ui.Center).
		Gap(1).
		PaddingX(glassPillPadding).
		Background(p.Glass.Pill).
		Border(1, p.Glass.PillRim).
		Radius(theme.RadiusPill).
		Shadow(0, 2, 8, 0, p.ShadowAmbient).
		InsetShadow(0, 1, 0, 0, p.Glass.Rim)
}

// GlassIconButton builds one icon button of a glass capsule: a pill-shaped
// target with a glyph, a tooltip and an accessible name. An active action keeps
// a wash behind its glyph, and a disabled one dims it.
func GlassIconButton(c *ui.Context, a GlassPillAction) ui.Element {
	p := theme.Of(c)
	btn := ui.ButtonBase(c.Key(a.ID)).
		Label(a.Label).
		Size(theme.Scaled(c, glassButtonWidth), theme.Scaled(c, glassButtonHeight)).
		Shrink(0).
		Padding(0).
		Radius(theme.RadiusPill).
		Disabled(a.Disabled)
	if a.Focus != nil {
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
	switch {
	case a.Disabled:
		glyph = p.TextDisabled
	case btn.Pressed():
		btn.Background(p.Active)
		glyph = p.Text
	case a.Active:
		btn.Background(p.ListActive)
		glyph = p.TextAccent
	case btn.Hovered():
		btn.Background(p.ListHover)
		glyph = p.Text
	}
	if a.OnClick != nil {
		btn.OnClick(a.OnClick)
		if !a.Disabled {
			a.Shortcut.OnWindow(c, a.OnClick)
		}
	}
	btn.Children(func() {
		icon := ui.Icon(c, a.Icon).FontSize(theme.Scaled(c, glassGlyphSize)).TextColor(glyph).Margin(0, ui.Auto)
		if a.Spin {
			icon.Rotate(icon.Loop("spin", glassSpinPeriod, ui.Linear) * 360)
		}
	})
	if a.Menu != nil && !a.Disabled {
		btn.PopoverMenuButton(a.Menu, GlassMenuButtonOptions(c))
	}
	return btn
}
