package calendar

import (
	s "github.com/egoist/mygo/style"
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
func (v *View) buildHeader(p theme.Palette, clock func() components.LocalClock) {
	ui.Row().Key("calendar-header").
		Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.AlignContent(s.Center), s.Gap(theme.SpaceS), s.Padding(theme.SpaceXS, theme.SpaceM, theme.SpaceXS, theme.SpaceM), s.Background(p.List), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if v.sidebarToggle != nil {
				v.sidebarToggle()
			}
			ui.Button(todayLabel).Key("calendar-today").
				Label(goToTodayLabel).
				Tooltip(goToTodayLabel).
				Disabled(components.Derive(&v.rev, func() bool {
					clock()
					return v.showsToday()
				})).
				OnClick(v.ShowToday)
			components.GlassPillGroup("calendar-step", "Change period", live(v, v.stepActions))
			ui.Text(live(v, v.headerTitle)).Key("calendar-range").
				Style(s.FontSize(theme.Subhead), s.FontWeight(s.Bold), s.SingleLine(true)).
				Tooltip(live(v, func() string { return "Times in " + v.period.ZoneLabel() })).
				Role(ui.RoleHeading).
				Level(2)
			ui.Box().Key("calendar-header-spacer").Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
			v.buildPeriodSwitcher()
			v.buildLayoutSwitcher()
			v.buildSyncButton()
		})
}

// stepActions moves to the period before and after the shown one.
func (v *View) stepActions() []components.GlassPillAction {
	kind := v.period.Kind()
	return []components.GlassPillAction{
		{
			ID: "previous-period", Label: stepLabel("Previous", kind),
			Icon: icons.ChevronLeft, OnClick: func() { v.ChangePeriod(-1) },
		},
		{
			ID: "next-period", Label: stepLabel("Next", kind),
			Icon: icons.ChevronRight, OnClick: func() { v.ChangePeriod(1) },
		},
	}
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
func (v *View) buildPeriodSwitcher() {
	segments := make([]components.PillSegment, len(periodLabels))
	for i, label := range periodLabels {
		segments[i] = components.PillSegment{Label: label}
	}
	components.PillSegmented(components.PillSegmentedSpec{
		ID:       "calendar-period",
		Label:    "Calendar period",
		Selected: v.periodChoice,
		Segments: components.Fixed(segments),
	}).OnChange(func() { v.SetPeriod(PeriodKind(v.periodChoice.Peek())) })
}

// buildLayoutSwitcher chooses between the time grid and the agenda. Both are
// icon-only, with their names as tooltip and accessible name.
func (v *View) buildLayoutSwitcher() {
	components.GlassPillGroup("calendar-layout", "Calendar layout", live(v, v.layoutActions))
}

func (v *View) layoutActions() []components.GlassPillAction {
	return []components.GlassPillAction{
		{
			ID: "layout-grid", Label: gridLabel, Icon: icons.GridFour, Toggle: true,
			Active: v.Layout() == LayoutGrid, OnClick: func() { v.SetLayout(LayoutGrid) },
		},
		{
			ID: "layout-agenda", Label: agendaLabel, Icon: icons.Menu, Toggle: true,
			Active: v.Layout() == LayoutAgenda, OnClick: func() { v.SetLayout(LayoutAgenda) },
		},
	}
}

// buildSyncButton is the icon-only Sync button. While the period loads or syncs
// the glyph turns and the tooltip says so.
func (v *View) buildSyncButton() {
	components.GlassIconButton(live(v, v.syncAction))
}

func (v *View) syncAction() components.GlassPillAction {
	syncing := v.status.active()
	tooltip := syncLabel
	if syncing {
		tooltip = syncingTooltip
	}
	return components.GlassPillAction{
		ID:       "sync-calendar",
		Label:    syncLabel,
		Tooltip:  tooltip,
		Icon:     icons.Sync,
		Disabled: syncing,
		OnClick:  v.syncOnRequest,
		Spin:     syncing,
	}
}
