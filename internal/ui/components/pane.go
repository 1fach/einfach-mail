package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// These heights are for the usual text size. [theme.Scaled] grows them.
const (
	paneHeaderHeight float32 = 56
	paneActionHeight float32 = 36
	// GroupHeaderHeight is at the usual text size.
	GroupHeaderHeight float32 = 28
)

type PaneHeaderSpec struct {
	ID    string
	Title func() string
	Tag   func() string
	// TagStatus, when set, makes the tag a polite status and replaces the tag
	// text for assistive technology.
	TagStatus func() string
	Status    func() string
	Actions   func()
}

func PaneHeader(spec PaneHeaderSpec) ui.Element {
	p := theme.Of()
	return ui.Row().Key(spec.ID).
		Style(
			s.Height(theme.Length(paneHeaderHeight)), s.NoShrink(true),
			s.Padding(0, theme.SpaceL), s.Gap(theme.SpaceM), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider),
		).
		Children(func() {
			ui.Text(orZero(spec.Title)).
				Role(ui.RoleHeading).
				Level(2).
				Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Show(func() bool { return get(spec.Tag) != "" }, func() { paneTag(spec) })
			ui.Show(func() bool { return get(spec.Status) != "" }, func() {
				ui.Text(spec.Status).
					Role(ui.RoleStatus).
					Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true), s.Grow(1))
			}, func() { ui.Spacer() })
			if spec.Actions != nil {
				ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(spec.Actions)
			}
		})
}

func paneTag(spec PaneHeaderSpec) {
	p := theme.Of()
	tag := ui.Box().
		Style(
			s.Padding(theme.SpaceXXS, theme.SpaceS), s.Radius(theme.RadiusPill),
			s.BorderWidth(1), s.BorderColor(p.Divider),
		).
		Children(func() {
			ui.Text(spec.Tag).Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true))
		})
	if spec.TagStatus != nil {
		tag.Role(ui.RoleStatus).Label(spec.TagStatus)
	}
}

type PaneActionSpec struct {
	ID       string
	Label    func() string
	Icon     *ui.SVG
	IconOnly bool
	Disabled func() bool
	Focus    *FocusTarget
	OnClick  func()
}

func PaneAction(spec PaneActionSpec) ui.Element {
	btn := ui.PrimaryButton("").Key(spec.ID).
		Label(orZero(spec.Label)).
		Disabled(orZero(spec.Disabled)).
		Style(s.Height(theme.Length(paneActionHeight)))
	if spec.IconOnly {
		btn.Tooltip(orZero(spec.Label))
	}
	if spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	spec.Focus.Bind(btn)
	return btn.Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(s.FontSize(theme.Subtitle))
		}
		if !spec.IconOnly {
			ui.Text(orZero(spec.Label)).Style(s.SingleLine(true))
		}
	})
}

// GroupHeader has no accessible role: the rows it labels keep their own names
// and set positions.
func GroupHeader(id string, label func() string) ui.Element {
	p := theme.Of()
	return ui.Row().Key(id).
		Style(
			s.Height(theme.Length(GroupHeaderHeight)), s.NoShrink(true),
			s.Padding(0, theme.SpaceL), s.Align(s.Center), s.Background(p.ListHead),
		).
		Children(func() {
			ui.Text(label).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.TextColor(p.TextMuted), s.SingleLine(true),
			)
		})
}
