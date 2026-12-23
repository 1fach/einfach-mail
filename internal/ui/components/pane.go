package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Title string
	// Tag is a short outlined tag after the title, such as "Read-only".
	Tag string
	// TagStatus, when not empty, makes the tag a polite status and is what
	// assistive technology reads in place of the tag text.
	TagStatus string
	// Status is a caption that takes the remaining width and truncates.
	Status string
	// Actions builds the actions at the end of the header, for example
	// icon buttons or a [CommandBar].
	Actions func()
}

// PaneHeader builds a pane header that reads left to right as the title, the
// tag, the status caption and the actions.
func PaneHeader(s PaneHeaderSpec) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Row().Key(s.ID).
		Style(style.Height(theme.Scaled(paneHeaderHeight)), style.NoShrink(true), style.Padding(0, theme.SpaceL, 0, theme.SpaceL), style.Gap(theme.SpaceM), style.Align(style.Center), style.BorderColor(p.Divider), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Text(s.Title).
				Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold), style.SingleLine(true)).
				Role(ui.RoleHeading).
				Level(2)
			if s.Tag != "" {
				// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				tag := ui.Box().Key("tag").
					Style(style.Padding(theme.SpaceXXS, theme.SpaceS, theme.SpaceXXS, theme.SpaceS), style.Radius(theme.RadiusPill), style.BorderWidth(1), style.BorderColor(p.Divider)).
					Children(func() {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.Tag).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted), style.SingleLine(true))
					})
				if s.TagStatus != "" {
					tag.Role(ui.RoleStatus).Label(s.TagStatus)
				}
			}
			if s.Status != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.Status).
					Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted), style.SingleLine(true), style.Grow(1)).
					Role(ui.RoleStatus)
			} else {
				ui.Spacer()
			}
			if s.Actions != nil {
				ui.Row().Key("actions").Style(style.Gap(theme.SpaceXS), style.Align(style.Center)).Children(s.Actions)
			}
		})
}

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// PaneActionSpec describes the primary action of a navigation pane section,
// such as "New mail" or "New event".
type PaneActionSpec struct {
	// ID is unique among the pane's controls and keys the button.
	ID string
	// Label is the button text, or for an icon-only action its accessible
	// name and tooltip.
	Label string
	Icon  *ui.SVG
	// IconOnly fills the button with the icon, for the rail.
	IconOnly bool
	Disabled bool
	// Focus is an optional handle owned by the caller.
	Focus *ui.Handle
	// OnClick runs when the button is activated.
	OnClick func()
}

// PaneAction builds a full-width primary button for a section's main action.
func PaneAction(s PaneActionSpec) ui.Element {
	btn := ui.PrimaryButton("").Key(s.ID).
		Label(s.Label).
		Style(style.Height(theme.Scaled(paneActionHeight))).
		Disabled(s.Disabled)
	if s.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		btn.Bind(s.Focus)
	}
	if s.IconOnly {
		btn.Tooltip(s.Label)
	}
	if s.OnClick != nil {
		btn.OnClick(s.OnClick)
	}
	return btn.Children(func() {
		if s.Icon != nil {
			ui.Icon(s.Icon).Style(style.FontSize(theme.Subtitle()))
		}
		if !s.IconOnly {
			ui.Text(s.Label).Style(style.SingleLine(true))
		}
	})
}

// GroupHeader builds a caption band that labels the group of list rows below
// it, such as one day of messages. The band has no accessible role: the rows
// it labels keep their own names and set positions.
func GroupHeader(id, label string) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): .Background(p.ListHead) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Row().Key(id).
		Style(style.Height(theme.Scaled(GroupHeaderHeight)), style.NoShrink(true), style.Padding(0, theme.SpaceL, 0, theme.SpaceL), style.Align(style.Center), style.Background(p.ListHead)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).
				Style(style.FontSize(theme.Caption()), style.FontWeight(style.Bold), style.TextColor(p.TextMuted), style.SingleLine(true))
		})
}
