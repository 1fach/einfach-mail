package calendar

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	todayLabel     = "Today"
	goToTodayLabel = "Go to today"
	syncLabel      = "Sync"
	syncingTooltip = "Syncing…"
	gridLabel      = "Grid"
	agendaLabel    = "Agenda"
)

// buildHeader is the 52 px strip over the period: the sidebar toggle, Today,
// previous and next, the period's range, the period and layout switchers and
// Sync. It wraps onto a second line when the pane is narrow or the text large,
// so every control stays whole. The range names the period once; the zone its
// times are in is the range's description, and a fallback to UTC has its own
// warning bar.
func (v *View) buildHeader(c *ui.Context, p theme.Palette) {
	kind := v.period.Kind()
	ui.Row(c.Key("calendar-header")).
		MinHeight(theme.Scaled(c, theme.PaneHeaderHeight)).
		Shrink(0).
		Wrap().
		AlignItems(ui.Center).
		Gap(theme.SpaceS).
		PaddingX(theme.SpaceM).
		PaddingY(theme.SpaceXS).
		Background(p.List).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Children(func() {
			if v.sidebarToggle != nil {
				v.sidebarToggle(c)
			}
			ui.Button(c.Key("calendar-today"), todayLabel).
				Label(goToTodayLabel).
				Tooltip(goToTodayLabel).
				Disabled(v.showsToday()).
				OnClick(v.ShowToday)
			components.GlassPillGroup(c, "calendar-step", "Change period",
				components.GlassPillAction{
					ID: "previous-period", Label: stepLabel("Previous", kind),
					Icon: icons.ChevronLeft, OnClick: func() { v.ChangePeriod(-1) },
				},
				components.GlassPillAction{
					ID: "next-period", Label: stepLabel("Next", kind),
					Icon: icons.ChevronRight, OnClick: func() { v.ChangePeriod(1) },
				},
			)
			ui.Text(c.Key("calendar-range"), v.headerTitle()).
				FontSize(theme.Subhead(c)).
				Bold().
				SingleLine().
				Tooltip("Times in " + v.period.ZoneLabel()).
				Role(ui.RoleHeading).
				Level(2)
			ui.Box(c.Key("calendar-header-spacer")).Grow(1).Basis(0).MinWidth(0)
			v.buildPeriodSwitcher(c)
			v.buildLayoutSwitcher(c)
			v.buildSyncButton(c)
		})
}

// headerTitle names the period in one line: a month or a day by its own name,
// a week by its dates.
func (v *View) headerTitle() string {
	switch v.period.Kind() {
	case PeriodDay, PeriodMonth:
		return periodTitle(v.period)
	default:
		return periodRangeLabel(v.period)
	}
}

// buildPeriodSwitcher chooses between a day, a work week, a week and a month.
func (v *View) buildPeriodSwitcher(c *ui.Context) {
	segments := make([]components.PillSegment, len(periodLabels))
	for i, label := range periodLabels {
		segments[i] = components.PillSegment{Label: label}
	}
	components.PillSegmented(c, components.PillSegmentedSpec{
		ID:       "calendar-period",
		Label:    "Calendar period",
		Selected: &v.periodChoice,
		Segments: segments,
	}).OnChange(func() { v.SetPeriod(PeriodKind(v.periodChoice)) })
}

// buildLayoutSwitcher chooses between the time grid and the agenda. Both are
// icon-only, with their names as tooltip and accessible name.
func (v *View) buildLayoutSwitcher(c *ui.Context) {
	components.GlassPillGroup(c, "calendar-layout", "Calendar layout",
		components.GlassPillAction{
			ID: "layout-grid", Label: gridLabel, Icon: icons.GridFour, Toggle: true,
			Active: v.Layout() == LayoutGrid, OnClick: func() { v.SetLayout(LayoutGrid) },
		},
		components.GlassPillAction{
			ID: "layout-agenda", Label: agendaLabel, Icon: icons.Menu, Toggle: true,
			Active: v.Layout() == LayoutAgenda, OnClick: func() { v.SetLayout(LayoutAgenda) },
		},
	)
}

// buildSyncButton is the icon-only Sync button. While the period loads or syncs
// the glyph turns and the tooltip says so.
func (v *View) buildSyncButton(c *ui.Context) {
	syncing := v.status.active()
	tooltip := syncLabel
	if syncing {
		tooltip = syncingTooltip
	}
	components.GlassIconButton(c, components.GlassPillAction{
		ID:       "sync-calendar",
		Label:    syncLabel,
		Tooltip:  tooltip,
		Icon:     icons.Sync,
		Disabled: syncing,
		OnClick:  v.syncOnRequest,
		Spin:     syncing,
	})
}
