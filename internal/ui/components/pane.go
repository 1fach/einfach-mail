package components

import (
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
func PaneHeader(c *ui.Context, s PaneHeaderSpec) ui.Element {
	p := theme.Of(c)
	return ui.Row(c.Key(s.ID)).
		Height(theme.Scaled(c, paneHeaderHeight)).
		Shrink(0).
		PaddingX(theme.SpaceL).
		Gap(theme.SpaceM).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Children(func() {
			ui.Text(c, s.Title).
				FontSize(theme.Subtitle(c)).
				Bold().
				SingleLine().
				Role(ui.RoleHeading).
				Level(2)
			if s.Tag != "" {
				tag := ui.Box(c.Key("tag")).
					PaddingX(theme.SpaceS).
					PaddingY(theme.SpaceXXS).
					Radius(theme.RadiusPill).
					Border(1, p.Divider).
					Children(func() {
						ui.Text(c, s.Tag).FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
					})
				if s.TagStatus != "" {
					tag.Role(ui.RoleStatus).Label(s.TagStatus)
				}
			}
			if s.Status != "" {
				ui.Text(c, s.Status).
					FontSize(theme.Caption(c)).
					TextColor(p.TextMuted).
					SingleLine().
					Grow(1).
					Role(ui.RoleStatus)
			} else {
				ui.Spacer(c)
			}
			if s.Actions != nil {
				ui.Row(c.Key("actions")).Gap(theme.SpaceXS).AlignItems(ui.Center).Children(s.Actions)
			}
		})
}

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
func PaneAction(c *ui.Context, s PaneActionSpec) ui.Element {
	btn := ui.PrimaryButton(c.Key(s.ID), "").
		Label(s.Label).
		Height(theme.Scaled(c, paneActionHeight)).
		Disabled(s.Disabled)
	if s.Focus != nil {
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
			ui.Icon(c, s.Icon).FontSize(theme.Subtitle(c))
		}
		if !s.IconOnly {
			ui.Text(c, s.Label).SingleLine()
		}
	})
}

// GroupHeader builds a caption band that labels the group of list rows below
// it, such as one day of messages. The band has no accessible role: the rows
// it labels keep their own names and set positions.
func GroupHeader(c *ui.Context, id, label string) ui.Element {
	p := theme.Of(c)
	return ui.Row(c.Key(id)).
		Height(theme.Scaled(c, GroupHeaderHeight)).
		Shrink(0).
		PaddingX(theme.SpaceL).
		AlignItems(ui.Center).
		Background(p.ListHead).
		Children(func() {
			ui.Text(c, label).
				FontSize(theme.Caption(c)).
				Bold().
				TextColor(p.TextMuted).
				SingleLine()
		})
}
