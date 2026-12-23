package mail

import (
	"math"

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
func (v *View) buildListHeader() {
	p := theme.Of()
	ui.Row().Key("mail-list-header").
		Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceS), s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			v.buildSearchPill()
			if v.mailCaps().IsReadOnly() {
				ui.Badge(readOnlyTag).Role(ui.RoleStatus).Style(s.TextColor(p.TextMuted))
			}
			v.buildSyncButton()
		})
}

// buildSearchPill is the Search field: a pill with the magnifier, the text,
// a clear button while there is text and the Ctrl+F hint while there is none.
func (v *View) buildSearchPill() {
	p := theme.Of()
	var field *ui.TextInputElement
	focused := func() bool { return field.Focused() }
	hasText := func() bool { return v.search.input.Get() != "" }
	border := func() s.Color {
		if focused() {
			return p.Primary
		}
		return p.ControlBorder
	}
	pill := ui.Row().Key("mail-search").
		Role(ui.RoleSearch).
		Label(searchLandmark).
		Children(func() {
			ui.Icon(icons.Search).Style(s.FontSize(theme.Body), s.TextColor(p.TextMuted))
			field = ui.TextInputBase(v.search.input).
				Placeholder(searchPlaceholder).
				OnChange(v.act(func() {
					v.search.text = v.search.input.Peek()
					v.searchTextChanged()
				})).
				OnSubmit(v.act(v.runSearch))
			field.Key("mail-search-field").
				Label(searchFieldLabel).
				Style(s.Grow(1), s.MinWidth(0))
			searchShortcut.Describe(field.Element)
			field.OnShortcut(0, ui.KeyEscape, v.act(v.escapeSearch))
			ui.Show(hasText, func() {
				ui.Button("").Key("mail-search-clear").
					Label(searchClearLabel).
					Tooltip(searchClearLabel).
					OnClick(v.act(v.clearSearch)).
					Children(func() {
						ui.Icon(icons.Close).Style(s.FontSize(theme.Body))
					})
			})
			ui.Show(func() bool { return !hasText() && !focused() }, func() {
				ui.Text(searchShortcut.Text()).
					Style(s.SingleLine(true), s.NoShrink(true), s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
			})
		})
	pill.Style(
		s.Grow(1), s.MinWidth(0), s.Height(theme.Length(searchPillHeight)), s.Align(s.Center), s.Gap(theme.SpaceXS),
		s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(border),
		s.Radius(theme.RadiusPill),
	)
	searchShortcut.OnWindow(func() {
		field.Focus()
		field.SetTextSelection(0, math.MaxInt)
	})
}

// buildSyncButton is the icon-only Sync button. While a sync runs the glyph
// turns, and the tooltip says so.
func (v *View) buildSyncButton() {
	refresh := v.act(v.Refresh)
	components.GlassIconButton(live(v, func() components.GlassPillAction {
		syncing := v.syncStatus.isActive()
		return components.GlassPillAction{
			ID:       "sync-mail",
			Label:    syncLabel,
			Tooltip:  pendingLabel(syncing, syncingTooltip, syncLabel),
			Icon:     icons.Sync,
			Disabled: syncing || v.messageUpdateInProgress(),
			OnClick:  refresh,
			Spin:     syncing,
		}
	}))
}
