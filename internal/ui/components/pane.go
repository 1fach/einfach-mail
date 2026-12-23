package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// Heights at the usual text size. Each holds a line of text, so [theme.Scaled]
// grows them with the desktop's text size.
const (
	paneHeaderHeight float32 = 56
	paneActionHeight float32 = 36
	// GroupHeaderHeight is the height of a [GroupHeader] band at the usual
	// text size.
	GroupHeaderHeight float32 = 28
)

// PaneHeaderSpec describes the header above a workspace pane: a title, an
// optional tag, a status caption that takes the remaining width and a row of
// actions.
type PaneHeaderSpec struct {
	// ID keys the header.
	ID string
	// Title is the pane heading.
	Title func() string
	// Tag is a short outlined tag after the title, such as "Read-only".
	Tag func() string
	// TagStatus, when set, makes the tag a polite status and is what
	// assistive technology reads in place of the tag text.
	TagStatus func() string
	// Status is a caption that takes the remaining width and truncates.
	Status func() string
	// Actions builds the actions at the end of the header, for example
	// icon buttons or a [CommandBar].
	Actions func()
}

// PaneHeader builds a pane header that reads left to right as the title, the
// tag, the status caption and the actions.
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

// PaneActionSpec describes the primary action of a navigation pane section,
// such as "New mail" or "New event".
type PaneActionSpec struct {
	// ID is unique among the pane's controls and keys the button.
	ID string
	// Label is the button text, or for an icon-only action its accessible
	// name and tooltip.
	Label func() string
	Icon  *ui.SVG
	// IconOnly fills the button with the icon, for the rail.
	IconOnly bool
	Disabled func() bool
	// Focus is an optional target owned by the caller.
	Focus *FocusTarget
	// OnClick runs when the button is activated.
	OnClick func()
}

// PaneAction builds a full-width primary button for a section's main action.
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

// GroupHeader builds a caption band that labels the group of list rows below
// it, such as one day of messages. The band has no accessible role: the rows
// it labels keep their own names and set positions.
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
