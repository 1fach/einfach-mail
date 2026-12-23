package calendar

import (
	"errors"
	"strconv"

	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// miniMonthDayHeight is the height of a day of the month picker at the usual
// text size.
const miniMonthDayHeight float32 = 28

// calendarNavigationLabel names the navigation pane's scrolling region.
const calendarNavigationLabel = "Calendar navigation"

// prepare runs before either half of the pane builds: it keeps the window's
// services for background redraws and applies finished background work.
func (v *View) prepare(c *ui.Context) {
	v.captureServices(c)
	v.flushUpdates()
	v.followRegion(components.RegionOf(c))
}

// BuildNavigation builds the calendar's navigation pane: the creation entry
// point, the mini month and the calendar list. Today, the layout and Sync live
// in the header strip, so each appears once.
func (v *View) BuildNavigation(c *ui.Context, mode components.NavigationMode) {
	v.prepare(c)
	rail := mode == components.NavRail
	ui.Column(c.Key("calendar-nav")).Grow(1).Padding(theme.SpaceM).Gap(theme.SpaceM).Children(func() {
		label, _ := creationAction(v.pendingCreation.Get())
		components.PaneAction(c, components.PaneActionSpec{
			ID:       "calendar-nav-new-event",
			Label:    label,
			Icon:     icons.Plus,
			IconOnly: rail,
			Disabled: !v.canCreate(),
			OnClick:  v.OpenCreateComposer,
		})
		if rail {
			return
		}
		// The month and the calendar list scroll together, so a long list of
		// calendars never pushes the month out of reach.
		ui.Scroll(c.Key("calendar-nav-scroll")).Grow(1).Basis(0).MinHeight(0).
			Role(ui.RoleRegion).Label(calendarNavigationLabel).Children(func() {
			ui.Column(c.Key("calendar-nav-body")).Gap(theme.SpaceL).Children(func() {
				v.buildMiniMonth(c)
				v.buildCalendarList(c)
			})
		})
	})
}

// buildMiniMonth builds the month a person picks a day from.
func (v *View) buildMiniMonth(c *ui.Context) {
	p := theme.Of(c)
	grid := monthGridOf(v.miniMonth, v.period.FirstWeekday())
	today := v.today()
	ui.Column(c.Key("calendar-mini-month")).Gap(theme.SpaceXXS).Role(ui.RoleGroup).Label("Mini calendar").Children(func() {
		ui.Row(c.Key("month-header")).AlignItems(ui.Center).Children(func() {
			iconButton(c, "previous-month", "Previous month", icons.ChevronLeft, func() { v.miniMonth = addMonths(v.miniMonth, -1) })
			ui.Text(c, monthTitle(grid.monthStart)).Bold().Grow(1).Basis(0).TextAlign(ui.Center)
			iconButton(c, "next-month", "Next month", icons.ChevronRight, func() { v.miniMonth = addMonths(v.miniMonth, 1) })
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
	inPeriod := v.period.Contains(day)
	label := fullDateLabel(day)
	if day == today {
		label += ", today"
	}
	if inPeriod {
		label += shownLabel(v.period.Kind())
	}
	cell := ui.ButtonBase(c.Key("day-" + dateKey(day))).
		Label(label).
		AccessSelected(inPeriod).
		Grow(1).Basis(0).Height(theme.Scaled(c, miniMonthDayHeight)).
		Radius(theme.RadiusControl).
		AlignItems(ui.Center).Justify(ui.Center).
		OnClick(func() { v.ShowDate(day) })
	switch {
	case inPeriod:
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

// BuildContent builds the period: its header strip, the status bars, the grid
// or agenda, the selected event's details and the event dialog.
func (v *View) BuildContent(c *ui.Context, mode components.NavigationMode) {
	v.prepare(c)
	p := theme.Of(c)
	agenda := v.periodAgenda()
	ui.Column(c.Key("calendar-content")).Fill().Children(func() {
		v.buildHeader(c, p)
		ui.Column(c.Key("calendar-notices")).Shrink(0).Gap(theme.SpaceS).Padding(theme.SpaceS, theme.SpaceL).Children(func() {
			v.buildNotices(c)
		})
		ui.Row(c.Key("calendar-body")).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			switch {
			case v.Layout() == LayoutAgenda:
				v.buildAgenda(c, agenda)
			case v.period.Kind() == PeriodMonth:
				v.buildMonthGrid(c, agenda)
			default:
				v.buildGrid(c, agenda)
			}
			v.buildEventDetails(c, agenda)
		})
	})
	v.buildComposer(c)
	v.buildResponder(c)
}

// buildNotices builds the status, time zone, write readiness and saved
// creation bars.
func (v *View) buildNotices(c *ui.Context) {
	message, tone, alert := v.statusNotice()
	status := components.InfoBarSpec{
		ID: "calendar-status", Tone: tone, Message: message, Alert: alert, AccessibleLabel: message,
	}
	if v.status == statusFailed && errors.Is(v.statusErr, appshared.ErrDeltaCursorRejected) {
		status.ActionLabel, status.OnAction = rebuildLabel(v.period.Kind()), v.RebuildPeriod
	}
	components.InfoBar(c, status)
	v.buildCalendarNotice(c)
	if v.period.IsUTCFallback() {
		components.InfoBar(c, components.InfoBarSpec{ID: "calendar-utc", Tone: theme.ToneWarning, Message: utcFallbackMessage})
	}
	if msg := writeReadinessMessage(v.writeReadiness, v.period.Kind()); msg != "" && !v.status.active() && v.hasWriteCapability() {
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
		return calendarErrorMessage(v.statusErr, len(v.events) > 0, v.canReviewWritePermission(), v.period.Kind()), theme.ToneError, true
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
