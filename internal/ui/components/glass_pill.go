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
	// glassSoloButtonWidth is the width of the one button of a pill, which
	// leaves the pill about as wide as it is high.
	glassSoloButtonWidth float32 = 28
	// toolbarButtonSize is the side of a [ToolbarIconButton].
	toolbarButtonSize float32 = 36
	// compactPillGap is the space between the buttons of a compact pill.
	compactPillGap float32 = 2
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
	// Text shows in place of the icon, as 13/500 text, and the button grows
	// to fit it. An action is a text action by whether it has Text when the
	// pill is built, and its Text follows the action after that.
	Text string
	// Static makes a text action a plain label with no button, as the
	// position in a pager.
	Static bool
	// Menu, when set, opens a menu instead of running OnClick.
	Menu func(m *ui.Menu)
	// DividerBefore draws a rule before the action in a pill that has
	// [GlassPillOptions.NoDividers], so that it sets groups of actions apart. It
	// never changes for an ID.
	DividerBefore bool
}

func (a GlassPillAction) id() string { return a.ID }

func (a GlassPillAction) tooltip() string {
	if a.Tooltip == "" {
		return tooltipText(a.Label, a.Shortcut)
	}
	return tooltipText(a.Tooltip, a.Shortcut)
}

// GlassPillOptions tunes a [GlassPillGroupWith].
type GlassPillOptions struct {
	// NoDividers leaves out the rule between actions, as in the formatting
	// bar of the composer.
	NoDividers bool
	// Compact is the formatting bar of the composer: square 32 px buttons with
	// 16 px glyphs, 2 px apart, and a pill that casts a shadow but has no inner
	// rim.
	Compact bool
	// Plain makes the pill a labeled group, not a toolbar. Tab visits each
	// button and the arrow keys stay with the page, as where the arrows page
	// through attachments.
	Plain bool
	// Segmented draws the pill as the design's icon switch: a flat track with
	// the active button raised on it, in place of the glass pill with rules
	// between its buttons.
	Segmented bool
	// Opaque fills the pill with its glass color laid over the card, so that a
	// pill floating over text hides it: MyGo draws no blur behind glass.
	Opaque bool
}

// GlassPillGroup is a toolbar named label, hidden while it has no actions. It
// fills with the palette's Glass.Pill, because MyGo's own glass material paints
// a fixed lightened surface that ignores the palette and its contrast. The
// button of a pill of one action is narrower.
func GlassPillGroup(id, label string, actions func() []GlassPillAction) ui.Element {
	return GlassPillGroupWith(id, label, GlassPillOptions{}, actions)
}

// GlassPillGroupWith is [GlassPillGroup] with options.
func GlassPillGroupWith(id, label string, opts GlassPillOptions, actions func() []GlassPillAction) ui.Element {
	p := theme.Of()
	first := firstID(actions, GlassPillAction.id)
	solo := func() bool { return len(get(actions)) == 1 }
	gap, shadow := s.Gap(1), s.Shadow(
		s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
		s.BoxShadow{Y: 1, Color: p.Glass.Rim, Inset: true},
	)
	button := func(action func() GlassPillAction) {
		if ui.Untrack(action).Static {
			glassLabel(action)
			return
		}
		glassButton(action, solo)
	}
	if opts.Compact {
		gap, shadow = s.Gap(compactPillGap), s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient})
		button = compactButton
	}
	if opts.Segmented {
		return segmentedIconSwitch(id, label, actions)
	}
	build := ui.Toolbar
	if opts.Plain {
		build = func(children func()) ui.Element { return ui.Row().Role(ui.RoleGroup).Children(children) }
	}
	return build(func() {
		eachItem(actions, GlassPillAction.id, func(action func() GlassPillAction) {
			id := ui.Untrack(action).ID
			if !opts.NoDividers {
				ui.Show(func() bool { return first.Get() != id }, glassDivider)
			} else if ui.Untrack(action).DividerBefore {
				glassDivider()
			}
			button(action)
		})
	}).
		Key(id).
		Label(label).
		Hidden(func() bool { return len(get(actions)) == 0 }).
		Style(
			s.Height(theme.Length(glassPillHeight)), s.Align(s.Center),
			gap, s.Padding(0, glassPillPadding), s.Radius(theme.RadiusPill),
			s.Background(pillFill(p, opts.Opaque)), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim),
			shadow,
		)
}

// pillFill is the fill of a pill: the palette's glass, or that glass over the
// card where the pill must hide what is under it.
func pillFill(p theme.Palette, opaque bool) s.Color {
	if opaque {
		return p.Glass.Pill.Over(p.Card)
	}
	return p.Glass.Pill
}

func glassDivider() {
	ui.Box().Style(
		s.Width(1), s.Height(theme.Length(glassDividerHeight)), s.NoShrink(true),
		s.Background(theme.Of().HairlineStrong),
	)
}

// compactButton is a button of a [GlassPillOptions.Compact] pill.
func compactButton(action func() GlassPillAction) {
	size := s.Of(
		s.Width(theme.Length(theme.ControlHeight)), s.Height(theme.Length(theme.ControlHeight)),
		s.Radius(theme.RadiusControl),
	)
	iconButton(action, size, theme.IconS, activeGlass(theme.Of()))
}

// GlassIconButton is a button for the inside of a glass pill.
func GlassIconButton(action func() GlassPillAction) ui.Element {
	return glassButton(action, nil)
}

func glassButton(action func() GlassPillAction, solo func() bool) ui.Element {
	size := s.Of(
		s.Width(theme.Length(glassButtonWidth)), s.Height(theme.Length(glassButtonHeight)), s.Radius(theme.RadiusPill),
	)
	if solo != nil {
		size = s.Of(size, s.Dynamic(func() s.Attr {
			if solo() {
				return s.Width(theme.Scaled(glassSoloButtonWidth))
			}
			return s.Of()
		}))
	}
	return iconButton(action, size, glassGlyphSize, activeGlass(theme.Of()))
}

// ToolbarIconButton is a standalone icon button for a pane header: a square
// with no surface of its own at rest. Inside a glass pill use [GlassIconButton].
// glyph is the icon's size in pixels at the usual text size.
func ToolbarIconButton(action func() GlassPillAction, glyph float32) ui.Element {
	return GhostIconButton(action, toolbarButtonSize, glyph)
}

// GhostIconButton is [ToolbarIconButton] of another side, such as the 28 px
// buttons of a month header or a details panel. side and glyph are in pixels at
// the usual text size.
func GhostIconButton(action func() GlassPillAction, side, glyph float32) ui.Element {
	size := s.Of(
		s.Width(theme.Length(side)), s.Height(theme.Length(side)),
		s.Radius(theme.RadiusControl),
	)
	return iconButton(action, size, glyph, activeGlass(theme.Of()))
}

// iconButton is the button of [GlassIconButton] and [ToolbarIconButton], which
// differ in their size, corners and the look of the active one.
func iconButton(action func() GlassPillAction, size s.Attr, glyph float32, activeLook s.Attr) ui.Element {
	p := theme.Of()
	fixed := ui.Untrack(action)
	active := func() bool { return action().Active }
	click := func() {
		if fn := action().OnClick; fn != nil {
			fn()
		}
	}
	if fixed.Text != "" {
		size = s.Of(size, s.Width(s.Auto), s.MinWidth(theme.Length(glassButtonWidth)), s.Padding(0, theme.SpaceS))
	}
	btn := ui.ButtonBase().Key(fixed.ID).
		Label(func() string { return action().Label }).
		Tooltip(func() string { return action().tooltip() }).
		Disabled(func() bool { return action().Disabled }).
		OnClick(click).
		Style(
			size, s.NoShrink(true), s.Padding(0),
			s.TextColor(p.TextMuted),
			s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
			s.When(active, activeLook),
			s.Pressed(s.Background(p.Active), s.TextColor(p.Text)),
			s.Disabled(s.Background(s.Transparent), s.TextColor(p.TextDisabled)),
		).
		Children(func() {
			if fixed.Text != "" {
				glassText(action)
				return
			}
			glassGlyph(action, glyph)
		})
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

func glassGlyph(action func() GlassPillAction, size float32) {
	icon := func(more ...s.Attr) {
		ui.Icon(func() *ui.SVG { return action().Icon }).
			Style(s.FontSize(theme.Length(size)), s.Margin(0, s.AutoMargin)).
			Style(more...)
	}
	ui.Show(func() bool { return action().Spin }, func() {
		turn := ui.Loop(glassSpinPeriod, ui.Linear)
		icon(s.Rotate(func() float32 { return turn.Get() * 360 }))
	}, func() { icon() })
}

// glassText is the text of a text action.
func glassText(action func() GlassPillAction) ui.Element {
	return ui.Text(func() string { return action().Text }).
		Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.Margin(0, s.AutoMargin), s.NoWrap(true))
}

// glassLabel is a static text action: a label that sits among the buttons.
func glassLabel(action func() GlassPillAction) {
	glassText(action).Key(ui.Untrack(action).ID).
		Style(s.Padding(0, theme.SpaceXS), s.TextColor(theme.Of().Text))
}

// segmentedIconSwitch is the track of [GlassPillOptions.Segmented]. It keeps
// the toolbar and toggle button roles of the glass pill.
func segmentedIconSwitch(id, label string, actions func() []GlassPillAction) ui.Element {
	p := theme.Of()
	size := s.Of(
		s.Width(theme.Length(pillIconSegmentWidth)), s.Height(theme.Length(theme.ControlHeightSmall)),
		s.Radius(theme.RadiusPill),
	)
	return ui.Toolbar(func() {
		eachItem(actions, GlassPillAction.id, func(action func() GlassPillAction) {
			iconButton(action, size, pillIconSize, raisedPill(p))
		})
	}).
		Key(id).
		Label(label).
		Hidden(func() bool { return len(get(actions)) == 0 }).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.Align(s.Center),
			s.Gap(pillSegmentGap), s.Padding(pillTrackPadding), s.Radius(theme.RadiusPill),
			s.Background(p.Active),
		)
}
