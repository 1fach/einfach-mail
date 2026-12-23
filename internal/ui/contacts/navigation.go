package contacts

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const jumpButtonHeight float32 = 28

// BuildNavigation has no action to create a contact: the address book is read
// only. Its one row is the whole list, with the count once the contacts are
// known, and the letters below jump within it.
func (v *View) BuildNavigation() {
	v.attach()
	ui.Column().Key("contacts-navigation").
		Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceS), s.Gap(theme.SpaceXXS)).
		Children(func() {
			components.NavItem(components.NavItemSpec{
				ID:           "contacts-all",
				Label:        components.Fixed(allContactsLabel),
				Icon:         icons.AddressBook,
				Destination:  true,
				Selected:     components.Fixed(true),
				UnreadCount:  live(v, v.totalCount),
				CountIsTotal: true,
				OnClick:      v.leaving(v.showAll),
			})
			v.show(v.hasJumpIndex, v.buildJumpIndex)
		})
}

// totalCount is the number of cached contacts, shown only once they are known.
// An account that cannot read contacts has none to count, and shows no zero.
func (v *View) totalCount() int {
	if v.state != contactsReady {
		return 0
	}
	return len(v.contacts)
}

func (v *View) hasJumpIndex() bool {
	return v.state == contactsReady && len(v.contacts) > 0
}

func (v *View) buildJumpIndex() {
	p := theme.Of()
	ui.Row().Key("contacts-jump-rule").
		Style(s.Height(17), s.Padding(0, theme.SpaceM), s.Align(s.Center)).
		Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(p.Divider))
		})
	ui.Row().Key("contacts-jump-heading").
		Style(s.Padding(theme.SpaceXS, theme.SpaceM, theme.SpaceS, theme.SpaceM)).
		Children(func() {
			ui.Text(jumpToLabel).Style(s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.TextColor(p.TextSubtle))
		})
	ui.Column().Key("contacts-jump-index").Role(ui.RoleGroup).Label(jumpToLabel).
		Style(s.Gap(theme.SpaceXS)).
		Children(func() {
			for _, row := range jumpRows {
				ui.Row().Style(s.Gap(theme.SpaceXXS)).Children(func() {
					for _, letter := range row {
						v.buildJumpLetter(letter)
					}
				})
			}
		})
}

// buildJumpLetter is a button while its letter has contacts, and an inert one
// otherwise, so the grid keeps its shape.
func (v *View) buildJumpLetter(letter string) {
	p := theme.Of()
	empty := derive(v, func() bool { return !v.hasLetter(letter) })
	ui.ButtonBase().Key("contacts-jump-"+letter).
		Label("Jump to "+letter).
		Disabled(empty.Get).
		OnClick(v.leaving(func() { v.jump(letter) })).
		Style(
			s.Grow(1), s.Basis(0), s.Height(theme.Length(jumpButtonHeight)), s.Radius(theme.RadiusXS),
			s.Align(s.Center), s.Justify(s.Center),
			s.Hover(s.Background(p.ListHover)),
		).
		Children(func() {
			ui.Text(letter).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.SingleLine(true),
				s.TextColor(p.TextAccent),
				s.When(empty.Get, s.TextColor(p.TextDisabled)),
			)
		})
}
