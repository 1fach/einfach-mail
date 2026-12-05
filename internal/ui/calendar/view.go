package calendar

import (
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

var (
	plusIcon = icon(`<path d="M5 12h14"/><path d="M12 5v14"/>`)
	syncIcon = icon(`<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>` +
		`<path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/>`)
	chevronLeftIcon  = icon(`<path d="m15 18-6-6 6-6"/>`)
	chevronRightIcon = icon(`<path d="m9 18 6-6-6-6"/>`)
)

func icon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" ` +
		`stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
		shapes + `</svg>`))
}

// miniMonthDayHeight is the height of a day of the month picker at the usual
// text size.
const miniMonthDayHeight float32 = 28

// layoutLabels are the switcher segments, in Layout order.
var layoutLabels = []string{"Grid", "Agenda"}

// prepare runs before either half of the pane builds: it keeps the window's
// services for background redraws and applies finished background work.
func (v *View) prepare(c *ui.Context) {
	v.captureServices(c)
	v.flushUpdates()
	v.followRegion(components.RegionOf(c))
}

// BuildNavigation builds the calendar's navigation pane: the creation entry
// point, the mini month, Today, Sync and the layout switcher. The rail keeps
// only the icon actions.
func (v *View) BuildNavigation(c *ui.Context, mode components.NavigationMode) {
	v.prepare(c)
	rail := mode == components.NavRail
	ui.Column(c.Key("calendar-nav")).Grow(1).Padding(theme.SpaceM).Gap(theme.SpaceM).Children(func() {
		label, _ := creationAction(v.pendingCreation.Get())
		components.PaneAction(c, components.PaneActionSpec{
			ID:       "calendar-nav-new-event",
			Label:    label,
			Icon:     plusIcon,
			IconOnly: rail,
			Disabled: !v.canCreate(),
			OnClick:  v.OpenCreateComposer,
		})
		if rail {
			ui.Button(c.Key("calendar-nav-sync"), "").Label("Sync calendar").Tooltip("Sync calendar").
				Disabled(v.status.active()).OnClick(v.Refresh).
				Children(func() { ui.Icon(c, syncIcon).FontSize(theme.Subtitle(c)) })
			return
		}
		v.buildMiniMonth(c)
		ui.Row(c.Key("calendar-nav-actions")).Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
			ui.Button(c.Key("calendar-nav-today"), "Today").Label("Go to today").
				Disabled(v.showsToday()).OnClick(v.ShowToday)
			ui.Button(c.Key("calendar-nav-sync"), "Sync").Label("Sync calendar").
				Disabled(v.status.active()).OnClick(v.Refresh)
		})
		v.buildSyncAge(c)
		ui.Segmented(c.Key("calendar-nav-layout"), &v.layout, layoutLabels...).FillEqually().Label("Calendar layout")
	})
}

// buildSyncAge says when the week last synced.
func (v *View) buildSyncAge(c *ui.Context) {
	if v.lastSync.IsZero() {
		return
	}
	components.ScheduleSyncAge(c, v.lastSync)
	// One text, so a narrow pane wraps the phrase, not a column of its parts.
	ui.Text(c.Key("calendar-sync-age"), "Updated "+components.RelativeAge(c.Now(), v.lastSync)).
		FontSize(theme.Caption(c)).TextColor(theme.Of(c).TextMuted)
}

// buildMiniMonth builds the month a person picks a week from.
func (v *View) buildMiniMonth(c *ui.Context) {
	p := theme.Of(c)
	grid := monthGridOf(v.miniMonth, v.week.FirstWeekday())
	today := v.today()
	ui.Column(c.Key("calendar-mini-month")).Gap(theme.SpaceXXS).Role(ui.RoleGroup).Label("Month").Children(func() {
		ui.Row(c.Key("month-header")).AlignItems(ui.Center).Children(func() {
			iconButton(c, "previous-month", "Previous month", chevronLeftIcon, func() { v.miniMonth = addMonths(v.miniMonth, -1) })
			ui.Text(c, monthTitle(grid.monthStart)).Bold().Grow(1).Basis(0).TextAlign(ui.Center)
			iconButton(c, "next-month", "Next month", chevronRightIcon, func() { v.miniMonth = addMonths(v.miniMonth, 1) })
		})
		ui.Row(c.Key("month-weekdays")).Children(func() {
			for _, day := range grid.weeks[0] {
				ui.Text(c.Key("weekday-"+weekdayAbbreviation(day)), weekdayAbbreviation(day)[:2]).
					FontSize(theme.Caption(c)).TextColor(p.TextMuted).TextAlign(ui.Center).Grow(1).Basis(0)
			}
		})
		for w, week := range grid.weeks {
			ui.Row(c.Key("month-week-" + strconv.Itoa(w))).Children(func() {
				for _, day := range week {
					v.buildMiniMonthDay(c, grid, day, today)
				}
			})
		}
	})
}

func (v *View) buildMiniMonthDay(c *ui.Context, grid monthGrid, day, today components.Date) {
	p := theme.Of(c)
	selectedWeek := v.week.Contains(day)
	label := fullDateLabel(day)
	if day == today {
		label += ", today"
	}
	if selectedWeek {
		label += ", in the shown week"
	}
	cell := ui.ButtonBase(c.Key("day-" + dateKey(day))).
		Label(label).
		AccessSelected(selectedWeek).
		Grow(1).Basis(0).Height(theme.Scaled(c, miniMonthDayHeight)).
		Radius(theme.RadiusControl).
		AlignItems(ui.Center).Justify(ui.Center).
		OnClick(func() { v.ShowDate(day) })
	switch {
	case selectedWeek:
		cell.Background(p.ListActive)
	case cell.Hovered():
		cell.Background(p.ListHover)
	}
	if day == today {
		cell.Border(1, p.Primary)
	}
	cell.Children(func() {
		text := ui.Text(c, strconv.Itoa(day.Day)).FontSize(theme.Caption(c))
		if !grid.inMonth(day) {
			text.TextColor(p.TextMuted)
		}
		if day == today {
			text.Bold().TextColor(p.TextAccent)
		}
	})
}

func iconButton(c *ui.Context, key, label string, svg *ui.SVG, onClick func()) ui.Element {
	return ui.Button(c.Key(key), "").Label(label).Tooltip(label).OnClick(onClick).
		Children(func() { ui.Icon(c, svg).FontSize(theme.Body(c) + 2) })
}

// BuildContent builds the week: its header and commands, the status bars,
// the grid or agenda, the selected event's details and the event dialog.
func (v *View) BuildContent(c *ui.Context, mode components.NavigationMode) {
	v.prepare(c)
	agenda := v.weekAgenda()
	ui.Column(c.Key("calendar-content")).Fill().Children(func() {
		components.PaneHeader(c, components.PaneHeaderSpec{
			ID:     "calendar-header",
			Title:  weekTitle(v.week.Start()),
			Status: weekRangeLabel(v.week.Start()) + " · Times in " + v.week.ZoneLabel(),
		})
		ui.Row(c.Key("calendar-toolbar")).Shrink(0).Gap(theme.SpaceS).PaddingX(theme.SpaceL).PaddingY(theme.SpaceXS).
			AlignItems(ui.Center).Children(func() { v.buildCommands(c) })
		ui.Column(c.Key("calendar-notices")).Shrink(0).Gap(theme.SpaceS).Padding(theme.SpaceS, theme.SpaceL).Children(func() {
			v.buildNotices(c)
		})
		ui.Row(c.Key("calendar-body")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if v.Layout() == LayoutAgenda {
				v.buildAgenda(c, agenda)
			} else {
				v.buildGrid(c, agenda)
			}
			v.buildEventDetails(c, agenda)
		})
	})
	v.buildComposer(c)
}

// buildCommands builds the week's commands and the layout switcher.
func (v *View) buildCommands(c *ui.Context) {
	label, _ := creationAction(v.pendingCreation.Get())
	components.CommandBar(c, components.CommandBarSpec{
		ID:    "calendar-commands",
		Label: "Calendar commands",
		Commands: []components.Command{
			{ID: "previous-week", Label: "Previous week", Icon: chevronLeftIcon, OnClick: func() { v.ChangeWeek(-1) }},
			{ID: "today", Label: "Today", Disabled: v.showsToday(), OnClick: v.ShowToday},
			{ID: "next-week", Label: "Next week", Icon: chevronRightIcon, OnClick: func() { v.ChangeWeek(1) }},
			{ID: "refresh", Label: "Refresh", Icon: syncIcon, Disabled: v.status.active(), OnClick: v.Refresh, Secondary: true},
			{
				ID: "new-event", Label: strings.TrimSuffix(label, "…"), Icon: plusIcon,
				Disabled: !v.canCreate(), OnClick: v.OpenCreateComposer, Secondary: true,
			},
		},
	})
	ui.Segmented(c.Key("calendar-layout"), &v.layout, layoutLabels...).Label("Week layout")
}

// buildNotices builds the status, time zone, write readiness and saved
// creation bars.
func (v *View) buildNotices(c *ui.Context) {
	message, tone, alert := v.statusNotice()
	status := components.InfoBarSpec{
		ID: "calendar-status", Tone: tone, Message: message, Alert: alert, AccessibleLabel: message,
	}
	if v.status == statusFailed && errors.Is(v.statusErr, appshared.ErrDeltaCursorRejected) {
		status.ActionLabel, status.OnAction = rebuildWeekLabel, v.RebuildWeek
	}
	components.InfoBar(c, status)
	if v.week.IsUTCFallback() {
		components.InfoBar(c, components.InfoBarSpec{ID: "calendar-utc", Tone: theme.ToneWarning, Message: utcFallbackMessage})
	}
	if msg := writeReadinessMessage(v.writeReadiness); msg != "" && !v.status.active() && v.hasWriteCapability() {
		components.InfoBar(c, components.InfoBarSpec{
			ID: "calendar-write-readiness", Tone: theme.ToneInfo, Message: msg,
			ActionLabel: "Sync", OnAction: v.Refresh,
		})
	}
	v.buildPendingCreationNotice(c)
}

// hasWriteCapability reports whether the account can change events at all.
func (v *View) hasWriteCapability() bool { return !v.capabilities().IsReadOnly() }

func (v *View) statusNotice() (message string, tone theme.Tone, alert bool) {
	switch v.status {
	case statusLoadingCache:
		return "Loading saved calendar events…", theme.ToneInfo, false
	case statusSyncing:
		return "Refreshing calendar events…", theme.ToneInfo, false
	case statusUpToDate:
		return "Calendar is ready.", theme.ToneSuccess, false
	case statusFailed:
		return calendarErrorMessage(v.statusErr, len(v.events) > 0, v.canReviewWritePermission()), theme.ToneError, true
	default:
		return "Calendar is ready to sync", theme.ToneInfo, false
	}
}

// buildPendingCreationNotice offers to resolve the account's saved creation,
// which blocks new events until it is checked or cleared.
func (v *View) buildPendingCreationNotice(c *ui.Context) {
	pending, ok := v.pendingCreation.Get()
	if !ok {
		return
	}
	label, _ := creationAction(pending, true)
	subject := pending.Creation().Draft().Subject()
	message := "Saved event draft: " + subject + ". This event may already exist; check its status before creating another."
	if pending.IsRejected() {
		message = "Saved event draft: " + subject + ". The calendar server rejected it; clear the draft before creating another."
	}
	spec := components.InfoBarSpec{ID: "calendar-pending-creation", Tone: theme.ToneWarning, Message: message}
	if v.canCreate() {
		spec.ActionLabel, spec.OnAction = label, v.OpenCreateComposer
	}
	components.InfoBar(c, spec)
}
