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

	searchPillHeight float32 = 36
	// searchPillEndPad is the space after the shortcut's pill.
	searchPillEndPad float32 = 6
	// shortcutHintHeight is the height of the pill that holds the search
	// shortcut.
	shortcutHintHeight float32 = 20
	// syncGlyphSize is the size of the sync icon, 2 px under the toggle's.
	syncGlyphSize float32 = 18
)

// buildListHeader does not repeat the folder's name, because the selected
// sidebar row names it, and the title bar says it while the sidebar is hidden.
func (v *View) buildListHeader() {
	p := theme.Of()
	ui.Row().Key("mail-list-header").
		Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceXS), s.Padding(0, theme.SpaceS)).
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
			ui.Icon(icons.Search).Style(s.FontSize(theme.Length(theme.IconS)), s.NoShrink(true), s.TextColor(p.TextSubtle))
			field = ui.TextInputBase(v.search.input).
				Placeholder(searchPlaceholder).
				OnChange(v.act(func() {
					v.search.text = v.search.input.Peek()
					v.searchTextChanged()
				})).
				OnSubmit(v.act(v.runSearch))
			field.Key("mail-search-field").
				Label(searchFieldLabel).
				Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.Label))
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
				ui.Row().Key("mail-search-shortcut").
					Style(
						s.Height(theme.Length(shortcutHintHeight)), s.NoShrink(true), s.Align(s.Center),
						s.Padding(0, theme.SpaceS), s.Radius(theme.RadiusPill), s.Background(p.Active),
					).
					Children(func() {
						ui.Text(searchShortcut.Text()).
							Style(s.SingleLine(true), s.FontSize(theme.Micro), s.FontWeight(s.Medium), s.TextColor(p.TextSubtle))
					})
			})
		})
	pill.Style(
		s.Grow(1), s.MinWidth(0), s.Height(theme.Length(searchPillHeight)), s.Align(s.Center), s.Gap(theme.SpaceS),
		s.Padding(0, searchPillEndPad, 0, theme.SpaceM), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(border),
		s.Radius(theme.RadiusPill),
	)
	searchShortcut.OnWindow(func() {
		field.Focus()
		field.SetTextSelection(0, math.MaxInt)
	})
}

func (v *View) buildSyncButton() {
	refresh := v.act(v.Refresh)
	components.ToolbarIconButton(live(v, func() components.GlassPillAction {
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
	}), syncGlyphSize)
}
