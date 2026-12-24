package contacts

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	contactRowHeight float32 = 56
	searchHeight     float32 = 32
	clearButtonSize  float32 = 24
)

// buildListPane is the list of contacts under its search header. It has its own
// width beside the contact, and fills a narrow window.
func (v *View) buildListPane(sideBySide bool) {
	p := theme.Of()
	pane := ui.Column().Key("contacts-list-pane").
		Role(ui.RoleGroup).
		Label("Contact list").
		Style(s.MinWidth(0), s.Height(s.Fill), s.Background(p.List), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0))
	if sideBySide {
		pane.Style(s.Width(theme.Length(listPaneWidth)), s.NoShrink(true))
	} else {
		pane.Style(s.Width(s.Fill))
	}
	pane.Children(func() {
		v.buildStrip(v.buildSearch)
		switchOn(v, v.listContent, v.buildListContent)
	})
}

type listContent int

const (
	listShowsContacts listContent = iota
	listShowsNoContacts
	listShowsNoMatches
)

func (v *View) listContent() listContent {
	switch {
	case len(v.shown) > 0:
		return listShowsContacts
	case len(v.contacts) > 0:
		return listShowsNoMatches
	default:
		return listShowsNoContacts
	}
}

func (v *View) buildListContent(content listContent) {
	p := theme.Of()
	switch content {
	case listShowsNoContacts:
		ui.Text(noContactsText).Role(ui.RoleStatus).Style(s.Padding(theme.SpaceL), s.TextColor(p.TextMuted))
	case listShowsNoMatches:
		ui.Text(noMatchesText).Role(ui.RoleStatus).Style(s.Padding(theme.SpaceL), s.TextColor(p.TextMuted))
	default:
		v.buildContactList()
	}
}

// buildSearch filters the cached contacts on the device, by name or address.
func (v *View) buildSearch() {
	p := theme.Of()
	var field *ui.TextInputElement
	focused := func() bool { return field.Focused() }
	hasText := func() bool { return v.search.Get() != "" }
	border := func() s.Color {
		if focused() {
			return p.Primary
		}
		return p.ControlBorder
	}
	pill := ui.Row().Key("contacts-search").
		Role(ui.RoleSearch).
		Label(searchLabel).
		Children(func() {
			ui.Icon(icons.Search).Style(s.FontSize(theme.Body), s.TextColor(p.TextMuted))
			field = ui.TextInputBase(v.search).
				Placeholder(searchLabel).
				OnChange(v.act(v.setQuery))
			field.Key("contacts-search-field").
				Label(searchLabel).
				Style(s.Grow(1), s.MinWidth(0))
			field.OnShortcut(0, ui.KeyEscape, v.act(v.clearSearch))
			ui.Show(hasText, func() {
				ui.ButtonBase().Key("contacts-search-clear").
					Label(clearSearchLabel).
					Tooltip(clearSearchLabel).
					OnClick(v.act(v.clearSearch)).
					Style(
						s.Width(theme.Length(clearButtonSize)), s.Height(theme.Length(clearButtonSize)), s.NoShrink(true),
						s.Padding(0), s.Align(s.Center), s.Justify(s.Center), s.Radius(theme.RadiusControl),
						s.TextColor(p.TextMuted), s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
					).
					Children(func() {
						ui.Icon(icons.Close).Style(s.FontSize(theme.Body))
					})
			})
		})
	// The border follows the field, which is made by now.
	pill.Style(
		s.Grow(1), s.MinWidth(0), s.Height(theme.Length(searchHeight)), s.Align(s.Center), s.Gap(theme.SpaceXS),
		s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(border),
		s.Radius(theme.RadiusPill),
	)
}

// buildContactList builds only the rows in view, with a letter header over
// each group.
func (v *View) buildContactList() {
	entries := ui.NewMemoFunc(live(v, func() []entry { return v.entries }), slices.Equal[[]entry])
	components.ListBox(components.ListBoxSpec{
		ID:         "contacts-list",
		Label:      listLabel,
		OnNavigate: func(move components.ListNavigation) { v.commit(func() { v.navigate(move) }) },
	}, func() {
		list := ui.List(entries, func(e entry) entry { return e }, func(e entry, r ui.ListRow) {
			r.Element().Role(ui.RoleGroup)
			if e.kind == headerEntry {
				components.GroupHeader("contacts-letter-header", components.Fixed(e.letter))
				return
			}
			v.buildContactRow(e.id)
		}).
			EstimatedRowHeight(contactRowHeight).
			Role(ui.RoleGroup).
			Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceXS), s.Gap(theme.SpaceXXS))
		v.scrollOnJump(list)
	}).Style(s.Grow(1), s.MinHeight(0))
}

// buildLetterHeader is a bare letter over its group, with no band.
func (v *View) buildLetterHeader(letter string) {
	p := theme.Of()
	ui.Row().Key("contacts-letter-header").
		Style(s.Width(s.Fill), s.Padding(theme.SpaceM, theme.SpaceM, theme.SpaceXS, theme.SpaceM)).
		Children(func() {
			ui.Text(letter).Style(s.FontSize(theme.Caption), s.FontWeight(s.Bold), s.TextColor(p.TextSubtle), s.SingleLine(true))
		})
}

// scrollOnJump scrolls only when a jump asks for it, not when the selection
// moves.
func (v *View) scrollOnJump(list *ui.ListElement[entry, entry]) {
	ui.Watch(derive(v, func() uint64 { return v.jumpAsked }).Get, func(_, _ uint64) {
		list.ScrollTo(v.jumpIndex, s.Start)
	})
}

func (v *View) buildContactRow(id string) {
	selected := live(v, func() bool { return v.selectedID == id })
	opt := components.ListOption(components.ListOptionSpec{
		ID:       id,
		Label:    live(v, func() string { return label(v.contact(id)) }),
		Index:    live(v, func() int { return v.places[id] }),
		Count:    live(v, func() int { return len(v.shown) }),
		Selected: selected,
		TabStop: live(v, func() bool {
			return v.selectedID == id || (v.selectedID == "" && v.places[id] == 0)
		}),
		Focus:      v.rowFocus.Target(id),
		OnActivate: v.act(func() { v.openContact(id) }),
	}, func() { v.buildContactRowBody(id) })
	opt.Description(live(v, func() string { return subtitle(v.contact(id)) }))
	opt.PopoverMenu(components.GlassMenu(func(m *ui.Menu) {
		v.rev.Follow()
		v.buildContactMenu(m, id)
	}))
}

func (v *View) buildContactRowBody(id string) {
	p := theme.Of()
	size := theme.Length(theme.AvatarMedium)
	name := live(v, func() string { return label(v.contact(id)) })
	extra := func() string {
		if n := len(v.contact(id).Addresses()) - 1; n > 0 {
			return fmt.Sprintf("+%d", n)
		}
		return ""
	}
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.SpaceM)).Children(func() {
		ui.Avatar(label(v.contact(id)), nil).Style(s.Width(size), s.Height(size))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceS)).Children(func() {
				ui.Text(name).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.FontWeight(s.Bold))
				ui.Show(live(v, func() bool { return extra() != "" }), func() {
					ui.Badge(live(v, extra)).Style(s.TextColor(p.TextMuted))
				})
			})
			ui.Text(live(v, func() string { return subtitle(v.contact(id)) })).
				Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true))
		})
	})
}

// buildContactMenu has no Edit or Delete, since a contact is read only. New mail
// is left out, not disabled, where the account cannot send.
func (v *View) buildContactMenu(m *ui.Menu, id string) {
	address := primaryAddress(v.contact(id))
	if address == "" {
		return
	}
	if v.canCompose() {
		m.Item(newMailLabel).ID("contact-new-mail").OnClick(func() { v.compose(address) })
	}
	m.Item(copyMenuLabel).ID("contact-copy-address").OnClick(func() { v.copyAddress(address) })
}
