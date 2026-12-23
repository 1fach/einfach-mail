package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	searchPlaceholder = "Search mail"
	syncLabel         = "Sync"
	syncingTooltip    = "Syncing…"
	readOnlyTag       = "Read-only"

	// searchPillHeight is the height of the Search pill at the usual text size.
	searchPillHeight float32 = 32
)

// buildListHeader is the 52 px strip over the message list: the sidebar toggle,
// the Search pill, the Read-only tag when the account cannot write, and Sync.
// The folder's name is not repeated here, because the selected sidebar row
// names it, and the title bar says it while the sidebar is hidden.
func (v *View) buildListHeader(p theme.Palette) {
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("mail-list-header").
		Style(s.MinHeight(theme.Scaled(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceS), s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			v.buildSearchPill(p)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.mailCaps().IsReadOnly() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Badge(readOnlyTag).Role(ui.RoleStatus).Style(s.TextColor(p.TextMuted))
			}
			v.buildSyncButton()
		})
}

// buildSearchPill is the Search field: a pill with the magnifier, the text,
// a clear button while there is text and the Ctrl+F hint while there is none.
func (v *View) buildSearchPill(p theme.Palette) {
	focused := v.search.field.Focused()
	border := p.ControlBorder
	if focused {
		border = p.Primary
	}
	// TODO(mygo 1.0): .Background(p.Input) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("mail-search").
		Role(ui.RoleSearch).
		Label(searchLandmark).
		Style(s.Grow(1), s.MinWidth(0), s.Height(theme.Scaled(searchPillHeight)), s.Align(s.Center), s.Gap(theme.SpaceXS), s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(border), s.Radius(theme.RadiusPill)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icons.Search).Style(s.FontSize(theme.Body()), s.TextColor(p.TextMuted))
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep v.search.text in a *ui.Signal and pass it
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			field := ui.TextInputBase(&v.search.text).
				Placeholder(searchPlaceholder).
				OnChange(v.searchTextChanged).
				OnSubmit(v.runSearch).Key("mail-search-field").
				Label(searchFieldLabel).
				Style(s.Grow(1), s.MinWidth(0)).
				Bind(&v.search.field)

			searchShortcut.Describe(field)
			v.search.field.OnShortcut(0, ui.KeyEscape, v.escapeSearch)
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case v.search.text != "":
				ui.Button("").Key("mail-search-clear").
					Label(searchClearLabel).
					Tooltip(searchClearLabel).
					OnClick(v.clearSearch).
					Children(func() {
						ui.Icon(icons.Close).Style(s.FontSize(theme.Body()))
					})
			case !focused:
				// TODO(mygo 1.0): .TextColor(p.TextSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(searchShortcut.Text()).
					Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(theme.Caption()), s.TextColor(p.TextSubtle))
			}
		})
	searchShortcut.OnWindow(v.focusSearch)
}

// buildSyncButton is the icon-only Sync button. While a sync runs the glyph
// turns, and the tooltip says so.
func (v *View) buildSyncButton() {
	syncing := v.syncStatus.isActive()
	tooltip := syncLabel
	if syncing {
		tooltip = syncingTooltip
	}
	components.GlassIconButton(components.GlassPillAction{
		ID:       "sync-mail",
		Label:    syncLabel,
		Tooltip:  tooltip,
		Icon:     icons.Sync,
		Disabled: syncing || v.messageUpdateInProgress(),
		OnClick:  v.Refresh,
		Spin:     syncing,
	})
}
