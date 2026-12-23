package mail

import (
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
func (v *View) buildListHeader(c *ui.Context, p theme.Palette) {
	ui.Row(c.Key("mail-list-header")).
		MinHeight(theme.Scaled(c, theme.PaneHeaderHeight)).
		Shrink(0).
		AlignItems(ui.Center).
		Gap(theme.SpaceS).
		PaddingX(theme.SpaceM).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Children(func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle(c)
			}
			v.buildSearchPill(c, p)
			if v.mailCaps().IsReadOnly() {
				ui.Badge(c, readOnlyTag).Role(ui.RoleStatus).TextColor(p.TextMuted)
			}
			v.buildSyncButton(c)
		})
}

// buildSearchPill is the Search field: a pill with the magnifier, the text,
// a clear button while there is text and the Ctrl+F hint while there is none.
func (v *View) buildSearchPill(c *ui.Context, p theme.Palette) {
	focused := v.search.field.Focused(c)
	border := p.ControlBorder
	if focused {
		border = p.Primary
	}
	ui.Row(c.Key("mail-search")).
		Role(ui.RoleSearch).
		Label(searchLandmark).
		Grow(1).
		MinWidth(0).
		Height(theme.Scaled(c, searchPillHeight)).
		AlignItems(ui.Center).
		Gap(theme.SpaceXS).
		PaddingX(theme.SpaceM).
		Background(p.Input).
		Border(1, border).
		Radius(theme.RadiusPill).
		Children(func() {
			ui.Icon(c, icons.Search).FontSize(theme.Body(c)).TextColor(p.TextMuted)
			field := ui.TextInputBase(c.Key("mail-search-field"), &v.search.text).
				Placeholder(searchPlaceholder).
				Label(searchFieldLabel).
				Grow(1).
				MinWidth(0).
				Bind(&v.search.field).
				OnChange(v.searchTextChanged).
				OnSubmit(v.runSearch)
			searchShortcut.Describe(field)
			v.search.field.OnShortcut(c, 0, ui.KeyEscape, v.escapeSearch)
			switch {
			case v.search.text != "":
				ui.Button(c.Key("mail-search-clear"), "").
					Label(searchClearLabel).
					Tooltip(searchClearLabel).
					OnClick(v.clearSearch).
					Children(func() {
						ui.Icon(c, icons.Close).FontSize(theme.Body(c))
					})
			case !focused:
				ui.Text(c, searchShortcut.Text()).
					SingleLine().
					Shrink(0).
					FontSize(theme.Caption(c)).
					TextColor(p.TextSubtle)
			}
		})
	searchShortcut.OnWindow(c, v.focusSearch)
}

// buildSyncButton is the icon-only Sync button. While a sync runs the glyph
// turns, and the tooltip says so.
func (v *View) buildSyncButton(c *ui.Context) {
	syncing := v.syncStatus.isActive()
	tooltip := syncLabel
	if syncing {
		tooltip = syncingTooltip
	}
	components.GlassIconButton(c, components.GlassPillAction{
		ID:       "sync-mail",
		Label:    syncLabel,
		Tooltip:  tooltip,
		Icon:     icons.Sync,
		Disabled: syncing || v.messageUpdateInProgress(),
		OnClick:  v.Refresh,
		Spin:     syncing,
	})
}
