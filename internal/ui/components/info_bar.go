package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// toneGlyphs are decorations, because assistive technology reads the bar's
// message.
var toneGlyphs = map[theme.Tone]*ui.SVG{
	theme.ToneInfo:    icons.Info,
	theme.ToneSuccess: icons.CheckCircle,
	theme.ToneWarning: icons.Warning,
	theme.ToneError:   icons.XCircle,
}

func glyphFor(tone theme.Tone) *ui.SVG {
	if g, ok := toneGlyphs[tone]; ok {
		return g
	}
	return toneGlyphs[theme.ToneInfo]
}

const (
	infoBarGlyphSize     float32 = 16
	infoBarLeadGap       float32 = 10
	infoBarBorderOpacity float32 = 0.4
	infoBarActionHeight  float32 = 28
	infoBarActionPad     float32 = 10
	// infoBarFlushInset is the room a flush bar keeps at its sides, as a
	// dialog's rows do.
	infoBarFlushInset float32 = 24
)

type InfoBarSpec struct {
	// ID is unique among siblings. It never changes.
	ID   string
	Tone theme.Tone
	// Icon replaces the glyph of the tone, such as the shield of a sign in
	// notice.
	Icon    *ui.SVG
	Message string
	// Flush runs the bar edge to edge as a strip inside a dialog, with no
	// border and no corners.
	Flush bool
	// Alert makes screen readers read the bar at once. Otherwise it is a polite
	// status.
	Alert           bool
	AccessibleLabel string
	// ActionLabel and OnAction must both be set to add the button.
	ActionLabel string
	OnAction    func()
}

func (b InfoBarSpec) glyph() *ui.SVG {
	if b.Icon != nil {
		return b.Icon
	}
	return glyphFor(b.Tone)
}

func (b InfoBarSpec) hasAction() bool { return b.ActionLabel != "" && b.OnAction != nil }

func (b InfoBarSpec) role() ui.AccessRole {
	if b.Alert {
		return ui.RoleAlert
	}
	return ui.RoleStatus
}

// infoBarMotion opens and closes the room of a bar that shows or goes along the
// column it sits in, its content clipped rather than laid out smaller. It names
// the pose only, as no flag at all would also fade the bar's colors when its
// tone changes in place.
var infoBarMotion = theme.OpenClose(ui.Transition{Pose: true})

// InfoBar stays in place while what spec returns changes, so a screen reader
// hears the new message. Show an optional notice with [ui.Show].
func InfoBar(spec func() InfoBarSpec) ui.Element {
	tone := func() theme.Tone { return spec().Tone }
	bar := ui.Row().Key(ui.Untrack(spec).ID).
		Label(func() string { return spec().AccessibleLabel }).
		Style(
			s.Padding(theme.SpaceS, theme.SpaceS, theme.SpaceS, theme.SpaceM), s.Gap(theme.SpaceM), s.Align(s.Center),
			s.BorderWidth(1), s.Radius(theme.RadiusBanner),
			s.Background(func() s.Color { return infoBarFill(tone()) }),
			s.BorderColor(func() s.Color { return theme.Of().StatusColors(tone()).Border.Alpha(infoBarBorderOpacity) }),
			s.Dynamic(func() s.Attr {
				if spec().Flush {
					return s.Of(s.BorderWidth(0), s.Radius(0), s.Padding(theme.SpaceS+2, infoBarFlushInset))
				}
				return s.Of()
			}),
			ui.Animate(infoBarMotion), s.Enter(s.Collapse(true)), s.Exit(s.Collapse(true)),
		)
	follow(func() ui.AccessRole { return spec().role() }, func(role ui.AccessRole) { bar.Role(role) })
	return bar.Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(infoBarLeadGap)).Children(func() {
			ui.Icon(func() *ui.SVG { return spec().glyph() }).Style(
				s.FontSize(theme.Length(infoBarGlyphSize)), s.NoShrink(true),
				s.TextColor(func() s.Color { return theme.Of().StatusColors(tone()).Icon }),
			)
			ui.Text(func() string { return spec().Message }).Style(
				s.Grow(1), s.FontSize(theme.Label),
				s.TextColor(func() s.Color { return theme.Of().StatusColors(tone()).Text }),
			)
		})
		ui.Show(func() bool { return spec().hasAction() }, func() { infoBarAction(spec) })
	})
}

// infoBarAction is a white chip on the tinted bar.
func infoBarAction(spec func() InfoBarSpec) {
	p := theme.Of()
	ui.ButtonBase().
		Key(ui.Untrack(spec).ID+"-action").
		Label(func() string { return spec().ActionLabel }).
		OnClick(func() {
			if now := spec(); now.hasAction() {
				now.OnAction()
			}
		}).
		Style(
			s.Height(theme.Length(infoBarActionHeight)), s.NoShrink(true), s.Padding(0, infoBarActionPad),
			s.Align(s.Center), s.Radius(theme.RadiusXS),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Hover(s.Background(p.ListHover.Over(p.Card))), s.Pressed(s.Background(p.Active.Over(p.Card))),
			theme.QuickColors,
		).
		Children(func() {
			ui.Text(func() string { return spec().ActionLabel }).Style(
				s.SingleLine(true), s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(p.TextAccent),
			)
		})
}

// infoBarFills composites the translucent tint, so it reads the same over any
// surface.
var infoBarFills = func() map[theme.Tone]s.Color {
	p := theme.Of()
	fills := map[theme.Tone]s.Color{}
	for tone := range toneGlyphs {
		fills[tone] = p.StatusColors(tone).Background.Over(p.Content)
	}
	return fills
}()

func infoBarFill(tone theme.Tone) s.Color {
	if fill, ok := infoBarFills[tone]; ok {
		return fill
	}
	return infoBarFills[theme.ToneInfo]
}
