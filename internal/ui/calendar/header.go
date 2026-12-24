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

const (
	// todayHeight is the 30 px pill of the Today button.
	todayHeight float32 = 30
	// syncGlyphSize is the icon of the Sync button, 2 px larger than the others.
	syncGlyphSize float32 = 18
)

// buildHeader wraps onto a second line when the pane is narrow or the text
// large, so every control stays whole. The zone of the times is the range's
// description, and a fallback to UTC has its own warning bar.
func (v *View) buildHeader(p theme.Palette) {
	ui.Row().Key("calendar-header").
		Style(s.MinHeight(theme.Length(theme.PaneHeaderHeight)), s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.AlignContent(s.Center), s.Gap(theme.SpaceS), s.Padding(theme.SpaceXS, theme.SpaceL, theme.SpaceXS, theme.SpaceS), s.Background(p.Card), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			if v.sidebarToggle != nil {
				v.sidebarToggle()
			}
			ui.Button(todayLabel).Key("calendar-today").
				Label(goToTodayLabel).
				Tooltip(goToTodayLabel).
				Style(s.Height(theme.Length(todayHeight)), s.Radius(theme.RadiusPill), s.Padding(0, theme.SpaceM), s.FontSize(theme.Label), s.FontWeight(s.Medium), s.BorderColor(p.HairlineStrong)).
				OnClick(v.ShowToday)
			components.GlassPillGroup("calendar-step", "Change period", live(v, v.stepActions))
			ui.Text(live(v, v.headerTitle)).Key("calendar-range").
				Style(s.FontSize(theme.BodyLarge), s.FontWeight(s.Semibold), s.SingleLine(true)).
				Tooltip(live(v, func() string { return "Times in " + v.period.ZoneLabel() })).
				Role(ui.RoleHeading).
				Level(2)
			ui.Box().Key("calendar-header-spacer").Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
			v.buildPeriodSwitcher()
			v.buildLayoutSwitcher()
			v.buildSyncButton()
		})
}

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

func (v *View) headerTitle() string {
	switch v.period.Kind() {
	case PeriodDay, PeriodMonth:
		return periodTitle(v.period)
	default:
		return periodRangeLabel(v.period)
	}
}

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

func (v *View) buildLayoutSwitcher() {
	components.GlassPillGroupWith("calendar-layout", "Calendar layout", components.GlassPillOptions{Segmented: true}, live(v, v.layoutActions))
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

func (v *View) buildSyncButton() {
	components.ToolbarIconButton(live(v, v.syncAction), syncGlyphSize)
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
